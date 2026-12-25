package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestPluginFiles(t *testing.T) {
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
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, health.New(store), true)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)

	fileRoot := filepath.Join(t.TempDir(), "file_server")
	os.MkdirAll(fileRoot, 0o755)
	store.SetSetting(models.KeyFileServerRoot, fileRoot)
	geoDir := filepath.Join(fileRoot, models.PluginAssetsDir, "geoip")

	// The bundled image hides the build commands; disabled plugins get no upload card.
	page := c.get("/options/plugins?tab=upload", http.StatusOK)
	if strings.Contains(page, `id="cmd-geoip"`) || strings.Contains(page, `id="plugin-files-geoip"`) {
		t.Fatal("hidden build commands or upload card of a disabled plugin shown")
	}

	// Folder mode without a file is refused.
	form := url.Values{"enabled": {"on"}, "db_path_source": {"folder"}, "allow_countries": {"NL"}}
	c.post("/options/plugins/geoip", form, http.StatusSeeOther)
	if p, _ := store.ListPlugins(); p["geoip"].Enabled {
		t.Fatal("GeoIP enabled without a database file")
	}

	// The plugin form uploads the file and enables the plugin in one save.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range form {
		mw.WriteField(k, v[0])
	}
	fw, _ := mw.CreateFormFile("db_path_upload", `..\GeoLite2-Country.mmdb`)
	fw.Write([]byte("mmdb"))
	mw.Close()
	req, _ := http.NewRequest(http.MethodPost, c.base+"/options/plugins/geoip", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "fetch")
	req.Header.Set("X-CSRF-Token", c.csrf)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("plugin form upload: %d", resp.StatusCode)
	}
	if b, err := os.ReadFile(filepath.Join(geoDir, "GeoLite2-Country.mmdb")); err != nil || string(b) != "mmdb" {
		t.Fatalf("uploaded file: %q %v", b, err)
	}
	p, _ := store.ListPlugins()
	if !p["geoip"].Enabled || p["geoip"].Settings["db_path"] != "GeoLite2-Country.mmdb" || p["geoip"].Settings["db_path_source"] != "folder" {
		t.Fatalf("geoip settings: %+v", p["geoip"])
	}

	// Enabled, the plugin has an upload card.
	if !strings.Contains(c.get("/options/plugins?tab=upload", http.StatusOK), `id="plugin-files-geoip"`) {
		t.Fatal("no upload card for an enabled plugin")
	}
	if resp := c.upload("/options/plugins/files/geoip/upload", "", false, map[string][]byte{"GeoLite2-City.mmdb": []byte("city")}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
	// A disabled plugin is listed once it has files.
	if resp := c.upload("/options/plugins/files/transip/upload", "", false, map[string][]byte{"transip.key": []byte("key")}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload for a disabled plugin: %d", resp.StatusCode)
	}
	if page := c.get("/options/plugins?tab=upload", http.StatusOK); !strings.Contains(page, `id="plugin-files-transip"`) || !strings.Contains(page, "/options/plugins/files/transip/download?name=transip.key") {
		t.Fatal("files of a disabled plugin not listed")
	}
	if resp := c.upload("/options/plugins/files/rate_limit/upload", "", false, map[string][]byte{"x": []byte("x")}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("plugin without files accepted an upload: %d", resp.StatusCode)
	}
	if body := c.get("/options/plugins/files/geoip/download?name=GeoLite2-City.mmdb", http.StatusOK); body != "city" {
		t.Fatalf("download: %q", body)
	}
	c.get("/options/plugins/files/geoip/download?name=../../cpm.db", http.StatusNotFound)
	if !strings.Contains(c.get("/options/plugins?tab=manage", http.StatusOK), `<option value="GeoLite2-Country.mmdb" selected>`) {
		t.Fatal("uploaded file not offered in the manage tab")
	}

	// Custom mode keeps the typed path.
	form.Set("db_path_source", "custom")
	form.Set("db_path", "/usr/share/GeoIP/country.mmdb")
	c.post("/options/plugins/geoip", form, http.StatusSeeOther)
	if p, _ := store.ListPlugins(); p["geoip"].Settings["db_path"] != "/usr/share/GeoIP/country.mmdb" {
		t.Fatalf("custom path: %+v", p["geoip"].Settings)
	}

	c.post("/options/plugins/files/geoip/delete", url.Values{"name": {"../cpm.db"}}, http.StatusSeeOther)
	c.post("/options/plugins/files/geoip/delete", url.Values{"name": {"GeoLite2-Country.mmdb"}}, http.StatusSeeOther)
	if _, err := os.Stat(filepath.Join(geoDir, "GeoLite2-Country.mmdb")); err == nil {
		t.Fatal("file not deleted")
	}
}

// Switching on, uploading the key and saving is one step; when enabling fails
// the settings and the file are kept.
func TestPluginEnableWithUpload(t *testing.T) {
	c, store, _ := bulkTestServer(t, "")
	fileRoot := t.TempDir()
	store.SetSetting(models.KeyFileServerRoot, fileRoot)
	save := func(fields map[string]string, file string) models.Plugin {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		for k, v := range fields {
			mw.WriteField(k, v)
		}
		if file != "" {
			fw, _ := mw.CreateFormFile("private_key_upload", file)
			fw.Write([]byte("key"))
		}
		mw.Close()
		req, _ := http.NewRequest(http.MethodPost, c.base+"/options/plugins/transip", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-Requested-With", "fetch")
		req.Header.Set("X-CSRF-Token", c.csrf)
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("save: %d", resp.StatusCode)
		}
		ps, _ := store.ListPlugins()
		return ps["transip"]
	}

	// Without a login name TransIP cannot be enabled.
	p := save(map[string]string{"enabled": "on", "private_key_source": "folder"}, "private-key.txt")
	if p.Enabled || p.Settings["private_key"] != "private-key.txt" {
		t.Fatalf("after a failed activation: %+v", p)
	}
	if page := c.get("/options/plugins?tab=manage&open=transip", http.StatusOK); !strings.Contains(page, "not enabled") ||
		!strings.Contains(page, `<option value="private-key.txt" selected>`) {
		t.Fatal("message or selected file missing after a failed activation")
	} else if _, form, _ := strings.Cut(page, `id="plugin-transip"`); strings.Count(page, "not enabled") != 1 ||
		!strings.Contains(form, "not enabled") || strings.Count(page, `name="enabled" checked`) != 1 {
		t.Fatal("the message should be in the plugin form, with the switch still on")
	}
	if page := c.get("/options/plugins?tab=manage&open=transip", http.StatusOK); strings.Contains(page, `name="enabled" checked`) {
		t.Fatal("the switch should show the saved state again after a refresh")
	}

	p = save(map[string]string{"enabled": "on", "login": "me", "private_key_source": "folder"}, "new-key.txt")
	if !p.Enabled || p.Settings["login"] != "me" || p.Settings["private_key"] != "new-key.txt" {
		t.Fatalf("not enabled in one save: %+v", p)
	}

	// A deleted file is no longer offered; an enabled plugin that uses it warns.
	manage := func() string { return c.get("/options/plugins?tab=manage&open=transip", http.StatusOK) }
	const option, warning = `<option value="new-key.txt"`, `new-key.txt no longer exists`
	if page := manage(); !strings.Contains(page, option) || strings.Contains(page, warning) {
		t.Fatal("existing file not offered or reported as missing")
	}
	c.post("/options/plugins/files/transip/delete", url.Values{"name": {"new-key.txt"}}, http.StatusSeeOther)
	if page := manage(); strings.Contains(page, option) || !strings.Contains(page, warning) {
		t.Fatal("deleted file still offered, or no warning for an enabled plugin")
	}
	p.Enabled = false
	if err := store.SavePlugin(p); err != nil {
		t.Fatal(err)
	}
	if page := manage(); strings.Contains(page, option) || strings.Contains(page, warning) {
		t.Fatal("deleted file still shown for a disabled plugin")
	}
	// An unreachable folder says nothing about the file, so the choice is kept.
	store.SetSetting(models.KeyFileServerRoot, filepath.Join(fileRoot, "gone"))
	if page := manage(); !strings.Contains(page, option) {
		t.Fatal("choice lost while the folder is unreachable")
	}
}
