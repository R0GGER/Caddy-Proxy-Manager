package web

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

// bulkTestServer starts CPM against a fake Caddy and returns a client that
// is logged in as admin.
func bulkTestServer(t *testing.T, dataDir string) (*client, *models.Store, *fakeCaddy) {
	t.Helper()
	fc := &fakeCaddy{}
	caddySrv := httptest.NewServer(fc)
	t.Cleanup(caddySrv.Close)
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	store := models.NewStore(sqlDB)
	store.SetSetting(models.KeyCaddyAdminURL, caddySrv.URL)
	logStore, err := logs.Open(filepath.Join(t.TempDir(), "logs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logStore.Close() })
	applier := caddy.NewApplier(store)
	if dataDir != "" {
		applier.SetDataDir(dataDir)
	}
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), applier, logStore, health.New(store), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)
	return c, store, fc
}

func TestBulkHosts(t *testing.T) {
	c, store, _ := bulkTestServer(t, "")
	for i, d := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		c.post("/hosts/proxy/new", url.Values{"domains": {d}, "scheme": {"auto"}, "upstream_scheme": {"http"},
			"destination": {"10.0.0." + strconv.Itoa(i+1) + ":80"}, "enabled": {"on"}}, http.StatusNoContent)
	}
	if page := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(page, `action="/hosts/proxy/bulk"`) || !strings.Contains(page, `data-bulk-modal="/hosts/proxy/bulk/links"`) {
		t.Fatal("bulk bar missing on the proxy list")
	}

	// CSRF is enforced.
	if resp, _ := c.http.PostForm(c.base+"/hosts/proxy/bulk", url.Values{"action": {"disable"}, "ids": {"1"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected CSRF rejection, got %d", resp.StatusCode)
	}

	c.post("/hosts/proxy/bulk", url.Values{"action": {"disable"}, "ids": {"1", "2", "99"}}, http.StatusSeeOther)
	for id, want := range map[int64]bool{1: false, 2: false, 3: true} {
		if h, _ := store.GetProxyHost(id); h.Enabled != want {
			t.Fatalf("host %d enabled = %v, want %v", id, h.Enabled, want)
		}
	}
	hist, _ := store.ListHistoryPage(1, 0)
	if len(hist) != 1 || !strings.Contains(hist[0].Note, "a.example.com; b.example.com") {
		t.Fatalf("one history entry for the bulk change expected: %+v", hist)
	}
	c.post("/hosts/proxy/bulk", url.Values{"action": {"enable"}, "ids": {"1", "2"}}, http.StatusSeeOther)
	if h, _ := store.GetProxyHost(2); !h.Enabled {
		t.Fatal("host not enabled again")
	}
	c.post("/hosts/proxy/bulk", url.Values{"action": {"bogus"}, "ids": {"1"}}, http.StatusBadRequest)

	// Headers and snippets, including one that applies to all hosts.
	headers, _ := store.ListSets(models.KindHeaderSets)
	snippets, _ := store.ListSets(models.KindSnippets)
	all := snippets[0]
	all.ApplyAll = true
	if err := store.SaveSet(models.KindSnippets, &all); err != nil {
		t.Fatal(err)
	}
	hid, sid := strconv.FormatInt(headers[0].ID, 10), strconv.FormatInt(all.ID, 10)
	if form := c.get("/hosts/proxy/bulk/links?ids=1&ids=3", http.StatusOK); !strings.Contains(form, headers[0].Name) || !strings.Contains(form, `name="ids" value="3"`) ||
		!strings.Contains(form, `action="/hosts/proxy/bulk/links"`) || strings.Contains(form, `name="action"`) {
		t.Fatalf("bulk links form:\n%s", form)
	}
	c.post("/hosts/proxy/bulk/links", url.Values{"ids": {"1", "3"}, "mode": {"add"}}, http.StatusUnprocessableEntity)

	c.post("/hosts/proxy/bulk/links", url.Values{"ids": {"1", "3"}, "mode": {"add"}, "header_sets": {hid}}, http.StatusNoContent)
	c.post("/hosts/proxy/bulk/links", url.Values{"ids": {"1", "3"}, "mode": {"remove"}, "snippets": {sid}}, http.StatusNoContent)
	for _, id := range []int64{1, 3} {
		h, _ := store.GetProxyHost(id)
		if !h.HasHeaderSet(headers[0].ID) || h.UsesSnippet(all) || h.HasSnippet(all.ID) {
			t.Fatalf("host %d links: %+v", id, h.HostLinks)
		}
		if h.Destination == "" || !h.Enabled {
			t.Fatalf("host %d fields changed: %+v", id, h)
		}
	}
	if h, _ := store.GetProxyHost(2); h.HasHeaderSet(headers[0].ID) || !h.UsesSnippet(all) {
		t.Fatalf("unselected host changed: %+v", h.HostLinks)
	}
	c.post("/hosts/proxy/bulk/links", url.Values{"ids": {"1"}, "mode": {"add"}, "snippets": {sid}}, http.StatusNoContent)
	if h, _ := store.GetProxyHost(1); !h.UsesSnippet(all) || len(h.ExcludedSnippetIDs) != 0 {
		t.Fatalf("apply-all exclusion not dropped: %+v", h.HostLinks)
	}

	// The other host types use the same route.
	c.post("/hosts/redirect/new", url.Values{"domains": {"r.example.com"}, "scheme": {"auto"}, "forward_scheme": {"auto"}, "target": {"x.example.com"}, "status_code": {"301"}, "enabled": {"on"}}, http.StatusNoContent)
	c.post("/hosts/redirect/bulk", url.Values{"action": {"disable"}, "ids": {"1"}}, http.StatusSeeOther)
	if h, _ := store.GetRedirectHost(1); h.Enabled {
		t.Fatal("redirect host not disabled")
	}
	if h, _ := store.GetProxyHost(1); !h.Enabled {
		t.Fatal("bulk on redirect hosts changed a proxy host")
	}
	c.get("/hosts/file/bulk/links?ids=1", http.StatusOK)
}

func TestBulkCertificates(t *testing.T) {
	dataDir := t.TempDir()
	write := func(name string) string {
		dir := filepath.Join(dataDir, "certificates", "local", name)
		os.MkdirAll(dir, 0o755)
		pemData, _ := selfSigned(t, name)
		os.WriteFile(filepath.Join(dir, name+".crt"), []byte(pemData), 0o644)
		return dir
	}
	appDir, wikiDir, oldDir := write("app.example.com"), write("wiki.example.com"), write("old.example.com")

	c, store, fc := bulkTestServer(t, dataDir)
	confDir := t.TempDir()
	if err := store.SaveStorage(models.ConfigModeFile, confDir, ""); err != nil {
		t.Fatal(err)
	}
	for i, d := range []string{"app.example.com", "wiki.example.com"} {
		c.post("/hosts/proxy/new", url.Values{"domains": {d}, "scheme": {"auto"}, "upstream_scheme": {"http"},
			"destination": {"10.0.0." + strconv.Itoa(i+1) + ":80"}, "enabled": {"on"}}, http.StatusNoContent)
	}
	certPEM, keyPEM := selfSigned(t, "*.corp.lan")
	c.post("/certificates/new", url.Values{"name": {"corp"}, "cert_pem": {certPEM}, "key_pem": {keyPEM}}, http.StatusNoContent)
	if page := c.get("/certificates", http.StatusOK); !strings.Contains(page, `value="s:local|app.example.com"`) || !strings.Contains(page, `value="c:1"`) {
		t.Fatalf("certificate checkboxes missing:\n%s", page)
	}

	// Renew skips the custom and the unused certificate and reissues the rest at once.
	fc.loaded = ""
	c.post("/certificates/bulk", url.Values{"action": {"renew"}, "certs": {"s:local|app.example.com", "s:local|wiki.example.com", "s:local|old.example.com", "c:1"}}, http.StatusSeeOther)
	for _, dir := range []string{appDir, wikiDir} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s not removed on renew", dir)
		}
	}
	if _, err := os.Stat(oldDir); err != nil {
		t.Fatal("unused certificate removed on renew")
	}
	if !strings.Contains(fc.loaded, caddy.ManagedMarker) {
		t.Fatal("normal config not loaded after renew")
	}
	if certs, _ := store.ListCertificates(); len(certs) != 1 {
		t.Fatal("custom certificate touched by renew")
	}

	// Delete skips a custom certificate in use and removes the others.
	c.post("/hosts/proxy/new", url.Values{"domains": {"wiki.corp.lan"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.9:80"}, "enabled": {"on"}, "certificate_id": {"1"}}, http.StatusNoContent)
	c.post("/certificates/bulk", url.Values{"action": {"delete"}, "certs": {"c:1", "s:local|old.example.com"}}, http.StatusSeeOther)
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatal("unused stored certificate not deleted")
	}
	if certs, _ := store.ListCertificates(); len(certs) != 1 {
		t.Fatal("custom certificate in use was deleted")
	}
	c.post("/hosts/proxy/3", url.Values{"domains": {"wiki.corp.lan"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.9:80"}, "enabled": {"on"}, "certificate_id": {"0"}}, http.StatusNoContent)
	c.post("/certificates/bulk", url.Values{"action": {"delete"}, "certs": {"c:1"}, "back": {"//evil.example"}}, http.StatusSeeOther)
	if certs, _ := store.ListCertificates(); len(certs) != 0 {
		t.Fatal("unused custom certificate not deleted")
	}
	c.post("/certificates/bulk", url.Values{"action": {"bogus"}, "certs": {"c:1"}}, http.StatusBadRequest)
}

func TestParseCertSelection(t *testing.T) {
	sel := parseCertSelection([]string{"c:3", "c:3", "c:x", "s:acme-v02.api.letsencrypt.org-directory|a.example.com", "s:nopipe", "z:1"})
	if len(sel.CustomIDs) != 1 || sel.CustomIDs[0] != 3 {
		t.Fatalf("custom IDs: %v", sel.CustomIDs)
	}
	if len(sel.Stored) != 1 || sel.Stored[0] != [2]string{"acme-v02.api.letsencrypt.org-directory", "a.example.com"} {
		t.Fatalf("stored: %v", sel.Stored)
	}
}

func TestDNSPluginScope(t *testing.T) {
	c, store, fc := bulkTestServer(t, "")
	if body := c.get("/options/plugins?tab=manage", http.StatusOK); !strings.Contains(body, "name=\"apply_all\" checked") || strings.Contains(body, "name=\"apply_all\" disabled") {
		t.Fatal("a new DNS plugin should suggest all hosts")
	}
	c.post("/options/plugins/cloudflare", url.Values{"enabled": {"on"}, "apply_all": {"on"}, "api_token": {"cf"}}, http.StatusSeeOther)
	if body := c.get("/options/plugins?tab=manage", http.StatusOK); strings.Count(body, "name=\"apply_all\" checked") != 1 {
		t.Fatal("only Cloudflare should be on for all hosts")
	} else if strings.Count(body, "name=\"apply_all\" disabled") != len(caddy.DNSKeys())-1 ||
		!strings.Contains(body, "Cloudflare DNS already applies to all hosts, so TransIP DNS can only be used per host") ||
		!strings.Contains(body, "<b>On: default for all hosts.</b> Caddy requests all certificates through Cloudflare DNS") {
		t.Fatal("the other DNS plugins should be locked to per host, with an explanation")
	}
	// A second plugin for all hosts is refused, per host it is accepted.
	c.post("/options/plugins/hetzner", url.Values{"enabled": {"on"}, "apply_all": {"on"}, "api_token": {"h"}}, http.StatusSeeOther)
	if ps, _ := store.ListPlugins(); ps["hetzner"].Enabled {
		t.Fatal("two DNS plugins for all hosts accepted")
	}
	c.post("/options/plugins/hetzner", url.Values{"enabled": {"on"}, "api_token": {"h"}}, http.StatusSeeOther)
	c.post("/options/plugins/duckdns", url.Values{"enabled": {"on"}, "api_token": {"d"}}, http.StatusSeeOther)

	form := url.Values{"domains": {"a.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"},
		"destination": {"10.0.0.1:80"}, "enabled": {"on"}, "plugins": {"hetzner"}}
	c.post("/hosts/proxy/new", form, http.StatusNoContent)
	if !strings.Contains(fc.loaded, "acme_dns cloudflare cf") || !strings.Contains(fc.loaded, "dns hetzner h") {
		t.Fatalf("loaded config:\n%s", fc.loaded)
	}
	if body := c.get("/hosts/proxy/1/form", http.StatusOK); !strings.Contains(body, "Default: Cloudflare DNS") ||
		!strings.Contains(body, "<option value=\"hetzner\" selected>") || strings.Contains(body, "<option value=\"cloudflare\"") {
		t.Fatalf("DNS provider field:\n%s", body)
	}

	// Bulk: adding a provider replaces the current one.
	c.post("/hosts/proxy/bulk/links", url.Values{"ids": {"1"}, "mode": {"add"}, "plugins": {"duckdns"}}, http.StatusNoContent)
	if h, _ := store.GetProxyHost(1); len(h.Plugins) != 1 || h.Plugins[0] != "duckdns" {
		t.Fatalf("plugins after bulk change: %v", h.Plugins)
	}
	form.Set("plugins", "")
	c.post("/hosts/proxy/1", form, http.StatusNoContent)
	if h, _ := store.GetProxyHost(1); len(h.Plugins) != 0 {
		t.Fatalf("default not restored: %v", h.Plugins)
	}
}
