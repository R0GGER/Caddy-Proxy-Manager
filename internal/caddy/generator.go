package caddy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

// Input is everything needed to render a Caddyfile.
type Input struct {
	Settings      models.Settings
	HeaderSets    []models.Set
	Snippets      []models.Set
	ProxyHosts    []models.ProxyHost
	RedirectHosts []models.RedirectHost
	FileHosts     []models.FileHost
	Plugins       map[string]models.Plugin
	Certificates  []models.Certificate
	AccessRules   []models.AccessRule
	// ReissueNames are domains whose sites are rendered as plain HTTP, so
	// Caddy stops managing their certificates (see Applier.Reissue).
	ReissueNames map[string]bool
}

// LoadInput reads the generator input from the store.
func LoadInput(s *models.Store) (Input, error) {
	var in Input
	var err error
	if in.Settings, err = s.GetSettings(); err != nil {
		return in, err
	}
	if in.HeaderSets, err = s.ListSets(models.KindHeaderSets); err != nil {
		return in, err
	}
	if in.Snippets, err = s.ListSets(models.KindSnippets); err != nil {
		return in, err
	}
	if in.ProxyHosts, err = s.ListProxyHosts(); err != nil {
		return in, err
	}
	if in.RedirectHosts, err = s.ListRedirectHosts(); err != nil {
		return in, err
	}
	if in.FileHosts, err = s.ListFileHosts(); err != nil {
		return in, err
	}
	if in.Certificates, err = s.ListCertificates(); err != nil {
		return in, err
	}
	if in.AccessRules, err = s.ListAccessRules(); err != nil {
		return in, err
	}
	in.Plugins, err = s.ListPlugins()
	return in, err
}

// Generate renders the complete Caddyfile.
func Generate(in Input) (string, error) {
	r, err := render(in)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(r.global)
	for _, p := range r.parts {
		b.WriteString(p.text)
	}
	return b.String(), nil
}

// Directories below the config dir that hold the import files.
const (
	ManagedDir  = "cpm"
	MainFile    = "Caddyfile"
	dirHeaders  = "headers"
	dirSnippets = "snippets"
	dirSites    = "sites"
	// reservedFile holds the cpm_ snippets directly in the managed dir.
	reservedFile = "cpm"
)

// ManagedMarker is the first line of a main Caddyfile written by CPM.
const ManagedMarker = "# Managed by Caddy Proxy Manager - changes will be overwritten"

// legacyManagedMarker was written by older versions. It is only recognized,
// never written; the history can still contain it.
const legacyManagedMarker = "# Beheerd door Caddy Proxy Manager - wijzigingen worden overschreven"

type File = models.ConfigFile

// GenerateFiles renders the main Caddyfile plus one import file per header
// set, snippet and host. caddyDir is the config dir as Caddy sees it; the
// import lines use it as absolute path. The main file is always first.
func GenerateFiles(in Input, caddyDir string) ([]File, error) {
	r, err := render(in)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(caddyDir), `\`, "/"), "/")
	var main strings.Builder
	main.WriteString(ManagedMarker + "\n")
	main.WriteString(r.global)
	// A glob that matches nothing is only a warning in Caddy, so the reserved
	// snippets are imported by name: a wrong path then fails loudly instead of
	// loading a config without sites.
	main.WriteString("import " + quoteArg(base+"/"+ManagedDir+"/"+reservedFile+".caddy") + "\n")
	for _, dir := range []string{dirHeaders, dirSnippets, dirSites} {
		main.WriteString("import " + quoteArg(base+"/"+ManagedDir+"/"+dir+"/*.caddy") + "\n")
	}
	files := []File{{Path: MainFile, Content: main.String()}}

	index := map[string]int{}
	for _, p := range r.parts {
		path := ManagedDir + "/" + fileName(p.name) + ".caddy"
		if p.dir != "" {
			path = ManagedDir + "/" + p.dir + "/" + fileName(p.name) + ".caddy"
		}
		if i, ok := index[path]; ok {
			files[i].Content += p.text
			continue
		}
		index[path] = len(files)
		files = append(files, File{Path: path, Content: p.text})
	}
	for i := 1; i < len(files); i++ {
		files[i].Content = strings.TrimRight(files[i].Content, "\n") + "\n"
	}
	return files, nil
}

var fileNameRe = regexp.MustCompile(`[^a-z0-9._-]+`)

// fileName lowercases so names that differ only in case share a file on
// case-insensitive filesystems instead of overwriting each other.
func fileName(name string) string {
	name = strings.ReplaceAll(strings.ToLower(name), "*", "wildcard")
	return strings.Trim(fileNameRe.ReplaceAllString(name, "_"), ".")
}

type part struct {
	dir, name, text string
}

type rendered struct {
	global string
	parts  []part
}

func (r *rendered) add(dir, name, header string, entries []string) {
	var b strings.Builder
	writeBlock(&b, header, entries)
	r.parts = append(r.parts, part{dir: dir, name: name, text: b.String()})
}

func hostFileName(kind string, id int64, domains []string) string {
	return fmt.Sprintf("%s-%04d-%s", kind, id, domains[0])
}

func render(in Input) (*rendered, error) {
	r := &rendered{}

	plugins, err := resolvePluginPaths(in.Plugins, in.Settings)
	if err != nil {
		return nil, err
	}
	in.Plugins = plugins
	for _, def := range Plugins {
		if p, ok := plugins[def.Key]; ok && p.Enabled {
			if err := checkPluginValues(def, p); err != nil {
				return nil, err
			}
		}
	}

	global, err := globalOptions(in)
	if err != nil {
		return nil, err
	}
	if len(global) > 0 {
		var b strings.Builder
		writeBlock(&b, "", global)
		r.global = b.String()
	}

	page404, err := errorPageSnippet(404, in.Settings.ErrorPage404, in.Settings.ErrorPageLang, nil)
	if err != nil {
		return nil, err
	}
	page503, err := errorPageSnippet(503, in.Settings.ErrorPage503, in.Settings.ErrorPageLang, []string{`header Retry-After "3600"`})
	if err != nil {
		return nil, err
	}
	r.add("", reservedFile, "("+ErrorSnippet404+")", []string{page404})
	r.add("", reservedFile, "("+DisabledSnippet+")", []string{page503})
	defaultSite, err := defaultSiteBody(in.Settings.DefaultSite)
	if err != nil {
		return nil, err
	}
	if defaultSite != nil {
		r.add("", reservedFile, "("+DefaultSiteSnippet+")", defaultSite)
	}

	headerSets := map[int64]models.Set{}
	snippets := map[int64]models.Set{}
	var globalHeaderSets, globalSnippets []models.Set
	seen := map[string]bool{ErrorSnippet404: true, DisabledSnippet: true, DefaultSiteSnippet: true}
	for _, group := range []struct {
		sets   []models.Set
		byID   map[int64]models.Set
		global *[]models.Set
		dir    string
	}{{in.HeaderSets, headerSets, &globalHeaderSets, dirHeaders}, {in.Snippets, snippets, &globalSnippets, dirSnippets}} {
		for _, st := range group.sets {
			if strings.HasPrefix(st.Name, ReservedPrefix) {
				return nil, i18n.Errorf("generator.reserved_name", strconv.Quote(st.Name), ReservedPrefix)
			}
			if seen[st.Name] {
				return nil, i18n.Errorf("generator.name_conflict", strconv.Quote(st.Name))
			}
			seen[st.Name] = true
			group.byID[st.ID] = st
			if st.ApplyAll {
				*group.global = append(*group.global, st)
			}
			r.add(group.dir, st.Name, "("+st.Name+")", []string{unwrapBareBlock(strings.TrimSpace(st.Body))})
		}
	}

	imports := func(links models.HostLinks) []string {
		out := []string{}
		added := map[string]bool{}
		add := func(st models.Set, ok bool) {
			if ok && st.Name != "" && !added[st.Name] {
				added[st.Name] = true
				out = append(out, "import "+st.Name)
			}
		}
		for _, st := range globalHeaderSets {
			add(st, links.UsesHeaderSet(st))
		}
		for _, st := range globalSnippets {
			add(st, links.UsesSnippet(st))
		}
		for _, id := range links.HeaderSetIDs {
			st, ok := headerSets[id]
			add(st, ok && links.UsesHeaderSet(st))
		}
		for _, id := range links.SnippetIDs {
			st, ok := snippets[id]
			add(st, ok && links.UsesSnippet(st))
		}
		return out
	}

	sitePlugins := func(links models.HostLinks, siteKey string, domains []string) []string {
		var out []string
		for _, def := range Plugins {
			p, ok := in.Plugins[def.Key]
			if !ok || !p.Enabled || def.Site == nil || !links.UsesPlugin(def.Key, p.ApplyAll) {
				continue
			}
			out = append(out, def.Site(def, p, siteKey, domains)...)
		}
		return out
	}

	certs := map[int64]models.Certificate{}
	for _, c := range in.Certificates {
		certs[c.ID] = c
	}
	// siteDNS returns the tls directive of a host with its own DNS provider,
	// which takes precedence over the global acme_dns.
	siteDNS := func(links models.HostLinks, domains []string) ([]string, error) {
		var used, args string
		for _, def := range Plugins {
			p := in.Plugins[def.Key]
			if def.DNS == nil || !p.Enabled || p.ApplyAll || !links.UsesPlugin(def.Key, false) {
				continue
			}
			if used != "" {
				return nil, i18n.Errorf("generator.two_dns_host", strings.Join(domains, ", "), used, def.Name)
			}
			used = def.Name
			var err error
			if args, err = def.DNS(def, p, in.Settings); err != nil {
				return nil, i18n.Errorf("generator.plugin_error", def.Name, err)
			}
		}
		if used == "" || in.Settings.DryRun {
			return nil, nil
		}
		return []string{"tls {\n\tdns " + strings.ReplaceAll(args, "\n", "\n\t") + "\n}"}, nil
	}
	// siteTLS returns the tls directive of a host with a custom certificate or
	// its own DNS provider.
	siteTLS := func(links models.HostLinks, scheme string, domains []string) ([]string, error) {
		if scheme == "http" {
			return nil, nil
		}
		if _, ok := certs[links.CertificateID]; !ok {
			return siteDNS(links, domains)
		}
		if !in.Settings.FileMode() {
			return nil, i18n.Errorf("generator.cert_needs_file_mode")
		}
		crt, key := CertFiles(in.Settings.CaddyDir(), links.CertificateID)
		return []string{"tls " + quoteArg(crt) + " " + quoteArg(key)}, nil
	}
	// siteScheme forces plain HTTP for sites with a domain being reissued.
	siteScheme := func(domains []string, scheme string) string {
		for _, d := range domains {
			if in.ReissueNames[strings.ToLower(d)] {
				return "http"
			}
		}
		return scheme
	}

	taken := map[string]bool{}
	for _, h := range in.ProxyHosts {
		if h.Enabled {
			for _, d := range h.DomainList() {
				taken[strings.ToLower(d)] = true
			}
		}
	}
	for _, h := range in.RedirectHosts {
		if h.Enabled {
			for _, d := range h.DomainList() {
				taken[strings.ToLower(d)] = true
			}
		}
	}
	for _, h := range in.FileHosts {
		if h.Enabled {
			for _, d := range h.DomainList() {
				taken[strings.ToLower(d)] = true
			}
		}
	}
	// A disabled host whose domain is already served by another site block would
	// make the site definition ambiguous, so it is left out.
	disabledBlock := func(kind string, id int64, domains []string, scheme string, links models.HostLinks) error {
		for _, d := range domains {
			if taken[strings.ToLower(d)] {
				return nil
			}
		}
		scheme = siteScheme(domains, scheme)
		addr, err := siteAddress(domains, scheme)
		if err != nil {
			return err
		}
		body, err := siteTLS(links, scheme, domains)
		if err != nil {
			return err
		}
		r.add(dirSites, hostFileName(kind, id, domains), addr, append(body, "import "+DisabledSnippet))
		for _, d := range domains {
			taken[strings.ToLower(d)] = true
		}
		return nil
	}

	// protect adds the named route with the access checks of a host, ending
	// with tail, and returns the line that invokes it; nil without rules.
	protect := func(kind string, id int64, domains []string, links models.HostLinks, tail []string) ([]string, error) {
		rules := hostAccessRules(in.AccessRules, links)
		if len(rules) == 0 {
			return nil, nil
		}
		entries, err := accessRoute(in.Settings, kind, id, domains, rules, tail)
		if err != nil {
			return nil, err
		}
		name := accessRouteName(kind, id)
		r.add(dirSites, hostFileName(kind, id, domains), "&("+name+")", entries)
		return []string{"invoke " + name}, nil
	}

	for _, h := range in.ProxyHosts {
		if !h.Enabled {
			if err := disabledBlock("proxy", h.ID, h.DomainList(), h.Scheme, h.HostLinks); err != nil {
				return nil, err
			}
			continue
		}
		scheme := siteScheme(h.DomainList(), h.Scheme)
		addr, err := siteAddress(h.DomainList(), scheme)
		if err != nil {
			return nil, err
		}
		tls, err := siteTLS(h.HostLinks, scheme, h.DomainList())
		if err != nil {
			return nil, err
		}
		invoke, err := protect("proxy", h.ID, h.DomainList(), h.HostLinks, nil)
		if err != nil {
			return nil, err
		}
		body := append(siteLog(in.Settings, ProxyLogger(h.ID)), tls...)
		body = append(body, invoke...)
		body = append(body, imports(h.HostLinks)...)
		body = append(body, sitePlugins(h.HostLinks, fmt.Sprintf("proxy_%d", h.ID), h.DomainList())...)
		body = append(body, reverseProxy(h))
		if extra := strings.TrimSpace(h.ExtraConfig); extra != "" {
			body = append(body, extra)
		}
		r.add(dirSites, hostFileName("proxy", h.ID, h.DomainList()), addr, body)
	}

	for _, h := range in.RedirectHosts {
		if !h.Enabled {
			if err := disabledBlock("redirect", h.ID, h.DomainList(), h.Scheme, h.HostLinks); err != nil {
				return nil, err
			}
			continue
		}
		// The other status codes send no target.
		if h.StatusCode == 0 || h.StatusCode/100 == 3 {
			if err := checkValue(h.Domains, h.Target); err != nil {
				return nil, err
			}
		}
		scheme := siteScheme(h.DomainList(), h.Scheme)
		addr, err := siteAddress(h.DomainList(), scheme)
		if err != nil {
			return nil, err
		}
		tls, err := siteTLS(h.HostLinks, scheme, h.DomainList())
		if err != nil {
			return nil, err
		}
		// Caddy runs redir before invoke, so a protected redirect moves into
		// the named route behind the checks.
		invoke, err := protect("redirect", h.ID, h.DomainList(), h.HostLinks, []string{redirect(h)})
		if err != nil {
			return nil, err
		}
		body := append(siteLog(in.Settings, RedirectLogger(h.ID)), tls...)
		body = append(body, invoke...)
		body = append(body, imports(h.HostLinks)...)
		body = append(body, sitePlugins(h.HostLinks, fmt.Sprintf("redirect_%d", h.ID), h.DomainList())...)
		if invoke == nil {
			body = append(body, redirect(h))
		}
		r.add(dirSites, hostFileName("redirect", h.ID, h.DomainList()), addr, body)
	}

	for _, h := range in.FileHosts {
		if !h.Enabled {
			if err := disabledBlock("file", h.ID, h.DomainList(), h.Scheme, h.HostLinks); err != nil {
				return nil, err
			}
			continue
		}
		scheme := siteScheme(h.DomainList(), h.Scheme)
		addr, err := siteAddress(h.DomainList(), scheme)
		if err != nil {
			return nil, err
		}
		tls, err := siteTLS(h.HostLinks, scheme, h.DomainList())
		if err != nil {
			return nil, err
		}
		invoke, err := protect("file", h.ID, h.DomainList(), h.HostLinks, nil)
		if err != nil {
			return nil, err
		}
		body := append(siteLog(in.Settings, FileLogger(h.ID)), tls...)
		body = append(body, invoke...)
		body = append(body, imports(h.HostLinks)...)
		body = append(body, sitePlugins(h.HostLinks, fmt.Sprintf("file_%d", h.ID), h.DomainList())...)
		body = append(body, fileServer(in.Settings, h)...)
		r.add(dirSites, hostFileName("file", h.ID, h.DomainList()), addr, body)
	}

	if defaultSite != nil {
		r.add(dirSites, "zz-default", "http://", []string{"import " + DefaultSiteSnippet})
		if domain := in.Settings.DefaultSite.HTTPSDomain(); domain != "" {
			// Unknown SNI names get the certificate of the catch-all domain
			// (fallback_sni), so browsers show a name mismatch warning.
			if !taken[strings.ToLower(domain)] && !in.ReissueNames[strings.ToLower(domain)] {
				r.add(dirSites, "zz-default", domain, []string{"import " + DefaultSiteSnippet})
			}
			r.add(dirSites, "zz-default", "https://", []string{"import " + DefaultSiteSnippet})
		}
	}

	return r, nil
}

func globalOptions(in Input) ([]string, error) {
	s := in.Settings
	var lines []string
	// An import from an older version can have stored these with their quotes.
	if v := unquoteToken(strings.TrimSpace(s.AdminListen)); v != "" {
		lines = append(lines, "admin "+quoteArg(v))
	}
	if v := unquoteToken(strings.TrimSpace(s.ACMEEmail)); v != "" {
		lines = append(lines, "email "+quoteArg(v))
	}
	if s.DryRun {
		lines = append(lines, "local_certs")
	}
	if domain := s.DefaultSite.HTTPSDomain(); domain != "" {
		lines = append(lines, "fallback_sni "+domain)
	}
	lines = append(lines, systemLog(s)...)
	var dnsPlugin string
	for _, def := range Plugins {
		p, ok := in.Plugins[def.Key]
		if !ok || !p.Enabled {
			continue
		}
		if def.DNS != nil {
			if p.ApplyAll {
				if dnsPlugin != "" {
					return nil, i18n.Errorf("generator.two_dns", dnsPlugin, def.Name)
				}
				dnsPlugin = def.Name
			}
			args, err := def.DNS(def, p, s)
			if err != nil {
				return nil, i18n.Errorf("generator.plugin_error", def.Name, err)
			}
			if p.ApplyAll && !s.DryRun {
				lines = append(lines, "acme_dns "+args)
			}
		}
		if def.Global != nil {
			pl, err := def.Global(def, p, in)
			if err != nil {
				return nil, err
			}
			lines = append(lines, pl...)
		}
	}
	if v := strings.TrimSpace(s.GlobalExtra); v != "" {
		lines = append(lines, v)
	}
	return lines, nil
}

func siteAddress(domains []string, scheme string) (string, error) {
	if len(domains) == 0 {
		return "", i18n.Errorf("generator.no_domain")
	}
	out := make([]string, len(domains))
	for i, d := range domains {
		switch scheme {
		case "http":
			out[i] = "http://" + d
		case "https":
			out[i] = "https://" + d
		default:
			out[i] = d
		}
	}
	return strings.Join(out, ", "), nil
}

func reverseProxy(h models.ProxyHost) string {
	dest := strings.TrimSpace(h.Destination)
	switch h.UpstreamScheme {
	case "https":
		return "reverse_proxy https://" + dest
	case "https_insecure":
		return "reverse_proxy https://" + dest + " {\n\ttransport http {\n\t\ttls_insecure_skip_verify\n\t}\n}"
	default:
		return "reverse_proxy " + dest
	}
}

func redirect(h models.RedirectHost) string {
	code := h.StatusCode
	if code == 0 {
		code = 301
	}
	if code < 300 || code > 399 {
		return "respond " + strconv.Itoa(code)
	}
	target := strings.TrimRight(strings.TrimSpace(h.Target), "/")
	if !strings.Contains(target, "://") {
		switch h.ForwardScheme {
		case "http":
			target = "http://" + target
		case "https":
			target = "https://" + target
		default:
			target = "{scheme}://" + target
		}
	}
	if h.PreservePath {
		target += "{uri}"
	}
	return "redir " + quoteArg(target) + " " + strconv.Itoa(code)
}

// listingTemplate is the browse template in the template assets folder.
const listingTemplate = "listing.html"

func fileServer(s models.Settings, h models.FileHost) []string {
	out := []string{"root * " + quoteArg(s.FilePath(h.Folder))}
	o := h.FileHostOptions

	var browse []string
	if h.Browse {
		if o.RevealSymlinks {
			browse = append(browse, "reveal_symlinks")
		}
		if o.SortBy != "" || o.SortOrder != "" {
			by := o.SortBy
			if by == "" {
				by = "name"
			}
			browse = append(browse, strings.TrimSpace("sort "+by+" "+o.SortOrder))
		}
		if o.FileLimit > 0 {
			browse = append(browse, "file_limit "+strconv.Itoa(o.FileLimit))
		}

		// The browse template reads layout and limit only from the query, so
		// the defaults are added to directory requests that carry no query.
		var query []string
		if o.Layout != "" {
			query = append(query, "layout="+o.Layout)
		}
		if o.PageLimit > 0 {
			query = append(query, "limit="+strconv.Itoa(o.PageLimit))
		}
		if len(query) > 0 {
			out = append(out,
				"@cpm_browse_defaults {\n\tpath */\n\texpression {query} == \"\"\n}",
				"rewrite @cpm_browse_defaults ?"+strings.Join(query, "&"))
		}
	}

	var opts []string
	if hide := o.HideList(); len(hide) > 0 {
		opts = append(opts, "hide "+quoteArgs(hide))
	}
	if index := o.IndexList(); len(index) > 0 {
		opts = append(opts, "index "+quoteArgs(index))
	}
	if o.DisableCanonicalURIs {
		opts = append(opts, "disable_canonical_uris")
	}
	if h.Browse {
		// Caddy's own listing with the CPM branding; the inline form of
		// `file_server browse` takes no template, so it always goes in the block.
		line := "browse " + quoteArg(s.TemplateAssetsPath()+"/"+listingTemplate)
		if len(browse) > 0 {
			line += " {\n" + indent(strings.Join(browse, "\n")) + "}"
		}
		opts = append(opts, line)
	}

	serve := "file_server"
	if len(opts) > 0 {
		serve += " {\n" + indent(strings.Join(opts, "\n")) + "}"
	}
	tpl := h.ActiveTemplate()
	if tpl == "" {
		if !h.Browse {
			return append(out, serve)
		}
		routes := append([]string{out[0]}, assetsRoutes(s)...)
		routes = append(routes, out[1:]...)
		return append(routes, serve)
	}
	routes := []string{out[0]}
	routes = append(routes, templateRoutes(s, tpl, o.IndexList())...)
	routes = append(routes, out[1:]...)
	return append(routes, "handle {\n"+indent(serve)+"}")
}

// assetsRoutes serve the scripts, styles and translations of the listing and
// the templates below /.cpm/. Caddy's listing sends a CSP without
// connect-src, which would block the fetches of the account menu.
func assetsRoutes(s models.Settings) []string {
	return []string{
		"header >Content-Security-Policy \"default-src 'none';\" \"default-src 'none'; connect-src 'self';\"",
		"handle_path /.cpm/* {\n\troot * " + quoteArg(s.TemplateAssetsPath()) + "\n\tfile_server\n}",
	}
}

// templateRoutes serves the template page for page loads of the browser
// (Accept text/html) and its assets below /.cpm/; fetches and media requests
// of the page fall through to the file_server. The page and the JSON listing
// share a URL, so responses vary on Accept to keep browser caches apart.
func templateRoutes(s models.Settings, tpl string, index []string) []string {
	assets := quoteArg(s.TemplateAssetsPath())
	paths := "*/"
	if tpl == "wiki" {
		paths += " *.md *.markdown"
	}
	if len(index) == 0 {
		index = []string{"index.html", "index.txt"}
	}
	files := make([]string, len(index))
	for i, f := range index {
		files[i] = quoteArg("{path}" + f)
	}
	return append(append([]string{"header Vary Accept"}, assetsRoutes(s)...),
		"@cpm_template {\n\theader Accept *text/html*\n\tpath " + paths + "\n\tnot file " + strings.Join(files, " ") + "\n}",
		"handle @cpm_template {\n\troot * "+assets+"\n\trewrite * /"+tpl+".html\n\tfile_server\n}")
}

func quoteArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quoteArg(a)
	}
	return strings.Join(q, " ")
}

// writeBlock writes `header {` + indented entries + `}`; with an empty header
// it writes the global options block.
func writeBlock(b *strings.Builder, header string, entries []string) {
	if header == "" {
		b.WriteString("{\n")
	} else {
		b.WriteString(header + " {\n")
	}
	for _, e := range entries {
		b.WriteString(indent(e))
	}
	b.WriteString("}\n\n")
}

func indent(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\r\n \t"), "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			b.WriteString("\n")
			continue
		}
		b.WriteString("\t" + line + "\n")
	}
	return b.String()
}

var wrapperRe = regexp.MustCompile(`(?s)^\(([A-Za-z0-9_-]+)\)\s*\{\s*\n(.*)\n\s*\}$`)

// NormalizeSetBody accepts either the inner body of a snippet or a complete
// `(name) { ... }` definition, optionally preceded by `# description` lines.
// It returns the dedented body plus the name and description found around a
// wrapper (both empty when there was none).
func NormalizeSetBody(body string) (string, string, string) {
	t := strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	lines := strings.Split(t, "\n")
	n := 0
	for n < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[n]), "#") {
		n++
	}
	name, desc := "", ""
	if m := wrapperRe.FindStringSubmatch(strings.Join(lines[n:], "\n")); m != nil {
		name, desc = m[1], commentText(lines[:n])
		t = dedent(m[2])
	}
	return unwrapBareBlock(strings.TrimSpace(t)), name, desc
}

// unwrapBareBlock strips braces around the whole body: imported into a site,
// a bare `{ ... }` closes the site block and Caddy rejects the config.
func unwrapBareBlock(t string) string {
	for strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		inner, next, _, err := readBraceBody(t, 0)
		if err != nil || next != len(t) {
			break
		}
		t = strings.TrimSpace(dedent(strings.Trim(inner, "\n")))
	}
	return t
}

func dedent(s string) string {
	lines := strings.Split(s, "\n")
	minIndent := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if minIndent == -1 || n < minIndent {
			minIndent = n
		}
	}
	if minIndent <= 0 {
		return s
	}
	for i, l := range lines {
		if len(l) >= minIndent {
			lines[i] = l[minIndent:]
		} else {
			lines[i] = strings.TrimLeft(l, " \t")
		}
	}
	return strings.Join(lines, "\n")
}
