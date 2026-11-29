package web

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"cpm/docs"
)

func TestDocsHref(t *testing.T) {
	cases := map[string]string{
		"installation.md": "/docs/installation",
		"./plugins.md":    "/docs/plugins",
		"README.md":       "/docs",
		"installation.md#2b-app-only-caddy-on-the-host": "/docs/installation#2b-app-only-caddy-on-the-host",
	}
	for in, want := range cases {
		if got, ok := docsHref(in); !ok || got != want {
			t.Errorf("docsHref(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"https://caddyserver.com", "#anchor", "../secret.md", "image.png"} {
		if got, ok := docsHref(in); ok {
			t.Errorf("docsHref(%q) = %q, want unchanged", in, got)
		}
	}
}

func TestRenderDocs(t *testing.T) {
	src, err := fs.ReadFile(docs.FS, "installation.md")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := renderDoc(src)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Installation" {
		t.Fatalf("title: %q", doc.Title)
	}
	html := string(doc.HTML)
	if !strings.Contains(html, `id="2b-app-only-caddy-on-the-host"`) {
		t.Fatalf("heading anchor missing: %s", html)
	}
	if strings.Contains(html, "<h1") {
		t.Fatalf("first H1 should be removed: %s", html)
	}
	want := docsHeading{ID: "2b-app-only-caddy-on-the-host", Text: "2b. App only (Caddy on the host)", Level: 2}
	if !slices.Contains(doc.TOC, want) {
		t.Fatalf("TOC missing %+v: %+v", want, doc.TOC)
	}

	src, _ = fs.ReadFile(docs.FS, "using-cpm.md")
	doc, _ = renderDoc(src)
	if !strings.Contains(string(doc.HTML), `src="/docs/images/cloudflare-api-token.png"`) {
		t.Fatalf("image path not rewritten: %s", doc.HTML)
	}

	src, _ = fs.ReadFile(docs.FS, "troubleshooting.md")
	doc, _ = renderDoc(src)
	html = string(doc.HTML)
	if !strings.Contains(html, `href="/docs/installation#2b-app-only-caddy-on-the-host"`) || !strings.Contains(html, `href="/docs"`) {
		t.Fatalf("links not rewritten: %s", html)
	}

	src, _ = fs.ReadFile(docs.FS, "README.md")
	doc, _ = renderDoc(src)
	html = string(doc.HTML)
	if !strings.Contains(html, "<table>") {
		t.Fatalf("tables not rendered: %s", html)
	}
	if strings.Contains(html, `id="pages"`) || strings.Contains(html, `href="/docs/installation"`) || !strings.Contains(html, `id="how-it-works"`) {
		t.Fatalf("Pages section should be removed, the rest kept: %s", html)
	}
	for _, h := range doc.TOC {
		if h.Text == docsPagesSection {
			t.Fatalf("Pages section still in TOC: %+v", doc.TOC)
		}
	}
	if !regexp.MustCompile(`href="https://caddyserver.com"[^>]*target="_blank"`).MatchString(html) {
		t.Fatalf("external link should open in a new tab: %s", html)
	}
	if strings.Contains(html, ".md\"") {
		t.Fatalf("unrewritten .md link: %s", html)
	}
}

func TestDocsPages(t *testing.T) {
	var got []string
	for _, p := range docsPages() {
		got = append(got, p.Name+"="+p.Title)
	}
	want := []string{"README=Overview", "installation=Installation", "configuration=Configuration", "using-cpm=Using CPM",
		"plugins=Plugins", "security=Security", "troubleshooting=Troubleshooting"}
	if !slices.Equal(got, want) {
		t.Fatalf("pages: %v", got)
	}
}

func TestDocsSearchIndex(t *testing.T) {
	var catchAll, intro *docsSection
	for i, s := range docsSearchIndex() {
		if s.Heading == "Catch-all 404 page with Cloudflare" {
			catchAll = &docsSearchIndex()[i]
		}
		if s.Page == "Overview" && s.Heading == "" {
			intro = &docsSearchIndex()[i]
		}
		if s.Page == "Overview" && s.Heading == docsPagesSection {
			t.Fatalf("hidden Pages section is in the index")
		}
	}
	if catchAll == nil || catchAll.Page != "Using CPM" || catchAll.Href != "/docs/using-cpm#catch-all-404-page-with-cloudflare" ||
		!strings.Contains(catchAll.Text, "Specific zone") {
		t.Fatalf("catch-all section: %+v", catchAll)
	}
	if intro == nil || intro.Href != "/docs" || !strings.Contains(intro.Text, "homelabs") {
		t.Fatalf("overview intro: %+v", intro)
	}
	for _, s := range docsSearchIndex() {
		if s.Heading == "Upgrading" && !strings.Contains(s.Text, "docker compose pull") {
			t.Fatalf("code blocks should be searchable: %+v", s)
		}
	}
}

// Every image in the docs must exist and be servable.
func TestDocsImagesExist(t *testing.T) {
	files, _ := fs.Glob(docs.FS, "*.md")
	imgRe := regexp.MustCompile(`!\[[^\]]*\]\(images/([^)]+)\)`)
	for _, f := range files {
		b, _ := fs.ReadFile(docs.FS, f)
		for _, m := range imgRe.FindAllStringSubmatch(string(b), -1) {
			if !docsImageRe.MatchString(m[1]) {
				t.Errorf("%s: image name %s is not allowed", f, m[1])
			}
			if _, err := fs.Stat(docsImages, m[1]); err != nil {
				t.Errorf("%s: missing image %s", f, m[1])
			}
		}
	}
}

// Every relative link in the docs must point at an existing page.
func TestDocsLinksResolve(t *testing.T) {
	files, _ := fs.Glob(docs.FS, "*.md")
	linkRe := regexp.MustCompile(`\]\(([^)#]+\.md)(?:#([^)]+))?\)`)
	for _, f := range files {
		b, _ := fs.ReadFile(docs.FS, f)
		for _, m := range linkRe.FindAllStringSubmatch(string(b), -1) {
			src, err := fs.ReadFile(docs.FS, m[1])
			if err != nil {
				t.Errorf("%s: broken link %s", f, m[1])
				continue
			}
			if m[2] == "" {
				continue
			}
			doc, _ := renderDoc(src)
			if !strings.Contains(string(doc.HTML), `id="`+m[2]+`"`) {
				t.Errorf("%s: link %s#%s points to a missing heading", f, m[1], m[2])
			}
		}
	}
}
