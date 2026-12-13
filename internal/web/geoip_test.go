package web

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/geoip"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestGeoIPDownload(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	data := "mmdb-data"
	tw.WriteHeader(&tar.Header{Name: "GeoLite2-Country_20261211/GeoLite2-Country.mmdb", Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg})
	tw.Write([]byte(data))
	tw.Close()
	gz.Close()
	mm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "123" || p != "key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write(archive.Bytes())
	}))
	defer mm.Close()
	old := geoip.URL
	geoip.URL = mm.URL + "/%s"
	defer func() { geoip.URL = old }()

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
	applier := caddy.NewApplier(store)
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), applier, logStore, health.New(store), true)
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
	dbFile := filepath.Join(fileRoot, models.PluginAssetsDir, "geoip", "GeoLite2-Country.mmdb")

	form := url.Values{"enabled": {"on"}, "account_id": {"123"}, "license_key": {"wrong"}, "edition": {"GeoLite2-Country"},
		"db_path_source": {"folder"}, "allow_countries": {"NL"}, "geoip_download": {"on"}}
	c.post("/options/plugins/geoip", form, http.StatusSeeOther)
	if p, _ := store.ListPlugins(); p["geoip"].Enabled {
		t.Fatal("plugin enabled after a rejected download")
	} else if p["geoip"].Settings["account_id"] != "123" || p["geoip"].Settings["license_key"] != "wrong" {
		t.Fatalf("credentials not kept after a rejected download: %+v", p["geoip"].Settings)
	}

	form.Set("license_key", "key")
	c.post("/options/plugins/geoip", form, http.StatusSeeOther)
	if b, err := os.ReadFile(dbFile); err != nil || string(b) != data {
		t.Fatalf("database: %q %v", b, err)
	}
	p, _ := store.ListPlugins()
	g := p["geoip"]
	if !g.Enabled || g.Settings["db_path"] != "GeoLite2-Country.mmdb" || g.Settings["db_path_source"] != "folder" || g.Settings["license_key"] != "key" {
		t.Fatalf("geoip settings: %+v", g.Settings)
	}

	st, _ := store.GetSettings()
	now := time.Now()
	if geoIPDue(st, g, now) {
		t.Error("fresh database marked as due")
	}
	if !geoIPDue(st, g, now.Add(geoip.UpdateAfter)) {
		t.Error("week-old database not due")
	}
	picked := g
	picked.Settings = map[string]string{"account_id": "123", "license_key": "key", "db_path": "own.mmdb", "db_path_source": "folder"}
	if geoIPDue(st, picked, now.Add(geoip.UpdateAfter)) {
		t.Error("a file the user picked must not be replaced")
	}

	os.WriteFile(dbFile, []byte("stale"), 0o644)
	old7 := now.Add(-geoip.UpdateAfter)
	os.Chtimes(dbFile, old7, old7)
	if err := updateGeoIP(t.Context(), store, applier, now); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dbFile); string(b) != data {
		t.Fatalf("database not refreshed: %q", b)
	}
}
