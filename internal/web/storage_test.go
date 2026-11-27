package web

import (
	"encoding/json"
	"io"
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
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestStorageFileMode(t *testing.T) {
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
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, false)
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
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme123"}, "password_confirm": {"changeme123"}}, http.StatusSeeOther)
	c.get("/global", http.StatusOK)

	dir := t.TempDir()
	mode := func() string { st, _ := store.GetSettings(); return st.ConfigMode }

	// Validation and a failing probe keep the current mode.
	c.post("/global/storage", url.Values{"config_mode": {"file"}, "config_dir": {"relatief/pad"}}, http.StatusUnprocessableEntity)
	fc.reject = ".probe.caddy"
	c.post("/global/storage", url.Values{"config_mode": {"file"}, "config_dir": {dir}, "caddy_config_dir": {"/etc/caddy"}}, http.StatusUnprocessableEntity)
	if mode() == models.ConfigModeFile {
		t.Fatal("file mode saved despite failing probe")
	}

	form := url.Values{"config_mode": {"file"}, "config_dir": {dir}, "csrf_token": {c.csrf}}
	resp, err := c.http.PostForm(srv.URL+"/global/storage/test", form)
	if err != nil {
		t.Fatal(err)
	}
	var res storageTestResult
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if json.Unmarshal(b, &res) != nil || res.OK || !strings.Contains(res.Message, "cannot read") {
		t.Fatalf("test endpoint: %s", b)
	}

	// Probe succeeds: files are written and the main Caddyfile is loaded.
	fc.reject = ""
	c.post("/global/storage", url.Values{"config_mode": {"file"}, "config_dir": {dir}}, http.StatusSeeOther)
	if mode() != models.ConfigModeFile {
		t.Fatal("file mode not saved")
	}
	if _, err := os.Stat(filepath.Join(dir, "cpm", "cpm.caddy")); err != nil {
		t.Fatalf("files not written: %v", err)
	}
	if !strings.HasPrefix(fc.loaded, caddy.ManagedMarker) {
		t.Fatalf("main file not loaded:\n%s", fc.loaded)
	}
	if body := c.get("/global", http.StatusOK); !strings.Contains(body, "cpm/cpm.caddy") {
		t.Fatal("file list missing on the Global page")
	}
	c.get("/global/history/1", http.StatusOK)

	// Back to memory: the flat Caddyfile is loaded again.
	c.post("/global/storage", url.Values{"config_mode": {"memory"}}, http.StatusSeeOther)
	if mode() != models.ConfigModeMemory || strings.HasPrefix(fc.loaded, caddy.ManagedMarker) {
		t.Fatalf("memory mode not applied: %q\n%s", mode(), fc.loaded)
	}
}
