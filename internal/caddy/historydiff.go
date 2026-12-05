package caddy

import (
	"strings"
)

// Change kinds of a site between two versions of the config.
const (
	SiteAdded   = "added"
	SiteChanged = "changed"
	SiteRemoved = "removed"
)

// SiteChange is a site block that differs between two versions.
type SiteChange struct {
	Addresses []string
	Kind      string
}

// Changes summarizes how a Caddyfile differs from the version before it.
type Changes struct {
	// Initial means there is no earlier version to compare with.
	Initial       bool
	Sites         []SiteChange
	GlobalChanged bool
	Snippets      []string
}

// Empty reports whether nothing differs, e.g. for a re-apply.
func (c Changes) Empty() bool {
	return !c.Initial && len(c.Sites) == 0 && !c.GlobalChanged && len(c.Snippets) == 0
}

type block struct {
	header, text string
}

// splitBlocks splits a flat Caddyfile as written by writeBlock into its
// top-level blocks; the global options block has an empty header.
func splitBlocks(caddyfile string) []block {
	var out []block
	var cur *block
	var b strings.Builder
	var route string
	for _, line := range strings.Split(caddyfile, "\n") {
		if cur == nil {
			trimmed := strings.TrimSpace(line)
			if line == "" || line[0] == ' ' || line[0] == '\t' || !strings.HasSuffix(trimmed, "{") {
				continue
			}
			cur = &block{header: strings.TrimSpace(strings.TrimSuffix(trimmed, "{"))}
			b.Reset()
			continue
		}
		if line == "}" {
			// A named route is written just before the site that invokes
			// it, so its changes count as changes of that site.
			if strings.HasPrefix(cur.header, "&(") {
				route += cur.header + "\n" + b.String()
			} else {
				cur.text = route + b.String()
				route = ""
				out = append(out, *cur)
			}
			cur = nil
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return out
}

func isSnippet(header string) bool {
	return strings.HasPrefix(header, "(") && strings.HasSuffix(header, ")")
}

// siteAddresses returns the domains of a site header without scheme; a
// catch-all address such as "https://" is kept as is.
func siteAddresses(header string) []string {
	var out []string
	for _, a := range strings.Split(header, ",") {
		a = strings.TrimSpace(a)
		if host := strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://"); host != "" {
			a = host
		}
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

// CompareConfigs lists the sites, snippets and global options that differ
// between two flat Caddyfiles.
func CompareConfigs(old, new string) Changes {
	var c Changes
	oldBlocks := map[string]string{}
	for _, b := range splitBlocks(old) {
		oldBlocks[b.header] += b.text
	}
	newBlocks := map[string]string{}
	var order []string
	for _, b := range splitBlocks(new) {
		if _, ok := newBlocks[b.header]; !ok {
			order = append(order, b.header)
		}
		newBlocks[b.header] += b.text
	}
	record := func(header, kind string) {
		switch {
		case header == "":
			c.GlobalChanged = true
		case isSnippet(header):
			c.Snippets = append(c.Snippets, strings.TrimSuffix(strings.TrimPrefix(header, "("), ")"))
		default:
			c.Sites = append(c.Sites, SiteChange{Addresses: siteAddresses(header), Kind: kind})
		}
	}
	for _, h := range order {
		prev, ok := oldBlocks[h]
		switch {
		case !ok:
			record(h, SiteAdded)
		case prev != newBlocks[h]:
			record(h, SiteChanged)
		}
	}
	for _, b := range splitBlocks(old) {
		if _, ok := newBlocks[b.header]; !ok {
			record(b.header, SiteRemoved)
			newBlocks[b.header] = ""
		}
	}
	return c
}

// DiffLine is one line of a diff; Op is '+', '-' or ' '.
type DiffLine struct {
	Op   string
	Text string
	// OldNo and NewNo are 1-based line numbers, 0 when the line is absent.
	OldNo, NewNo int
}

// Hunk is a run of changed lines with surrounding context.
type Hunk []DiffLine

const (
	diffContext = 3
	// diffMaxCells bounds the LCS table; larger changes are shown as a full
	// replacement of the differing middle part.
	diffMaxCells = 4_000_000
)

// DiffLines returns the line diff between two texts as hunks with context.
func DiffLines(old, new string) []Hunk {
	a := strings.Split(strings.TrimRight(old, "\n"), "\n")
	b := strings.Split(strings.TrimRight(new, "\n"), "\n")
	if old == "" {
		a = nil
	}
	if new == "" {
		b = nil
	}

	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}

	var lines []DiffLine
	for i := 0; i < pre; i++ {
		lines = append(lines, DiffLine{Op: " ", Text: a[i], OldNo: i + 1, NewNo: i + 1})
	}
	lines = append(lines, diffMiddle(a[pre:len(a)-suf], b[pre:len(b)-suf], pre)...)
	for i := 0; i < suf; i++ {
		ai, bi := len(a)-suf+i, len(b)-suf+i
		lines = append(lines, DiffLine{Op: " ", Text: a[ai], OldNo: ai + 1, NewNo: bi + 1})
	}
	return hunks(lines)
}

// diffMiddle diffs the part between the common prefix and suffix; offset is
// the length of that prefix.
func diffMiddle(a, b []string, offset int) []DiffLine {
	var out []DiffLine
	if len(a)*len(b) > diffMaxCells {
		for i, l := range a {
			out = append(out, DiffLine{Op: "-", Text: l, OldNo: offset + i + 1})
		}
		for i, l := range b {
			out = append(out, DiffLine{Op: "+", Text: l, NewNo: offset + i + 1})
		}
		return out
	}
	// lcs[i][j] is the LCS length of a[i:] and b[j:].
	w := len(b) + 1
	lcs := make([]int32, (len(a)+1)*w)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, DiffLine{Op: " ", Text: a[i], OldNo: offset + i + 1, NewNo: offset + j + 1})
			i++
			j++
		case i < len(a) && (j == len(b) || lcs[(i+1)*w+j] >= lcs[i*w+j+1]):
			out = append(out, DiffLine{Op: "-", Text: a[i], OldNo: offset + i + 1})
			i++
		default:
			out = append(out, DiffLine{Op: "+", Text: b[j], NewNo: offset + j + 1})
			j++
		}
	}
	return out
}

// hunks groups changed lines with diffContext lines of context around them.
func hunks(lines []DiffLine) []Hunk {
	var out []Hunk
	start, end := -1, -1
	for i, l := range lines {
		if l.Op == " " {
			continue
		}
		lo, hi := max(i-diffContext, 0), min(i+diffContext+1, len(lines))
		if start >= 0 && lo <= end {
			end = max(end, hi)
			continue
		}
		if start >= 0 {
			out = append(out, Hunk(lines[start:end]))
		}
		start, end = lo, hi
	}
	if start >= 0 {
		out = append(out, Hunk(lines[start:end]))
	}
	return out
}
