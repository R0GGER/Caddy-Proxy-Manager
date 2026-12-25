package caddy

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

// ImportMode selects how parsed data is written into the database.
type ImportMode string

const (
	ImportMerge   ImportMode = "merge"
	ImportReplace ImportMode = "replace"
)

// ParsedImport is the structured result of parsing a Caddyfile for CPM.
type ParsedImport struct {
	HeaderSets    []models.Set
	Snippets      []models.Set
	ProxyHosts    []ParsedProxy
	RedirectHosts []ParsedRedirect
	Global        *ParsedGlobal
}

// ParsedProxy is a reverse-proxy site before set IDs are resolved.
type ParsedProxy struct {
	Domains        string
	Scheme         string
	UpstreamScheme string
	Destination    string
	ExtraConfig    string
	ImportNames    []string
	Enabled        bool
}

// ParsedRedirect is a redirect/respond site before set IDs are resolved.
type ParsedRedirect struct {
	Domains       string
	Scheme        string
	ForwardScheme string
	Target        string
	StatusCode    int
	PreservePath  bool
	ImportNames   []string
	Enabled       bool
}

// ParsedGlobal holds optional global-block fields found in the Caddyfile.
type ParsedGlobal struct {
	AdminListen string
	ACMEEmail   string
	GlobalExtra string
	HasAdmin    bool
	HasEmail    bool
	HasExtra    bool
	// DryRun is set by a bare local_certs option.
	DryRun bool
}

// ImportStats summarizes what was written during ApplyImport.
type ImportStats struct {
	Proxies   int
	Redirects int
	Headers   int
	Snippets  int
}

var (
	snippetHeaderRe = regexp.MustCompile(`^\(([A-Za-z0-9_-]+)\)\s*$`)
	setNameReImport = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

type rawBlock struct {
	kind    string // global, snippet, site
	header  string
	body    string
	line    int
	comment string // `# ...` lines directly above the block
}

// ParseCaddyfile turns a Caddyfile into CPM entities. Ambiguous or unsupported
// site blocks return an error; nothing is written to the database here.
func ParseCaddyfile(src string) (ParsedImport, error) {
	var out ParsedImport
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.TrimSpace(src)
	if src == "" {
		return out, i18n.Errorf("import.empty")
	}

	blocks, err := splitTopBlocks(src)
	if err != nil {
		return out, err
	}

	seenSet := map[string]string{} // name -> "header"|"snippet"
	var sites []rawBlock

	for _, b := range blocks {
		switch b.kind {
		case "global":
			g, err := parseGlobalBlock(b.body)
			if err != nil {
				return out, i18n.Errorf("import.global_block", b.line, err)
			}
			out.Global = &g
		case "snippet":
			m := snippetHeaderRe.FindStringSubmatch(strings.TrimSpace(b.header))
			if m == nil {
				return out, i18n.Errorf("import.invalid_snippet_name", b.line)
			}
			name := m[1]
			if strings.HasPrefix(name, ReservedPrefix) {
				continue
			}
			body := unwrapBareBlock(strings.TrimSpace(dedent(b.body)))
			if body == "" {
				return out, i18n.Errorf("import.snippet_empty", strconv.Quote(name), b.line)
			}
			kind := "snippet"
			if isHeaderBody(body) {
				kind = "header"
			}
			if prev, ok := seenSet[name]; ok {
				return out, i18n.Errorf("import.duplicate_name", strconv.Quote(name), prev, b.line)
			}
			seenSet[name] = kind
			st := models.Set{Name: name, Description: b.comment, Body: body}
			if kind == "header" {
				out.HeaderSets = append(out.HeaderSets, st)
			} else {
				out.Snippets = append(out.Snippets, st)
			}
		case "site":
			sites = append(sites, b)
		}
	}

	for _, b := range sites {
		if isGeneratedSite(b.body) {
			continue
		}
		proxy, redirect, err := parseSiteBlock(b.header, b.body)
		if err != nil {
			return out, i18n.Errorf("import.site_block", strconv.Quote(strings.TrimSpace(b.header)), b.line, err)
		}
		if proxy != nil {
			out.ProxyHosts = append(out.ProxyHosts, *proxy)
		} else {
			out.RedirectHosts = append(out.RedirectHosts, *redirect)
		}
	}

	markApplyAll(&out)
	return out, nil
}

// isGeneratedSite reports whether a site block only imports reserved cpm_
// snippets, like a disabled host or the catch-all for unknown hosts. Such a
// block carries too little to rebuild anything; its data lives in the database.
func isGeneratedSite(body string) bool {
	dirs, err := splitDirectives(body)
	if err != nil {
		return false
	}
	found := false
	for _, d := range dirs {
		toks := directiveTokens(d)
		switch {
		case len(toks) == 2 && toks[0] == "import" && strings.HasPrefix(toks[1], ReservedPrefix):
			found = true
		case len(toks) > 0 && toks[0] == "tls":
		default:
			return false
		}
	}
	return found
}

func isHeaderBody(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return strings.HasPrefix(line, "header") && (len(line) == 6 || isSpace(line[6]))
	}
	return false
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '{' }

func markApplyAll(out *ParsedImport) {
	nSites := len(out.ProxyHosts) + len(out.RedirectHosts)
	if nSites == 0 {
		return
	}
	counts := map[string]int{}
	for _, h := range out.ProxyHosts {
		for _, n := range uniqueNames(h.ImportNames) {
			counts[n]++
		}
	}
	for _, h := range out.RedirectHosts {
		for _, n := range uniqueNames(h.ImportNames) {
			counts[n]++
		}
	}
	apply := map[string]bool{}
	for name, c := range counts {
		if c == nSites {
			apply[name] = true
		}
	}
	for i := range out.HeaderSets {
		if apply[out.HeaderSets[i].Name] {
			out.HeaderSets[i].ApplyAll = true
		}
	}
	for i := range out.Snippets {
		if apply[out.Snippets[i].Name] {
			out.Snippets[i].ApplyAll = true
		}
	}
	stripApplyAllImports := func(names []string) []string {
		var outNames []string
		for _, n := range names {
			if !apply[n] {
				outNames = append(outNames, n)
			}
		}
		return outNames
	}
	for i := range out.ProxyHosts {
		out.ProxyHosts[i].ImportNames = stripApplyAllImports(out.ProxyHosts[i].ImportNames)
	}
	for i := range out.RedirectHosts {
		out.RedirectHosts[i].ImportNames = stripApplyAllImports(out.RedirectHosts[i].ImportNames)
	}
}

func uniqueNames(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func splitTopBlocks(src string) ([]rawBlock, error) {
	var blocks []rawBlock
	var comments []string
	commentLine := -1
	i := 0
	line := 1
	for i < len(src) {
		for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
			if src[i] == '\n' {
				line++
			}
			i++
		}
		if i >= len(src) {
			break
		}
		// Full-line comments directly above a block describe that block.
		if src[i] == '#' {
			start := i
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if line != commentLine+1 {
				comments = nil
			}
			comments = append(comments, src[start:i])
			commentLine = line
			continue
		}

		startLine := line
		comment := ""
		if commentLine == startLine-1 {
			comment = commentText(comments)
		}
		comments = nil
		if src[i] == '{' {
			body, next, lines, err := readBraceBody(src, i)
			if err != nil {
				return nil, i18n.Errorf("import.line", startLine, err)
			}
			line += lines
			blocks = append(blocks, rawBlock{kind: "global", body: body, line: startLine})
			i = next
			continue
		}

		headerStart := i
		for i < len(src) && src[i] != '{' {
			if src[i] == '\n' {
				line++
			}
			i++
		}
		if i >= len(src) {
			rest := strings.TrimSpace(src[headerStart:])
			if rest == "" || strings.HasPrefix(rest, "#") {
				break
			}
			return nil, i18n.Errorf("import.expected_brace_after", startLine, strconv.Quote(truncate(rest, 40)))
		}
		header := strings.TrimSpace(src[headerStart:i])
		// Drop trailing comments on the header line.
		if idx := strings.Index(header, "\n"); idx >= 0 {
			// multi-line headers are fine (rare); keep as-is trimmed per line
			var parts []string
			for _, ln := range strings.Split(header, "\n") {
				ln = strings.TrimSpace(ln)
				if ln == "" || strings.HasPrefix(ln, "#") {
					continue
				}
				if c := strings.Index(ln, "#"); c >= 0 {
					ln = strings.TrimSpace(ln[:c])
				}
				if ln != "" {
					parts = append(parts, ln)
				}
			}
			header = strings.Join(parts, " ")
		} else if c := strings.Index(header, "#"); c >= 0 {
			header = strings.TrimSpace(header[:c])
		}

		body, next, lines, err := readBraceBody(src, i)
		if err != nil {
			return nil, i18n.Errorf("import.line", startLine, err)
		}
		line += lines
		kind := "site"
		if strings.HasPrefix(header, "(") {
			kind = "snippet"
		} else if strings.HasPrefix(header, "&(") {
			kind = "route"
		}
		blocks = append(blocks, rawBlock{kind: kind, header: header, body: body, line: startLine, comment: comment})
		i = next
	}
	return blocks, nil
}

// commentText joins `# ...` lines into a single description.
func commentText(lines []string) string {
	var parts []string
	for _, l := range lines {
		if t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func readBraceBody(src string, openIdx int) (body string, next int, newlines int, err error) {
	if openIdx >= len(src) || src[openIdx] != '{' {
		return "", openIdx, 0, i18n.Errorf("import.expected_brace")
	}
	depth := 0
	i := openIdx
	start := -1
	for i < len(src) {
		ch := src[i]
		switch ch {
		case '{':
			if end, ok := placeholderEnd(src, i); ok {
				i = end
				break
			}
			depth++
			if depth == 1 {
				start = i + 1
			}
		case '}':
			depth--
			if depth == 0 {
				raw := src[start:i]
				for _, c := range raw {
					if c == '\n' {
						newlines++
					}
				}
				// closing brace line
				newlines++
				return raw, i + 1, newlines, nil
			}
			if depth < 0 {
				return "", i, newlines, i18n.Errorf("import.unbalanced")
			}
		case '"', '`':
			i = skipString(src, i)
		case '<':
			if end, ok := heredocEnd(src, i); ok {
				i = end
			}
		case '\n':
			newlines++
		}
		i++
	}
	return "", i, newlines, i18n.Errorf("import.unclosed_block")
}

// heredocEnd reports the index of the last byte of the closing marker of a
// Caddyfile heredoc (`<<MARKER` ... `MARKER`) that starts at s[i], or (!ok)
// when s[i] does not start a complete heredoc.
func heredocEnd(s string, i int) (int, bool) {
	if !strings.HasPrefix(s[i:], "<<") {
		return i, false
	}
	j := i + 2
	for j < len(s) && (isPlaceholderChar(s[j], false) || s[j] == '-') {
		j++
	}
	marker := s[i+2 : j]
	if marker == "" || j >= len(s) || (s[j] != '\n' && s[j] != '\r') {
		return i, false
	}
	for pos := strings.IndexByte(s[j:], '\n') + j + 1; pos > j && pos < len(s); {
		lineEnd := strings.IndexByte(s[pos:], '\n')
		line := s[pos:]
		if lineEnd >= 0 {
			line = s[pos : pos+lineEnd]
		}
		trimmed := strings.TrimLeft(line, " \t")
		if rest, found := strings.CutPrefix(trimmed, marker); found && (rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\r') {
			return pos + (len(line) - len(trimmed)) + len(marker) - 1, true
		}
		if lineEnd < 0 {
			break
		}
		pos += lineEnd + 1
	}
	return i, false
}

func skipString(src string, i int) int {
	quote := src[i]
	i++
	for i < len(src) {
		if quote == '"' && src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if src[i] == quote {
			return i
		}
		i++
	}
	return i
}

// placeholderEnd reports the index of the closing '}' for a Caddy placeholder
// like {uri}, {scheme} or {$ENV}, or (!ok) when s[i] is a real block opener.
func placeholderEnd(s string, i int) (int, bool) {
	if i >= len(s) || s[i] != '{' {
		return i, false
	}
	j := i + 1
	if j < len(s) && s[j] == '$' {
		j++
	}
	if j >= len(s) || !isPlaceholderChar(s[j], true) {
		return i, false
	}
	j++
	for j < len(s) && isPlaceholderChar(s[j], false) {
		j++
	}
	if j < len(s) && s[j] == '}' {
		return j, true
	}
	return i, false
}

func isPlaceholderChar(b byte, first bool) bool {
	if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_' {
		return true
	}
	if !first && (b >= '0' && b <= '9' || b == '.' || b == '-') {
		return true
	}
	return false
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func parseGlobalBlock(body string) (ParsedGlobal, error) {
	var g ParsedGlobal
	dirs, err := splitDirectives(body)
	if err != nil {
		return g, err
	}
	var extra []string
	for _, d := range dirs {
		toks := directiveTokens(d)
		if len(toks) == 0 {
			continue
		}
		switch toks[0] {
		case "admin":
			if len(toks) < 2 {
				return g, i18n.Errorf("import.admin_no_address")
			}
			g.AdminListen = unquoteToken(toks[1])
			g.HasAdmin = true
		case "email":
			if len(toks) < 2 {
				return g, i18n.Errorf("import.email_no_address")
			}
			g.ACMEEmail = unquoteToken(toks[1])
			g.HasEmail = true
		case "local_certs":
			if len(toks) > 1 {
				extra = append(extra, strings.TrimSpace(d))
				continue
			}
			g.DryRun = true
		case "fallback_sni":
			// Generated from the catch-all domain of the default site.
			continue
		case "log":
			if len(toks) > 1 && strings.HasPrefix(toks[1], ReservedPrefix) {
				continue
			}
			extra = append(extra, strings.TrimSpace(d))
		default:
			extra = append(extra, strings.TrimSpace(d))
		}
	}
	if len(extra) > 0 {
		g.GlobalExtra = strings.Join(extra, "\n")
		g.HasExtra = true
	}
	return g, nil
}

func parseSiteBlock(header, body string) (*ParsedProxy, *ParsedRedirect, error) {
	domains, scheme, err := parseSiteAddress(header)
	if err != nil {
		return nil, nil, err
	}
	dirs, err := splitDirectives(body)
	if err != nil {
		return nil, nil, err
	}

	var imports []string
	var proxyDir, redirDir, respondDir string
	var extra []string
	for _, d := range dirs {
		toks := directiveTokens(d)
		if len(toks) == 0 {
			continue
		}
		switch toks[0] {
		case "import":
			if len(toks) < 2 {
				return nil, nil, i18n.Errorf("import.import_no_name")
			}
			name := toks[1]
			if !setNameReImport.MatchString(name) {
				return nil, nil, i18n.Errorf("import.invalid_import_name", strconv.Quote(name))
			}
			imports = append(imports, name)
		case "reverse_proxy":
			if proxyDir != "" {
				return nil, nil, i18n.Errorf("import.multiple_directive", "reverse_proxy")
			}
			proxyDir = d
		case "redir":
			// Path/named matchers are not site-wide redirects; keep them as extra
			// config on a proxy host (same as Caddy allows alongside reverse_proxy).
			if redirHasMatcher(toks) {
				extra = append(extra, strings.TrimSpace(d))
				continue
			}
			if redirDir != "" {
				return nil, nil, i18n.Errorf("import.multiple_directive", "redir")
			}
			redirDir = d
		case "respond":
			if respondHasMatcher(toks) {
				extra = append(extra, strings.TrimSpace(d))
				continue
			}
			if respondDir != "" {
				return nil, nil, i18n.Errorf("import.multiple_directive", "respond")
			}
			respondDir = d
		case "log", "invoke":
			if len(toks) > 1 && strings.HasPrefix(toks[1], ReservedPrefix) {
				continue
			}
			extra = append(extra, strings.TrimSpace(d))
		default:
			extra = append(extra, strings.TrimSpace(d))
		}
	}

	hasProxy := proxyDir != ""
	hasRedir := redirDir != "" || respondDir != ""
	if hasProxy && hasRedir {
		return nil, nil, i18n.Errorf("import.proxy_and_redirect")
	}
	if !hasProxy && !hasRedir {
		return nil, nil, i18n.Errorf("import.no_handler")
	}

	if hasProxy {
		upScheme, dest, err := parseReverseProxy(proxyDir)
		if err != nil {
			return nil, nil, err
		}
		p := &ParsedProxy{
			Domains:        domains,
			Scheme:         scheme,
			UpstreamScheme: upScheme,
			Destination:    dest,
			ExtraConfig:    strings.Join(extra, "\n"),
			ImportNames:    uniqueNames(imports),
			Enabled:        true,
		}
		return p, nil, nil
	}

	if len(extra) > 0 {
		return nil, nil, i18n.Errorf("import.redirect_extra", directiveTokens(extra[0])[0])
	}
	r := &ParsedRedirect{
		Domains:      domains,
		Scheme:       scheme,
		ImportNames:  uniqueNames(imports),
		Enabled:      true,
		PreservePath: false,
		StatusCode:   301,
	}
	if respondDir != "" {
		code, err := parseRespond(respondDir)
		if err != nil {
			return nil, nil, err
		}
		r.StatusCode = code
		r.ForwardScheme = "auto"
		return nil, r, nil
	}
	fs, target, code, preserve, err := parseRedir(redirDir)
	if err != nil {
		return nil, nil, err
	}
	r.ForwardScheme = fs
	r.Target = target
	r.StatusCode = code
	r.PreservePath = preserve
	return nil, r, nil
}

func parseSiteAddress(header string) (domains, scheme string, err error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", "", i18n.Errorf("import.empty_address")
	}
	parts := strings.Split(header, ",")
	scheme = "auto"
	var doms []string
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		s, d := splitSchemeHost(p)
		if i == 0 {
			scheme = s
		} else if s != scheme && !(s == "auto" && scheme != "auto") {
			// allow mixing only if later entries omit scheme and first set it — normalize
			if s != "auto" && s != scheme {
				return "", "", i18n.Errorf("import.mixed_schemes")
			}
		}
		if s != "auto" && scheme == "auto" {
			scheme = s
		}
		if d == "" {
			return "", "", i18n.Errorf("import.invalid_host", strconv.Quote(p))
		}
		doms = append(doms, strings.ToLower(d))
	}
	if len(doms) == 0 {
		return "", "", i18n.Errorf("import.no_domains")
	}
	return strings.Join(doms, ", "), scheme, nil
}

func splitSchemeHost(addr string) (scheme, host string) {
	switch {
	case strings.HasPrefix(addr, "http://"):
		return "http", strings.TrimPrefix(addr, "http://")
	case strings.HasPrefix(addr, "https://"):
		return "https", strings.TrimPrefix(addr, "https://")
	default:
		return "auto", addr
	}
}

func parseReverseProxy(dir string) (upScheme, dest string, err error) {
	head, block := splitHeadBlock(dir)
	toks := strings.Fields(head)
	if len(toks) < 2 || toks[0] != "reverse_proxy" {
		return "", "", i18n.Errorf("import.invalid_directive", "reverse_proxy")
	}
	upstream := toks[1]
	upScheme = "http"
	dest = upstream
	switch {
	case strings.HasPrefix(upstream, "https://"):
		upScheme = "https"
		dest = strings.TrimPrefix(upstream, "https://")
	case strings.HasPrefix(upstream, "http://"):
		upScheme = "http"
		dest = strings.TrimPrefix(upstream, "http://")
	}
	if strings.Contains(block, "tls_insecure_skip_verify") {
		upScheme = "https_insecure"
		if !strings.HasPrefix(upstream, "https://") && !strings.HasPrefix(upstream, "http://") {
			// destination already plain
		} else if strings.HasPrefix(upstream, "http://") {
			dest = strings.TrimPrefix(upstream, "http://")
		}
	}
	if dest == "" {
		return "", "", i18n.Errorf("import.proxy_no_target")
	}
	return upScheme, dest, nil
}

// isRedirCode reports whether s is a Caddy redir status argument.
func isRedirCode(s string) bool {
	switch s {
	case "temporary", "permanent", "html":
		return true
	}
	_, err := strconv.Atoi(s)
	return err == nil
}

// redirHasMatcher reports whether a redir directive uses a path or named matcher
// (as opposed to a site-wide redirect that CPM models as a RedirectHost).
func redirHasMatcher(toks []string) bool {
	// redir [<matcher>] <to> [<code>]
	switch len(toks) {
	case 0, 1, 2:
		return false
	case 3:
		// redir <to> <code>  OR  redir <matcher> <to>
		return !isRedirCode(toks[2])
	default:
		return true
	}
}

// respondHasMatcher reports whether a respond directive is matcher-scoped.
func respondHasMatcher(toks []string) bool {
	if len(toks) < 2 {
		return false
	}
	arg := toks[1]
	return strings.HasPrefix(arg, "@") || strings.HasPrefix(arg, "/")
}

func parseRedir(dir string) (forwardScheme, target string, code int, preserve bool, err error) {
	head, _ := splitHeadBlock(dir)
	toks := strings.Fields(head)
	if len(toks) < 2 || toks[0] != "redir" {
		return "", "", 0, false, i18n.Errorf("import.invalid_directive", "redir")
	}
	target = unquoteToken(toks[1])
	code = 301
	if len(toks) >= 3 {
		code, err = strconv.Atoi(toks[2])
		if err != nil {
			return "", "", 0, false, i18n.Errorf("import.invalid_status", strconv.Quote(toks[2]))
		}
	}
	if strings.HasSuffix(target, "{uri}") {
		preserve = true
		target = strings.TrimSuffix(target, "{uri}")
	}
	forwardScheme = "auto"
	switch {
	case strings.HasPrefix(target, "{scheme}://"):
		target = strings.TrimPrefix(target, "{scheme}://")
		forwardScheme = "auto"
	case strings.HasPrefix(target, "https://"):
		target = strings.TrimPrefix(target, "https://")
		forwardScheme = "https"
	case strings.HasPrefix(target, "http://"):
		// Keep full URL when it is not a bare host (generator emits full URL as-is).
		rest := strings.TrimPrefix(target, "http://")
		if strings.ContainsAny(rest, "/") {
			forwardScheme = "auto"
			// keep target with scheme
		} else {
			target = rest
			forwardScheme = "http"
		}
	}
	target = strings.TrimRight(target, "/")
	if target == "" && code >= 300 && code <= 399 {
		return "", "", 0, false, i18n.Errorf("import.redir_no_target")
	}
	return forwardScheme, target, code, preserve, nil
}

func parseRespond(dir string) (int, error) {
	head, _ := splitHeadBlock(dir)
	toks := strings.Fields(head)
	if len(toks) < 2 || toks[0] != "respond" {
		return 0, i18n.Errorf("import.invalid_directive", "respond")
	}
	code, err := strconv.Atoi(toks[1])
	if err != nil {
		return 0, i18n.Errorf("import.invalid_status", strconv.Quote(toks[1]))
	}
	return code, nil
}

func splitHeadBlock(dir string) (head, block string) {
	dir = strings.TrimSpace(dir)
	for i := 0; i < len(dir); i++ {
		if dir[i] != '{' {
			continue
		}
		if end, ok := placeholderEnd(dir, i); ok {
			i = end
			continue
		}
		return strings.TrimSpace(dir[:i]), strings.TrimSpace(dir[i:])
	}
	return dir, ""
}

// splitDirectives splits a block body into top-level directives (brace-aware).
func splitDirectives(body string) ([]string, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	var out []string
	var b strings.Builder
	depth := 0
	i := 0
	flush := func() {
		s := strings.TrimSpace(b.String())
		b.Reset()
		if s != "" && !strings.HasPrefix(s, "#") {
			out = append(out, s)
		}
	}
	for i < len(body) {
		ch := body[i]
		switch {
		case ch == '#' && depth == 0:
			// skip comment to EOL; if buffer has content keep building after
			for i < len(body) && body[i] != '\n' {
				i++
			}
			continue
		case ch == '"' || ch == '`':
			start := i
			end := skipString(body, i)
			if end < len(body) {
				b.WriteString(body[start : end+1])
				i = end
			} else {
				b.WriteString(body[start:])
				i = len(body) - 1
			}
		case ch == '<':
			if end, ok := heredocEnd(body, i); ok {
				b.WriteString(body[i : end+1])
				i = end
				break
			}
			b.WriteByte(ch)
		case ch == '{':
			if end, ok := placeholderEnd(body, i); ok {
				b.WriteString(body[i : end+1])
				i = end
				break
			}
			depth++
			b.WriteByte(ch)
		case ch == '}':
			depth--
			if depth < 0 {
				return nil, i18n.Errorf("import.unbalanced")
			}
			b.WriteByte(ch)
		case ch == '\n' && depth == 0:
			flush()
		default:
			b.WriteByte(ch)
		}
		i++
	}
	if depth != 0 {
		return nil, i18n.Errorf("import.unbalanced")
	}
	flush()
	return out, nil
}

func directiveTokens(d string) []string {
	head, _ := splitHeadBlock(d)
	return strings.Fields(head)
}

// DomainKey normalizes a domains CSV for merge matching.
func DomainKey(domains string) string {
	list := models.SplitList(domains)
	sort.Strings(list)
	return strings.Join(list, ",")
}

// ApplyImport writes a parsed Caddyfile into the store (merge or replace).
func ApplyImport(tx *models.Store, parsed ParsedImport, mode ImportMode) (ImportStats, error) {
	var stats ImportStats
	if mode != ImportMerge && mode != ImportReplace {
		return stats, i18n.Errorf("import.unknown_mode", strconv.Quote(string(mode)))
	}

	if mode == ImportReplace {
		if err := clearManagedConfig(tx); err != nil {
			return stats, err
		}
	}

	headerIDs := map[string]int64{}
	snippetIDs := map[string]int64{}

	existingHeaders, err := tx.ListSets(models.KindHeaderSets)
	if err != nil {
		return stats, err
	}
	existingSnippets, err := tx.ListSets(models.KindSnippets)
	if err != nil {
		return stats, err
	}
	for _, st := range existingHeaders {
		headerIDs[st.Name] = st.ID
	}
	for _, st := range existingSnippets {
		snippetIDs[st.Name] = st.ID
	}

	saveSet := func(kind models.SetKind, st models.Set, ids map[string]int64) error {
		if !setNameReImport.MatchString(st.Name) {
			return i18n.Errorf("import.invalid_set_name", strconv.Quote(st.Name))
		}
		taken, err := tx.SetNameTaken(st.Name, kind, ids[st.Name])
		if err != nil {
			return err
		}
		if taken {
			return i18n.Errorf("sets.name_taken", strconv.Quote(st.Name))
		}
		if id, ok := ids[st.Name]; ok {
			cur, err := tx.GetSet(kind, id)
			if err != nil {
				return err
			}
			cur.Body = st.Body
			cur.ApplyAll = st.ApplyAll
			if st.Description != "" {
				cur.Description = st.Description
			}
			if err := tx.SaveSet(kind, &cur); err != nil {
				return err
			}
			ids[st.Name] = cur.ID
		} else {
			st.ID = 0
			if err := tx.SaveSet(kind, &st); err != nil {
				return err
			}
			ids[st.Name] = st.ID
		}
		return nil
	}

	for _, st := range parsed.HeaderSets {
		if _, asSnippet := snippetIDs[st.Name]; asSnippet && mode == ImportMerge {
			return stats, i18n.Errorf("import.exists_as_snippet", strconv.Quote(st.Name))
		}
		if err := saveSet(models.KindHeaderSets, st, headerIDs); err != nil {
			return stats, err
		}
		stats.Headers++
	}
	for _, st := range parsed.Snippets {
		if _, asHeader := headerIDs[st.Name]; asHeader && mode == ImportMerge {
			return stats, i18n.Errorf("import.exists_as_header", strconv.Quote(st.Name))
		}
		if err := saveSet(models.KindSnippets, st, snippetIDs); err != nil {
			return stats, err
		}
		stats.Snippets++
	}

	resolveLinks := func(names []string) (models.HostLinks, error) {
		var l models.HostLinks
		for _, n := range uniqueNames(names) {
			if id, ok := headerIDs[n]; ok {
				l.HeaderSetIDs = append(l.HeaderSetIDs, id)
				continue
			}
			if id, ok := snippetIDs[n]; ok {
				l.SnippetIDs = append(l.SnippetIDs, id)
				continue
			}
			return l, i18n.Errorf("import.unknown_import", strconv.Quote(n))
		}
		return l, nil
	}

	proxies, err := tx.ListProxyHosts()
	if err != nil {
		return stats, err
	}
	proxyByKey := map[string]models.ProxyHost{}
	for _, h := range proxies {
		proxyByKey[DomainKey(h.Domains)] = h
	}

	for _, p := range parsed.ProxyHosts {
		links, err := resolveLinks(p.ImportNames)
		if err != nil {
			return stats, err
		}
		key := DomainKey(p.Domains)
		if cur, ok := proxyByKey[key]; ok && mode == ImportMerge {
			cur.Domains = p.Domains
			cur.Scheme = p.Scheme
			cur.UpstreamScheme = p.UpstreamScheme
			cur.Destination = p.Destination
			cur.ExtraConfig = p.ExtraConfig
			cur.Enabled = p.Enabled
			links.Plugins = cur.Plugins
			links.CertificateID = cur.CertificateID
			cur.HostLinks = links
			if err := tx.SaveProxyHost(&cur); err != nil {
				return stats, err
			}
		} else {
			h := models.ProxyHost{
				Domains:        p.Domains,
				Scheme:         p.Scheme,
				UpstreamScheme: p.UpstreamScheme,
				Destination:    p.Destination,
				ExtraConfig:    p.ExtraConfig,
				Enabled:        p.Enabled,
				HostLinks:      links,
			}
			if err := tx.SaveProxyHost(&h); err != nil {
				return stats, err
			}
		}
		stats.Proxies++
	}

	redirects, err := tx.ListRedirectHosts()
	if err != nil {
		return stats, err
	}
	redirByKey := map[string]models.RedirectHost{}
	for _, h := range redirects {
		redirByKey[DomainKey(h.Domains)] = h
	}

	for _, r := range parsed.RedirectHosts {
		links, err := resolveLinks(r.ImportNames)
		if err != nil {
			return stats, err
		}
		key := DomainKey(r.Domains)
		if cur, ok := redirByKey[key]; ok && mode == ImportMerge {
			cur.Domains = r.Domains
			cur.Scheme = r.Scheme
			cur.ForwardScheme = r.ForwardScheme
			cur.Target = r.Target
			cur.StatusCode = r.StatusCode
			cur.PreservePath = r.PreservePath
			cur.Enabled = r.Enabled
			links.Plugins = cur.Plugins
			links.CertificateID = cur.CertificateID
			cur.HostLinks = links
			if err := tx.SaveRedirectHost(&cur); err != nil {
				return stats, err
			}
		} else {
			h := models.RedirectHost{
				Domains:       r.Domains,
				Scheme:        r.Scheme,
				ForwardScheme: r.ForwardScheme,
				Target:        r.Target,
				StatusCode:    r.StatusCode,
				PreservePath:  r.PreservePath,
				Enabled:       r.Enabled,
				HostLinks:     links,
			}
			if err := tx.SaveRedirectHost(&h); err != nil {
				return stats, err
			}
		}
		stats.Redirects++
	}

	if parsed.Global != nil {
		st, err := tx.GetSettings()
		if err != nil {
			return stats, err
		}
		if parsed.Global.HasAdmin {
			st.AdminListen = parsed.Global.AdminListen
		}
		if parsed.Global.HasEmail {
			st.ACMEEmail = parsed.Global.ACMEEmail
		}
		if parsed.Global.HasExtra {
			st.GlobalExtra = parsed.Global.GlobalExtra
		}
		if parsed.Global.DryRun {
			st.DryRun = true
		}
		if parsed.Global.HasAdmin || parsed.Global.HasEmail || parsed.Global.HasExtra || parsed.Global.DryRun {
			if err := tx.SaveGlobalSettings(st); err != nil {
				return stats, err
			}
		}
	}

	return stats, nil
}

func clearManagedConfig(tx *models.Store) error {
	proxies, err := tx.ListProxyHosts()
	if err != nil {
		return err
	}
	for _, h := range proxies {
		if err := tx.DeleteProxyHost(h.ID); err != nil {
			return err
		}
	}
	redirects, err := tx.ListRedirectHosts()
	if err != nil {
		return err
	}
	for _, h := range redirects {
		if err := tx.DeleteRedirectHost(h.ID); err != nil {
			return err
		}
	}
	headers, err := tx.ListSets(models.KindHeaderSets)
	if err != nil {
		return err
	}
	for _, st := range headers {
		if err := tx.DeleteSet(models.KindHeaderSets, st.ID); err != nil {
			return err
		}
	}
	snippets, err := tx.ListSets(models.KindSnippets)
	if err != nil {
		return err
	}
	for _, st := range snippets {
		if err := tx.DeleteSet(models.KindSnippets, st.ID); err != nil {
			return err
		}
	}
	return nil
}
