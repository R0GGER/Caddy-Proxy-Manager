package web

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

type fakeCaddy struct {
	mu     sync.Mutex
	loaded string
	// reject makes /adapt fail for bodies that contain it.
	reject string
}

func (f *fakeCaddy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	switch r.URL.Path {
	case "/config/":
		w.Write([]byte(`{}`))
	case "/adapt":
		if f.reject != "" && strings.Contains(string(body), f.reject) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"File to import not found"}`))
			return
		}
		w.Write([]byte(`{"result":{}}`))
	case "/load":
		f.loaded = string(body)
	}
}

var csrfRe = regexp.MustCompile(`name="csrf-token" content="([0-9a-f]+)"`)

type client struct {
	t    *testing.T
	base string
	http *http.Client
	csrf string
	// lang is sent as Accept-Language on GET requests when set.
	lang string
}

func (c *client) get(path string, wantStatus int) string {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, c.base+path, nil)
	req.Header.Set("X-Requested-With", "fetch")
	if c.lang != "" {
		req.Header.Set("Accept-Language", c.lang)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("GET %s: status %d, want %d\n%s", path, resp.StatusCode, wantStatus, b)
	}
	if m := csrfRe.FindSubmatch(b); m != nil {
		c.csrf = string(m[1])
	}
	return string(b)
}

func (c *client) post(path string, form url.Values, wantStatus int) *http.Response {
	c.t.Helper()
	form.Set("csrf_token", c.csrf)
	resp, err := c.http.PostForm(c.base+path, form)
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("POST %s: status %d, want %d", path, resp.StatusCode, wantStatus)
	}
	return resp
}

func TestEndToEnd(t *testing.T) {
	fc := &fakeCaddy{}
	caddySrv := httptest.NewServer(fc)
	defer caddySrv.Close()

	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	store.SetSetting(models.KeyCaddyAdminURL, caddySrv.URL)

	logStore, err := logs.Open(filepath.Join(t.TempDir(), "logs"))
	if err != nil {
		t.Fatal(err)
	}
	defer logStore.Close()
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, health.New(store), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}

	// No users yet: everything redirects to setup.
	c.get("/", http.StatusSeeOther)
	c.get("/setup", http.StatusOK)

	// CSRF is enforced.
	if resp, _ := c.http.PostForm(srv.URL+"/setup", url.Values{"email": {"a@b.nl"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected CSRF rejection, got %d", resp.StatusCode)
	}

	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)

	c.get("/", http.StatusSeeOther)
	for _, p := range []string{"/hosts/proxy", "/hosts/redirect", "/hosts/file", "/headers", "/headers/new", "/snippets", "/snippets/1",
		"/global", "/global/certificates", "/global/interface", "/global/login", "/global/storage", "/global/caddyfile", "/global/history", "/options/plugins", "/logs", "/users", "/hosts/proxy/new/form", "/hosts/redirect/new/form", "/hosts/file/new/form", "/users/new/form", "/users/1/form", "/docs", "/docs/installation"} {
		c.get(p, http.StatusOK)
	}
	if body := c.get("/docs", http.StatusOK); !strings.Contains(body, `href="/docs/installation"`) || !strings.Contains(body, "Caddy Proxy Manager documentation") {
		t.Fatalf("docs index: %s", body)
	}
	if body := c.get("/docs/installation", http.StatusOK); !strings.Contains(body, `href="/docs/installation" aria-current="page"`) ||
		!strings.Contains(body, `href="#2b-app-only-caddy-on-the-host"`) ||
		!strings.Contains(body, `data-docs-search`) || !strings.Contains(body, `"href":"/docs/using-cpm#catch-all-404-page-with-cloudflare"`) {
		t.Fatalf("docs sidebar or table of contents missing: %s", body)
	}
	if body := c.get("/docs/images/cloudflare-api-token.png", http.StatusOK); !strings.HasPrefix(body, "\x89PNG") {
		t.Fatalf("docs image not served")
	}
	c.get("/docs/images/nope.png", http.StatusNotFound)
	c.get("/docs/images/..%2Fembed.go", http.StatusNotFound)
	c.get("/docs/nope", http.StatusNotFound)
	c.get("/docs/..%2Fgo.mod", http.StatusNotFound)
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `href="#navbar-help"`) {
		t.Fatal("Help menu missing by default")
	}
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "favicons": {"on"}}, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); strings.Contains(body, `href="#navbar-help"`) {
		t.Fatal("Help menu still shown after disabling it")
	}
	if st, _ := store.GetSettings(); !st.HelpDisabled {
		t.Fatal("HelpDisabled not saved")
	}
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "favicons": {"on"}, "help": {"on"}}, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `href="#navbar-help"`) {
		t.Fatal("Help menu missing after enabling it")
	}

	// A fixed primary color is stored and rendered as data-bs-theme-primary;
	// without one every menu item keeps its own color.
	if body := c.get("/hosts/proxy", http.StatusOK); strings.Contains(body, `data-bs-theme-primary`) {
		t.Fatal("primary color rendered without being set")
	}
	c.post("/global", url.Values{"section": {"certificates"}, "acme_email": {"me@example.com"}, "dry_run": {"on"}}, http.StatusSeeOther)
	c.post("/global", url.Values{"section": {"interface"}, "favicons": {"on"}, "help": {"on"}, "primary_color": {"teal"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); !st.DryRun || st.ACMEEmail != "me@example.com" || st.CaddyAdminURL != caddySrv.URL {
		t.Fatalf("saving the interface section changed other sections: %+v", st)
	}
	c.post("/global", url.Values{"section": {"certificates"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.DryRun || st.PrimaryColor != "teal" || st.HelpDisabled {
		t.Fatalf("saving the certificates section: %+v", st)
	}
	if st, _ := store.GetSettings(); st.PrimaryColor != "teal" {
		t.Fatalf("primary color not saved: %q", st.PrimaryColor)
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `data-bs-theme-primary="teal"`) {
		t.Fatal("primary color not rendered")
	}
	if body := c.get("/global/interface", http.StatusOK); !regexp.MustCompile(`value="teal" class="form-colorinput-input"[^>]*checked>`).MatchString(body) {
		t.Fatal("primary color not selected in the form")
	}
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "favicons": {"on"}, "help": {"on"}, "primary_color": {"blue"}}, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `data-bs-theme-primary="blue"`) {
		t.Fatal("fixed blue not rendered")
	}
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "favicons": {"on"}, "help": {"on"}, "primary_color": {""}}, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); strings.Contains(body, `data-bs-theme-primary`) {
		t.Fatal("color per menu item not restored")
	}
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "favicons": {"on"}, "help": {"on"}, "primary_color": {"x\" onload"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.PrimaryColor != "" {
		t.Fatalf("invalid primary color stored: %q", st.PrimaryColor)
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `--logo-color: var(--tblr-blue)`) {
		t.Fatal("default logo color not rendered")
	}
	c.post("/global", url.Values{"section": {"interface"}, "favicons": {"on"}, "help": {"on"}, "logo_color": {"dark"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.LogoColor != "dark" || st.PrimaryColor != "" {
		t.Fatalf("logo color not saved on its own: %+v", st)
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `--logo-color: var(--tblr-dark)`) || strings.Contains(body, `data-bs-theme-primary`) {
		t.Fatal("logo color not rendered separately from the primary color")
	}
	if body := c.get("/global/interface", http.StatusOK); !regexp.MustCompile(`name="logo_color" type="radio" value="dark"[^>]*checked>`).MatchString(body) {
		t.Fatal("logo color not selected in the form")
	}
	c.post("/global", url.Values{"section": {"interface"}, "favicons": {"on"}, "help": {"on"}, "logo_color": {"x) red"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.LogoColor != "" {
		t.Fatalf("invalid logo color stored: %q", st.LogoColor)
	}

	// Options → Plugins: the Hosts tab lists enabled PerHost plugins for
	// apply-to-all, the manage tab activates and configures them.
	if body := c.get("/plugins", http.StatusMovedPermanently); !strings.Contains(body, `href="/options/plugins"`) {
		t.Fatalf("/plugins should redirect to /options/plugins: %s", body)
	}
	if body := c.get("/options/plugins", http.StatusOK); strings.Contains(body, `name="apply_all_crowdsec"`) || !strings.Contains(body, `action="/options/plugins/crowdsec"`) {
		t.Fatalf("hosts tab should not list disabled crowdsec, manage tab should: %s", body)
	}
	if body := c.get("/options/plugins?tab=manage&open=umami", http.StatusOK); !strings.Contains(body, `<textarea class="form-control font-monospace" id="umami-websites"`) {
		t.Fatalf("umami websites field should be a multiline box: %s", body)
	} else if !strings.Contains(body, `name="device_detection" checked`) || !strings.Contains(body, `id="umami-client_ip_header"`) {
		t.Fatalf("umami extra options missing: %s", body)
	}
	c.post("/options/plugins/umami", url.Values{
		"event_endpoint": {"https://umami.example.com"}, "website_uuid": {"default-id"},
		"websites": {"b.example.com b-id\nwww.example.org www-id"}, "client_ip_header": {"X-Real-IP"},
		"device_detection": {"on"},
	}, http.StatusSeeOther)
	if plugins, _ := store.ListPlugins(); plugins["umami"].Settings["websites"] != "b.example.com b-id; www.example.org www-id" {
		t.Fatalf("umami websites not stored as one line: %q", plugins["umami"].Settings["websites"])
	}
	if body := c.get("/options/plugins?tab=manage&open=umami", http.StatusOK); !strings.Contains(body, "b.example.com b-id\nwww.example.org www-id</textarea>") {
		t.Fatalf("umami websites should show one entry per line: %s", body)
	}
	c.post("/options/plugins/crowdsec", url.Values{"enabled": {"on"}, "api_key": {"secret"}}, http.StatusSeeOther)
	if body := c.get("/options/plugins?tab=manage&open=crowdsec", http.StatusOK); !strings.Contains(body, `name="apply_all_crowdsec"`) || !strings.Contains(body, `id="plugin-crowdsec" class="accordion-collapse collapse show"`) {
		t.Fatalf("hosts tab missing crowdsec or manage tab not expanded: %s", body)
	}
	// The Cloudflare token field writes the global setting, and an empty field keeps it.
	c.post("/options/plugins/cloudflare", url.Values{"api_token": {"cf-plugin"}}, http.StatusSeeOther)
	c.post("/options/plugins/cloudflare", url.Values{"api_token": {""}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.CloudflareAPIToken != "cf-plugin" {
		t.Fatalf("cloudflare token not saved as setting: %q", st.CloudflareAPIToken)
	}
	if ps, _ := store.ListPlugins(); ps["cloudflare"].Settings["api_token"] != "" {
		t.Fatalf("cloudflare token also stored in plugin settings: %+v", ps["cloudflare"].Settings)
	}
	c.post("/options/plugins", url.Values{"apply_all_crowdsec": {"on"}}, http.StatusSeeOther)
	c.post("/options/plugins/crowdsec", url.Values{"enabled": {"on"}}, http.StatusSeeOther)
	plugins, _ := store.ListPlugins()
	if !plugins["crowdsec"].Enabled || !plugins["crowdsec"].ApplyAll {
		t.Fatalf("apply_all not saved or lost when saving the plugin: %+v", plugins["crowdsec"])
	}
	if body := c.get("/hosts/proxy/new/form", http.StatusOK); !strings.Contains(body, `name="plugins_all" value="crowdsec"`) ||
		!regexp.MustCompile(`name="plugins" value="crowdsec"\s+checked`).MatchString(body) {
		t.Fatalf("host form should show ApplyAll plugin switched on and switchable: %s", body)
	}

	logStore.Add([]byte(`{"level":"warn","ts":1795562122.5,"logger":"tls","msg":"renewal failed"}`))
	if body := c.get("/logs/entries?source=system&level=WARN", http.StatusOK); !strings.Contains(body, "renewal failed") {
		t.Fatalf("log entry missing: %s", body)
	}
	if body := c.get("/logs/entries?source=system&level=ERROR", http.StatusOK); strings.Contains(body, "renewal failed") {
		t.Fatalf("level filter ignored: %s", body)
	}
	if body := c.get("/logs/download?source=system", http.StatusOK); !strings.Contains(body, "[tls] renewal failed") {
		t.Fatalf("download: %s", body)
	}
	c.get("/logs/entries?source=../secret", http.StatusBadRequest)

	// Validation error re-renders the modal fragment.
	resp := c.post("/hosts/redirect/new", url.Values{"domains": {"bad domain!"}, "status_code": {"301"}}, http.StatusUnprocessableEntity)
	_ = resp

	resp = c.post("/hosts/redirect/new", url.Values{
		"domains": {"old.example.com"}, "scheme": {"auto"}, "forward_scheme": {"https"}, "target": {"new.example.com"},
		"status_code": {"308"}, "preserve_path": {"on"}, "enabled": {"on"}, "header_sets": {"1"},
	}, http.StatusNoContent)
	if resp.Header.Get("X-Redirect") != "/hosts/redirect" {
		t.Fatalf("missing X-Redirect")
	}
	if !strings.Contains(fc.loaded, "redir https://new.example.com{uri} 308") || !strings.Contains(fc.loaded, "import sec_headers") {
		t.Fatalf("unexpected caddyfile:\n%s", fc.loaded)
	}

	list := c.get("/hosts/redirect", http.StatusOK)
	if !strings.Contains(list, "old.example.com") || !strings.Contains(list, "sec_headers") {
		t.Fatal("redirect not listed")
	}
	if !regexp.MustCompile(`data-tag="plugin" title="[^"]+">crowdsec<`).MatchString(list) {
		t.Fatal("always-active plugin not shown on the host row")
	}
	c.get("/hosts/redirect/1/form", http.StatusOK)
	c.get("/global/history/1", http.StatusOK)

	c.post("/hosts/redirect/1/toggle", url.Values{}, http.StatusSeeOther)
	if strings.Contains(fc.loaded, "new.example.com") || !strings.Contains(fc.loaded, "old.example.com {\n\timport cpm_disabled\n}") {
		t.Fatalf("disabled host not rendered as 503 page:\n%s", fc.loaded)
	}

	// File server hosts: the folder defaults to the first domain and is created
	// when the root is reachable from CPM.
	fileRoot := t.TempDir()
	store.SetSetting(models.KeyFileServerRoot, fileRoot)
	c.post("/hosts/file/new", url.Values{"domains": {"files.example.com"}, "folder": {"../etc"}}, http.StatusUnprocessableEntity)
	c.post("/hosts/file/new", url.Values{
		"domains": {"files.example.com"}, "scheme": {"auto"}, "browse": {"on"}, "enabled": {"on"},
	}, http.StatusNoContent)
	if want := "\tfile_server {\n\t\tbrowse " + filepath.ToSlash(fileRoot) + "/.cpm-assets/listing.html\n"; !strings.Contains(fc.loaded, "root * "+filepath.ToSlash(fileRoot)+"/files.example.com\n") || !strings.Contains(fc.loaded, want) {
		t.Fatalf("file server block missing %q:\n%s", want, fc.loaded)
	}
	if _, err := os.Stat(filepath.Join(fileRoot, ".cpm-assets", "listing.html")); err != nil {
		t.Fatalf("listing template not written: %v", err)
	}
	if info, err := os.Stat(filepath.Join(fileRoot, "files.example.com")); err != nil || !info.IsDir() {
		t.Fatalf("folder not created: %v", err)
	}
	if list := c.get("/hosts/file", http.StatusOK); !strings.Contains(list, "files.example.com") {
		t.Fatal("file host not listed")
	}
	c.get("/hosts/file/1/form", http.StatusOK)
	c.post("/hosts/file/1/delete", url.Values{}, http.StatusSeeOther)
	if strings.Contains(fc.loaded, "file_server") {
		t.Fatalf("deleted file host still rendered:\n%s", fc.loaded)
	}

	// Error pages: custom HTML is loaded, invalid HTML is rejected, reset restores the default.
	c.get("/error-pages", http.StatusOK)
	c.post("/error-pages", url.Values{"error_page_404": {caddy.DefaultErrorPage(404, "en")}, "error_page_503": {"<p>Onderhoud</p>"}, "error_page_lang": {"de"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.ErrorPage404 != "" || st.ErrorPage503 != "<p>Onderhoud</p>" || st.ErrorPageLang != "de" {
		t.Fatalf("error pages not saved: %+v", st)
	}
	if !strings.Contains(fc.loaded, "<p>Onderhoud</p>") || !strings.Contains(fc.loaded, "Seite nicht gefunden") {
		t.Fatalf("custom 503 or German 404 page not loaded:\n%s", fc.loaded)
	}
	if body := c.get("/error-pages/404", http.StatusOK); !strings.Contains(body, `<html lang="de">`) {
		t.Fatalf("404 preview not in German: %q", body)
	}
	if body := c.get("/error-pages/503", http.StatusOK); body != "<p>Onderhoud</p>" {
		t.Fatalf("preview: %q", body)
	}
	c.get("/error-pages/500", http.StatusNotFound)
	c.post("/error-pages", url.Values{"error_page_503": {"CPM_HTML"}}, http.StatusUnprocessableEntity)
	c.post("/error-pages", url.Values{"error_page_503": {"<p>x</p>"}, "error_page_503_reset": {"on"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.ErrorPage503 != "" {
		t.Fatalf("reset failed: %q", st.ErrorPage503)
	}
	c.post("/error-pages/default-site", url.Values{"mode": {"redirect"}, "redirect": {"geen-url"}}, http.StatusUnprocessableEntity)
	c.post("/error-pages/default-site", url.Values{"mode": {"redirect"}, "redirect": {"https://example.com/404"}, "https": {"on"}}, http.StatusUnprocessableEntity)
	c.post("/error-pages/default-site", url.Values{"mode": {"redirect"}, "redirect": {"https://example.com/404"}, "https": {"on"}, "domain": {"404.example.com:8443"}}, http.StatusUnprocessableEntity)
	c.post("/error-pages/default-site", url.Values{"mode": {"redirect"}, "redirect": {"https://example.com/404"}, "https": {"on"}, "domain": {"404.Example.com"}}, http.StatusSeeOther)
	if !strings.Contains(fc.loaded, "redir https://example.com/404 302") || !strings.Contains(fc.loaded, "https:// {") ||
		!strings.Contains(fc.loaded, "fallback_sni 404.example.com") {
		t.Fatalf("default site not loaded:\n%s", fc.loaded)
	}
	c.post("/error-pages/default-site", url.Values{"mode": {""}}, http.StatusSeeOther)
	if strings.Contains(fc.loaded, "cpm_default_site") {
		t.Fatalf("default site not removed:\n%s", fc.loaded)
	}
	c.post("/snippets/new", url.Values{"name": {"cpm_mine"}, "body": {"log"}}, http.StatusUnprocessableEntity)

	// Snippet badges: only listed colours are accepted, and the badge shows on
	// the source link of hosts that use the snippet only.
	badge := url.Values{"name": {"compression"}, "body": {"encode zstd gzip"}, "badge_text": {"SSO"}, "badge_dot_color": {"nope"}, "badge_style": {"inline"}}
	c.post("/snippets/1", badge, http.StatusUnprocessableEntity)
	badge.Set("badge_dot_color", "blue")
	c.post("/snippets/1", badge, http.StatusSeeOther)
	withBadge := models.ProxyHost{Domains: "sso.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	withBadge.SnippetIDs = []int64{1}
	plain := models.ProxyHost{Domains: "plain.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: true}
	for _, h := range []*models.ProxyHost{&withBadge, &plain} {
		if err := store.SaveProxyHost(h); err != nil {
			t.Fatal(err)
		}
	}
	body := c.get("/hosts/proxy", http.StatusOK)
	if n := strings.Count(body, `<span class="badge bg-blue text-blue-fg">SSO</span>`); n != 1 ||
		!strings.Contains(body, `<span class="source-text">sso.example.com</span>`) {
		t.Fatalf("badge shown %d times, want once on sso.example.com:\n%s", n, body)
	}
	if body := c.get("/snippets", http.StatusOK); !strings.Contains(body, `<span class="badge bg-blue text-blue-fg">SSO</span>`) {
		t.Fatalf("badge missing on snippets list")
	}
	badge.Set("badge_type", "dot")
	badge.Set("badge_dot_color", "magenta")
	c.post("/snippets/1", badge, http.StatusUnprocessableEntity)
	badge.Set("badge_dot_color", "red")
	badge.Set("badge_dot_animated", "on")
	c.post("/snippets/1", badge, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); strings.Count(body, `<span class="status-dot status-red status-dot-animated" title="SSO"></span>`) != 1 {
		t.Fatalf("dot badge not shown once:\n%s", body)
	}
	for _, h := range []models.ProxyHost{withBadge, plain} {
		if err := store.DeleteProxyHost(h.ID); err != nil {
			t.Fatal(err)
		}
	}

	// A full (name) { } definition pasted into the editor is unwrapped.
	c.post("/snippets/new", url.Values{"body": {"(logging) {\n\tlog\n}"}}, http.StatusSeeOther)
	sets, _ := store.ListSets(models.KindSnippets)
	if len(sets) != 2 || sets[1].Name != "logging" || sets[1].Body != "log" {
		t.Fatalf("snippet not normalized: %+v", sets)
	}

	// The # line above the wrapper becomes the description; snippets_list explains it.
	c.post("/snippets/new", url.Values{"body": {snippetKind.PasteExample}}, http.StatusSeeOther)
	sets, _ = store.ListSets(models.KindSnippets)
	var dsm models.Set
	for _, st := range sets {
		if st.Name == "dsm_force_desktop" {
			dsm = st
		}
	}
	if dsm.Description != "DSM Mobile" || !strings.HasPrefix(dsm.Body, "@dsm_mobile {") || !strings.Contains(fc.loaded, "rewrite @dsm_mobile ?{query}&forceDesktop=desktop") {
		t.Fatalf("pasted snippet not parsed: %+v\n%s", sets, fc.loaded)
	}
	c.post(fmt.Sprintf("/snippets/%d/delete", dsm.ID), url.Values{}, http.StatusSeeOther)
	for path, example := range map[string]string{"/snippets": "(dsm_force_desktop)", "/headers": "(sec_headers) {"} {
		if body := c.get(path+"/new", http.StatusOK); !strings.Contains(body, "set-paste-help") || !strings.Contains(body, example) {
			t.Fatalf("%s/new: paste help missing", path)
		}
		if body := c.get(path, http.StatusOK); strings.Contains(body, "set-paste-help") {
			t.Fatalf("%s: paste help still on list page", path)
		}
	}

	// Default templates: activating creates the set once, unknown names are 404.
	if body := c.get("/snippets", http.StatusOK); !strings.Contains(body, `action="/snippets/templates/block_ai_bots/activate"`) || strings.Contains(body, `action="/snippets/templates/compression/activate"`) {
		t.Fatalf("templates not listed correctly:\n%s", body)
	}
	c.post("/snippets/templates/block_ai_bots/activate", url.Values{}, http.StatusSeeOther)
	sets, _ = store.ListSets(models.KindSnippets)
	if len(sets) != 3 || sets[0].Name != "block_ai_bots" || sets[0].Description == "" || !strings.Contains(fc.loaded, "@ai_bots header_regexp User-Agent") {
		t.Fatalf("template not activated: %+v\n%s", sets, fc.loaded)
	}
	c.post("/snippets/templates/block_ai_bots/activate", url.Values{}, http.StatusSeeOther)
	if sets, _ = store.ListSets(models.KindSnippets); len(sets) != 3 {
		t.Fatalf("template activated twice: %+v", sets)
	}
	c.post("/headers/templates/sec_headers/activate", url.Values{}, http.StatusSeeOther)
	if headers, _ := store.ListSets(models.KindHeaderSets); len(headers) != 1 {
		t.Fatalf("existing sec_headers duplicated: %+v", headers)
	}
	c.post("/headers/templates/block_ai_bots/activate", url.Values{}, http.StatusNotFound)
	c.post("/snippets/templates/nope/activate", url.Values{}, http.StatusNotFound)

	// Extra global options have their own form; the main settings form leaves them alone.
	if body := c.get("/status", http.StatusOK); !strings.Contains(body, `"Reachable":true`) {
		t.Fatalf("status endpoint: %s", body)
	}
	c.post("/global/extra", url.Values{"global_extra": {"servers {\n\ttrusted_proxies static private_ranges\n}"}}, http.StatusSeeOther)
	c.post("/global/extra", url.Values{"global_extra": {"servers {"}}, http.StatusUnprocessableEntity)
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "favicons": {"on"}, "file_server_root": {"/file_server"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); !strings.Contains(st.GlobalExtra, "trusted_proxies") || st.FileServerRoot != "/file_server" {
		t.Fatalf("settings form changed the extra options or lost the root: extra %q, root %q", st.GlobalExtra, st.FileServerRoot)
	}
	if !strings.Contains(fc.loaded, "trusted_proxies static private_ranges") {
		t.Fatalf("extra options not loaded:\n%s", fc.loaded)
	}
	c.post("/global/extra", url.Values{"global_extra": {""}}, http.StatusSeeOther)

	// Caddyfile import: merge adds a proxy host without wiping redirects.
	c.get("/global/caddyfile", http.StatusOK)
	c.post("/global/import", url.Values{
		"mode": {"merge"},
		"caddyfile": {`merged.example.com {
	reverse_proxy 10.0.0.9:8080
}`},
	}, http.StatusSeeOther)
	proxies, _ := store.ListProxyHosts()
	foundMerged := false
	for _, h := range proxies {
		if h.Domains == "merged.example.com" && h.Destination == "10.0.0.9:8080" {
			foundMerged = true
		}
	}
	if !foundMerged {
		t.Fatalf("merge import missing host: %+v", proxies)
	}
	redirects, _ := store.ListRedirectHosts()
	if len(redirects) == 0 {
		t.Fatal("merge wiped redirects")
	}

	// Replace rebuilds from the pasted file only.
	c.post("/global/import", url.Values{
		"mode": {"replace"},
		"caddyfile": {`(only_headers) {
	header X-Only 1
}

only.example.com {
	import only_headers
	reverse_proxy 10.0.0.8:80
}`},
	}, http.StatusSeeOther)
	proxies, _ = store.ListProxyHosts()
	redirects, _ = store.ListRedirectHosts()
	headers, _ := store.ListSets(models.KindHeaderSets)
	snippets, _ := store.ListSets(models.KindSnippets)
	if len(proxies) != 1 || proxies[0].Domains != "only.example.com" {
		t.Fatalf("replace proxies: %+v", proxies)
	}
	if len(redirects) != 0 {
		t.Fatalf("replace should remove redirects: %+v", redirects)
	}
	if len(headers) != 1 || headers[0].Name != "only_headers" {
		t.Fatalf("replace headers: %+v", headers)
	}
	if len(snippets) != 0 {
		t.Fatalf("replace snippets: %+v", snippets)
	}
	if !strings.Contains(fc.loaded, "only.example.com") || !strings.Contains(fc.loaded, "import only_headers") {
		t.Fatalf("replace not loaded:\n%s", fc.loaded)
	}

	// Invalid import keeps previous DB state.
	c.post("/global/import", url.Values{
		"mode":      {"merge"},
		"caddyfile": {"bad.example.com {\n\tlog\n}"},
	}, http.StatusUnprocessableEntity)
	proxies, _ = store.ListProxyHosts()
	if len(proxies) != 1 || proxies[0].Domains != "only.example.com" {
		t.Fatalf("failed import mutated DB: %+v", proxies)
	}

	// Without a preference the browser language is used.
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `<html lang="en"`) || !strings.Contains(body, "Log out") {
		t.Fatal("default language is not English")
	}
	c.lang = "de-DE,de;q=0.9,en;q=0.5"
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `<html lang="de"`) || !strings.Contains(body, "Abmelden") {
		t.Fatal("Accept-Language de not rendered in German")
	}

	// A saved preference wins over the browser language.
	resp = c.post("/profile/language", url.Values{"language": {"nl"}, "back": {"/hosts/redirect"}}, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/hosts/redirect" {
		t.Fatalf("language change redirected to %q", loc)
	}
	if u, _ := store.GetUserByEmail("admin@example.com"); u.Language != "nl" {
		t.Fatalf("language not stored: %q", u.Language)
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `<html lang="nl"`) || !strings.Contains(body, "Uitloggen") {
		t.Fatal("preference nl not rendered in Dutch")
	}
	resp = c.post("/profile/language", url.Values{"language": {""}, "back": {"https://evil.example/"}}, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Fatalf("external back URL followed: %q", loc)
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `<html lang="de"`) {
		t.Fatal("clearing the preference does not fall back to the browser language")
	}
	c.lang = ""

	// Theme preference is stored and rendered as data-bs-theme.
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `prefers-color-scheme: dark`) {
		t.Fatal("empty theme should follow the system preference")
	}
	resp = c.post("/profile/theme", url.Values{"theme": {"dark"}, "back": {"/hosts/proxy"}}, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/hosts/proxy" {
		t.Fatalf("theme change redirected to %q", loc)
	}
	if u, _ := store.GetUserByEmail("admin@example.com"); u.Theme != "dark" {
		t.Fatalf("theme not stored: %q", u.Theme)
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `data-bs-theme="dark"`) {
		t.Fatal("dark theme not rendered")
	}
	c.post("/profile/theme", url.Values{"theme": {"light"}, "back": {"/hosts/proxy"}}, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `data-bs-theme="light"`) {
		t.Fatal("light theme not rendered")
	}
	c.post("/profile/theme", url.Values{"theme": {"nonsense"}, "back": {"/hosts/proxy"}}, http.StatusSeeOther)
	if u, _ := store.GetUserByEmail("admin@example.com"); u.Theme != "" {
		t.Fatalf("invalid theme stored: %q", u.Theme)
	}

	// After logout, fetch requests get a 401 with X-Redirect for app.js.
	c.post("/logout", url.Values{}, http.StatusSeeOther)
	c.get("/", http.StatusUnauthorized)
}
