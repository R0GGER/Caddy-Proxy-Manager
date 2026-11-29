package web

import (
	"bytes"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"cpm/docs"
)

const (
	docsIndex = "README"
	// docsPagesSection is the list of pages in README.md; the sidebar
	// replaces it in the app.
	docsPagesSection = "Pages"
)

var (
	docsPageRe  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	docsImageRe = regexp.MustCompile(`^[A-Za-z0-9_-]+\.(png|jpe?g|gif|webp)$`)
	docsImages  = func() fs.FS {
		sub, err := fs.Sub(docs.FS, "images")
		if err != nil {
			panic(err)
		}
		return sub
	}()
	// docsNavRe finds links to other pages in README.md; their order is the
	// order of the sidebar.
	docsNavRe = regexp.MustCompile(`\[([^\]]+)\]\(([A-Za-z0-9_-]+)\.md\)`)

	docsTitleKey = parser.NewContextKey()
	docsTOCKey   = parser.NewContextKey()

	docsMarkdown = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithASTTransformers(util.Prioritized(docsTransformer{}, 100)),
		),
	)
)

type docsHeading struct {
	ID    string
	Text  string
	Level int
}

type docsNavItem struct {
	Name  string
	Title string
	Href  string
}

type docsData struct {
	HTML   template.HTML
	Active string
	Pages  []docsNavItem
	TOC    []docsHeading
	Search []docsSection
}

// docsSection is one entry of the search index: the text of a page up to
// its next H2 or H3 heading.
type docsSection struct {
	Page    string `json:"page"`
	Heading string `json:"heading"`
	Href    string `json:"href"`
	Text    string `json:"text"`
}

func (s *Server) docsPage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("page")
	if name == "" {
		name = docsIndex
	}
	if !docsPageRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	src, err := fs.ReadFile(docs.FS, name+".md")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	doc, err := renderDoc(src)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	title := doc.Title
	if title == "" {
		title = s.T(r, "nav.documentation")
	}
	s.page(w, r, http.StatusOK, "docs", title, "docs", docsData{HTML: doc.HTML, Active: name, Pages: docsPages(), TOC: doc.TOC, Search: docsSearchIndex()})
}

// docsSearchIndex splits every page into sections for the search box.
var docsSearchIndex = sync.OnceValue(func() []docsSection {
	var out []docsSection
	for _, p := range docsPages() {
		src, err := fs.ReadFile(docs.FS, p.Name+".md")
		if err != nil {
			continue
		}
		root := docsMarkdown.Parser().Parse(text.NewReader(src), parser.WithContext(parser.NewContext()))
		cur := docsSection{Page: p.Title, Href: p.Href}
		var body []string
		flush := func() {
			if t := strings.Join(strings.Fields(strings.Join(body, " ")), " "); t != "" || cur.Heading != "" {
				cur.Text = t
				out = append(out, cur)
			}
			body = nil
		}
		for c := root.FirstChild(); c != nil; c = c.NextSibling() {
			if h, ok := c.(*ast.Heading); ok && (h.Level == 2 || h.Level == 3) {
				flush()
				cur = docsSection{Page: p.Title, Heading: nodeText(h, src), Href: p.Href}
				if id, ok := h.AttributeString("id"); ok {
					if b, ok := id.([]byte); ok {
						cur.Href = p.Href + "#" + string(b)
					}
				}
				continue
			}
			body = append(body, blockText(c, src))
		}
		flush()
	}
	return out
})

// blockText returns the plain text of a block, including code blocks.
func blockText(n ast.Node, src []byte) string {
	var b strings.Builder
	ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if c.Type() == ast.TypeBlock {
				b.WriteByte(' ')
			}
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			lines := t.Lines()
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				b.Write(seg.Value(src))
				b.WriteByte(' ')
			}
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			b.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

func (s *Server) docsImage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !docsImageRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	if _, err := fs.Stat(docsImages, name); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFileFS(w, r, docsImages, name)
}

type renderedDoc struct {
	HTML  template.HTML
	Title string
	TOC   []docsHeading
}

// renderDoc converts markdown to HTML. Raw HTML in the markdown is escaped,
// so the result is safe to embed.
func renderDoc(src []byte) (renderedDoc, error) {
	var buf bytes.Buffer
	ctx := parser.NewContext()
	if err := docsMarkdown.Convert(src, &buf, parser.WithContext(ctx)); err != nil {
		return renderedDoc{}, err
	}
	title, _ := ctx.Get(docsTitleKey).(string)
	toc, _ := ctx.Get(docsTOCKey).([]docsHeading)
	return renderedDoc{HTML: template.HTML(buf.String()), Title: title, TOC: toc}, nil
}

// docsPages lists README.md first, then the pages in the order README.md
// links to them, then any remaining pages.
var docsPages = sync.OnceValue(func() []docsNavItem {
	pages := []docsNavItem{{Name: docsIndex, Title: "Overview", Href: "/docs"}}
	seen := map[string]bool{docsIndex: true}
	add := func(name, title string) {
		if seen[name] {
			return
		}
		src, err := fs.ReadFile(docs.FS, name+".md")
		if err != nil {
			return
		}
		seen[name] = true
		if title == "" {
			if d, err := renderDoc(src); err == nil {
				title = d.Title
			}
		}
		if title == "" {
			title = name
		}
		pages = append(pages, docsNavItem{Name: name, Title: title, Href: "/docs/" + name})
	}
	index, _ := fs.ReadFile(docs.FS, docsIndex+".md")
	for _, m := range docsNavRe.FindAllSubmatch(index, -1) {
		add(string(m[2]), string(m[1]))
	}
	files, _ := fs.Glob(docs.FS, "*.md")
	for _, f := range files {
		add(strings.TrimSuffix(f, ".md"), "")
	}
	return pages
})

// docsTransformer points relative links to other docs pages at /docs/,
// opens external links in a new tab and collects the H2/H3 headings for the
// table of contents. The first H1 is removed because it is shown as the page
// title.
type docsTransformer struct{}

func (docsTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	src := reader.Source()
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		if h, ok := c.(*ast.Heading); ok && h.Level == 1 {
			pc.Set(docsTitleKey, nodeText(h, src))
			doc.RemoveChild(doc, h)
			break
		}
	}
	removeSection(doc, docsPagesSection, src)
	var toc []docsHeading
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch l := n.(type) {
		case *ast.Heading:
			if id, ok := l.AttributeString("id"); ok && (l.Level == 2 || l.Level == 3) {
				if b, ok := id.([]byte); ok {
					toc = append(toc, docsHeading{ID: string(b), Text: nodeText(l, src), Level: l.Level})
				}
			}
		case *ast.Link:
			if dest, ok := docsHref(string(l.Destination)); ok {
				l.Destination = []byte(dest)
			} else if isExternal(string(l.Destination)) {
				setNewTab(l)
			}
		case *ast.AutoLink:
			setNewTab(l)
		case *ast.Image:
			if dest := string(l.Destination); !isExternal(dest) && !strings.HasPrefix(dest, "/") {
				l.Destination = []byte("/docs/" + strings.TrimPrefix(dest, "./"))
			}
			l.SetAttributeString("loading", "lazy")
		}
		return ast.WalkContinue, nil
	})
	pc.Set(docsTOCKey, toc)
}

// removeSection drops the H2 section with the given title, up to the next
// H1 or H2.
func removeSection(doc *ast.Document, title string, src []byte) {
	var start ast.Node
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		if h, ok := c.(*ast.Heading); ok && h.Level == 2 && nodeText(h, src) == title {
			start = h
			break
		}
	}
	for c := start; c != nil; {
		next := c.NextSibling()
		doc.RemoveChild(doc, c)
		if h, ok := next.(*ast.Heading); ok && h.Level <= 2 {
			break
		}
		c = next
	}
}

// nodeText returns the plain text of an inline container such as a heading.
func nodeText(n ast.Node, src []byte) string {
	var b strings.Builder
	ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch t := c.(type) {
			case *ast.Text:
				b.Write(t.Segment.Value(src))
				if t.SoftLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.String:
				b.Write(t.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

// docsHref rewrites "page.md#anchor" to "/docs/page#anchor".
func docsHref(dest string) (string, bool) {
	page, anchor, _ := strings.Cut(dest, "#")
	page = strings.TrimPrefix(page, "./")
	name, ok := strings.CutSuffix(page, ".md")
	if !ok || !docsPageRe.MatchString(name) {
		return "", false
	}
	href := "/docs"
	if name != docsIndex {
		href += "/" + name
	}
	if anchor != "" {
		href += "#" + anchor
	}
	return href, true
}

func isExternal(dest string) bool {
	return strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://")
}

func setNewTab(n ast.Node) {
	n.SetAttributeString("target", "_blank")
	n.SetAttributeString("rel", "noopener noreferrer")
}
