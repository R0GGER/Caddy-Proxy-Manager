package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/export"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

// uploadBundle posts a bundle file to the import form.
func (c *client) uploadBundle(path, mode string, file []byte, csrf string) *http.Response {
	c.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("csrf_token", csrf)
	mw.WriteField("mode", mode)
	fw, _ := mw.CreateFormFile("bundle", "export.json")
	fw.Write(file)
	mw.Close()
	resp, err := c.http.Post(c.base+path, mw.FormDataContentType(), &body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp
}

func TestBackupExportImport(t *testing.T) {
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

	noFollow := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: noFollow}}
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)
	c.post("/hosts/proxy/new", url.Values{"domains": {"app.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.1:80"}, "enabled": {"on"}}, http.StatusNoContent)

	if body := c.get("/global", http.StatusOK); !strings.Contains(body, `href="/global/backup"`) {
		t.Fatal("Export / Import menu item missing for admin")
	}
	page := c.get("/global/backup", http.StatusOK)
	csrf := accessCSRFRe.FindStringSubmatch(page)
	if csrf == nil {
		t.Fatal("import form without CSRF token")
	}

	// Export.
	resp, err := c.http.Get(srv.URL + "/global/backup/export")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", resp.StatusCode, resp.Header)
	}
	var b export.Bundle
	if err := json.Unmarshal(raw, &b); err != nil || len(b.ProxyHosts) != 1 || !strings.Contains(b.Caddyfile, "app.example.com") {
		t.Fatalf("export bundle: %v\n%s", err, raw)
	}

	// Without the CSRF token the import is refused.
	if resp := c.uploadBundle("/global/backup/import", "replace", raw, "wrong"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("import without CSRF: %d", resp.StatusCode)
	}

	// Replace: a host added after the export disappears again.
	c.post("/hosts/proxy/new", url.Values{"domains": {"later.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.2:80"}, "enabled": {"on"}}, http.StatusNoContent)
	if resp := c.uploadBundle("/global/backup/import", "replace", raw, csrf[1]); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("import: %d", resp.StatusCode)
	}
	if hosts, _ := store.ListProxyHosts(); len(hosts) != 1 || hosts[0].Domains != "app.example.com" {
		t.Fatalf("after replace: %+v", hosts)
	}
	if strings.Contains(fc.loaded, "later.example.com") || !strings.Contains(fc.loaded, "app.example.com") {
		t.Fatalf("imported config not loaded:\n%s", fc.loaded)
	}

	// A broken file is reported on the page.
	if resp := c.uploadBundle("/global/backup/import", "merge", []byte(`{"version":99}`), csrf[1]); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("bad import: %d", resp.StatusCode)
	}

	// A user that is not an administrator has no access.
	hash, _ := auth.HashPassword("userpassword1")
	store.SaveUser(&models.User{Email: "user@example.com", PasswordHash: hash, CanLogin: true})
	userJar, _ := cookiejar.New(nil)
	uc := &client{t: t, base: srv.URL, http: &http.Client{Jar: userJar, CheckRedirect: noFollow}}
	uc.get("/login", http.StatusOK)
	uc.post("/login", url.Values{"email": {"user@example.com"}, "password": {"userpassword1"}}, http.StatusSeeOther)
	uc.get("/global", http.StatusSeeOther)
	if body := uc.get("/global/certificates", http.StatusOK); strings.Contains(body, `href="/global/backup"`) || strings.Contains(body, `href="/global/storage"`) {
		t.Fatal("administrator settings shown to non-admin")
	}

	// The Caddy connection, storage, login protection and raw config are for
	// administrators only; certificates and interface stay open to users.
	for _, p := range []string{"/global/storage", "/global/login", "/global/caddyfile"} {
		uc.get(p, http.StatusForbidden)
	}
	for _, section := range []string{"", "general", "storage", "login"} {
		uc.post("/global", url.Values{"section": {section}, "file_server_root": {"/"}, "login_exempt": {"0.0.0.0/0"}}, http.StatusForbidden)
	}
	uc.post("/global/extra", url.Values{"global_extra": {"admin 0.0.0.0:2019"}}, http.StatusForbidden)
	uc.post("/global/import", url.Values{"caddyfile": {"x.example.com {\n\troot * /data\n}"}}, http.StatusForbidden)
	uc.post("/global/storage/test", url.Values{}, http.StatusForbidden)
	uc.post("/global", url.Values{"section": {"interface"}, "favicons": {"on"}, "help": {"on"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.FileServerRoot == "/" || strings.Contains(st.LoginExempt, "0.0.0.0/0") {
		t.Fatalf("non-admin changed admin settings: %+v", st)
	}
	uc.get("/global/backup", http.StatusForbidden)
	uc.get("/global/backup/export", http.StatusForbidden)
	if resp := uc.uploadBundle("/global/backup/import", "merge", raw, uc.csrf); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin import: %d", resp.StatusCode)
	}

	// A new password ends the sessions issued before it.
	u, _ := store.GetUserByEmail("user@example.com")
	newHash, _ := auth.HashPassword("userpassword2")
	store.SetUserPassword(u.ID, newHash)
	uc.get("/hosts/proxy", http.StatusUnauthorized)
}
