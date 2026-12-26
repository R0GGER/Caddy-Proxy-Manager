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
	"regexp"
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

// uploadBundle posts a bundle file to the import form; extra holds the names
// and values of more fields.
func (c *client) uploadBundle(path, mode string, file []byte, csrf string, extra ...string) *http.Response {
	c.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("csrf_token", csrf)
	mw.WriteField("mode", mode)
	for i := 0; i+1 < len(extra); i += 2 {
		mw.WriteField(extra[i], extra[i+1])
	}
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

	// Export. Only a form with the CSRF token starts one.
	c.get("/global/backup/export", http.StatusMethodNotAllowed)
	download := func(form url.Values) ([]byte, string) {
		t.Helper()
		form.Set("csrf_token", csrf[1])
		resp, err := c.http.PostForm(srv.URL+"/global/backup/export", form)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		disposition := resp.Header.Get("Content-Disposition")
		if resp.StatusCode != http.StatusOK || !strings.Contains(disposition, "attachment") {
			t.Fatalf("export: %d %v", resp.StatusCode, resp.Header)
		}
		return raw, disposition
	}
	resp, err := c.http.PostForm(srv.URL+"/global/backup/export", url.Values{"include_secrets": {"on"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("export without CSRF: %d", resp.StatusCode)
	}
	admin, _ := store.GetUserByEmail("admin@example.com")
	public, name := download(url.Values{})
	if strings.Contains(string(public), admin.PasswordHash) || !strings.Contains(string(public), `"secrets_omitted": true`) || strings.Contains(name, "secrets") {
		t.Fatalf("default export: %s\n%s", name, public)
	}
	raw, name := download(url.Values{"include_secrets": {"on"}})
	if !strings.Contains(string(raw), admin.PasswordHash) || !strings.Contains(name, "cpm-export-secrets-") {
		t.Fatalf("export with secrets: %s\n%s", name, raw)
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

	// A bundle without secrets reports what is left to fill in.
	noKey := []byte(`{"version":3,"secrets_omitted":true,"plugins":[{"key":"crowdsec","enabled":true}],"users":[{"email":"new@example.com"}]}`)
	if resp := c.uploadBundle("/global/backup/import", "merge", noKey, csrf[1]); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("import without secrets: %d", resp.StatusCode)
	}
	if body := c.get("/global/backup", http.StatusOK); !strings.Contains(body, "Still to fill in: plugin CrowdSec bouncer is switched off") ||
		!strings.Contains(body, "new users without a password: 1") {
		t.Fatalf("missing secrets not reported:\n%s", body)
	}

	// A bundle that gives someone access to CPM waits for a confirmation of
	// exactly the accounts that were shown.
	upload := func(file, confirm string, status int) string {
		t.Helper()
		resp := c.uploadBundle("/global/backup/import", "merge", []byte(file), csrf[1], "confirm_admins", confirm)
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status {
			t.Fatalf("import with administrators: %d, want %d\n%s", resp.StatusCode, status, raw)
		}
		return string(raw)
	}
	confirmRe := regexp.MustCompile(`name="confirm_admins" value="([0-9a-f]{64})"`)
	one := `{"version":3,"users":[{"email":"eve@example.com","password_hash":"x","is_admin":true},{"email":"new@example.com","is_admin":true}]}`
	two := `{"version":3,"users":[{"email":"mallory@example.com","password_hash":"x","is_admin":true}]}`
	body := upload(one, "", http.StatusUnprocessableEntity)
	confirm := confirmRe.FindStringSubmatch(body)
	if confirm == nil || !strings.Contains(body, "eve@example.com</strong>: new administrator") ||
		!strings.Contains(body, "new@example.com</strong>: existing user becomes administrator") {
		t.Fatalf("administrators not shown:\n%s", body)
	}
	if body := upload(two, confirm[1], http.StatusUnprocessableEntity); !strings.Contains(body, "mallory@example.com") {
		t.Fatalf("other administrators not shown:\n%s", body)
	}
	if n, _ := store.CountAdmins(); n != 1 {
		t.Fatalf("administrators without confirmation: %d", n)
	}
	upload(one, confirm[1], http.StatusSeeOther)
	if n, _ := store.CountAdmins(); n != 3 {
		t.Fatalf("administrators after confirmation: %d", n)
	}
	if _, err := store.GetUserByEmail("mallory@example.com"); err == nil {
		t.Fatal("unconfirmed administrator imported")
	}

	// A broken file is reported on the page.
	if resp := c.uploadBundle("/global/backup/import", "merge", []byte(`{"version":99}`), csrf[1]); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("bad import: %d", resp.StatusCode)
	}

	// Changing an administrator into a user ends the running session: the
	// same cookie no longer opens or changes anything in CPM.
	hash, _ := auth.HashPassword("userpassword1")
	u := models.User{Email: "user@example.com", PasswordHash: hash, IsAdmin: true}
	if err := store.SaveUser(&u); err != nil {
		t.Fatal(err)
	}
	userJar, _ := cookiejar.New(nil)
	uc := &client{t: t, base: srv.URL, http: &http.Client{Jar: userJar, CheckRedirect: noFollow}}
	login := func(status int) {
		t.Helper()
		uc.get("/login", http.StatusOK)
		uc.post("/login", url.Values{"email": {"user@example.com"}, "password": {"userpassword1"}}, status)
	}
	setAdmin := func(admin bool) {
		t.Helper()
		u.IsAdmin = admin
		if err := store.SaveUser(&u); err != nil {
			t.Fatal(err)
		}
	}
	login(http.StatusSeeOther)
	uc.get("/hosts/proxy", http.StatusOK)
	base, _ := url.Parse(srv.URL)
	session := userJar.Cookies(base)
	setAdmin(false)
	for _, p := range []string{"/", "/hosts/proxy", "/hosts/redirect", "/hosts/file", "/users", "/global", "/global/certificates", "/global/interface",
		"/global/storage", "/global/login", "/global/caddyfile", "/global/backup"} {
		// A refused request clears the cookie, so send the old one again.
		userJar.SetCookies(base, session)
		uc.get(p, http.StatusUnauthorized)
	}
	for p, form := range map[string]url.Values{
		"/global":               {"section": {"storage"}, "file_server_root": {"/"}},
		"/global/extra":         {"global_extra": {"admin 0.0.0.0:2019"}},
		"/global/import":        {"caddyfile": {"x.example.com {\n\troot * /data\n}"}},
		"/global/storage/test":  {},
		"/global/backup/export": {"include_secrets": {"on"}},
		"/hosts/proxy/new":      {"domains": {"x.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.9:80"}},
	} {
		userJar.SetCookies(base, session)
		if resp := uc.post(p, form, http.StatusSeeOther); resp.Header.Get("Location") != "/login" {
			t.Fatalf("POST %s: redirect to %q", p, resp.Header.Get("Location"))
		}
	}
	userJar.SetCookies(base, session)
	if resp := uc.uploadBundle("/global/backup/import", "merge", raw, uc.csrf); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("non-admin import: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if st, _ := store.GetSettings(); st.FileServerRoot == "/" {
		t.Fatal("non-admin changed the settings")
	}
	if hosts, _ := store.ListProxyHosts(); len(hosts) != 1 {
		t.Fatalf("non-admin changed the hosts: %+v", hosts)
	}
	login(http.StatusForbidden)

	// A new password ends the sessions issued before it.
	setAdmin(true)
	login(http.StatusSeeOther)
	uc.get("/hosts/proxy", http.StatusOK)
	newHash, _ := auth.HashPassword("userpassword2")
	store.SetUserPassword(u.ID, newHash)
	uc.get("/hosts/proxy", http.StatusUnauthorized)
}
