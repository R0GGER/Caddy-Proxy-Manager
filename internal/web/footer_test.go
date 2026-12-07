package web

import (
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
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestFooterCaddyVersion(t *testing.T) {
	loginFailDelay = 0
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
	applier.SetVersion("v2.11.9")
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), applier, logStore, health.New(store), true)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	noFollow := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	newClient := func() *client {
		jar, _ := cookiejar.New(nil)
		return &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: noFollow}}
	}
	const footer = "Caddy v2.11.9"

	c := newClient()
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme123"}, "password_confirm": {"changeme123"}}, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, footer) {
		t.Fatal("Caddy version missing in the footer for an admin")
	}

	c.post("/users/new", url.Values{"name": {"Bob"}, "email": {"bob@example.com"}, "password": {"bobpassword1"}, "password_confirm": {"bobpassword1"}, "can_login": {"on"}}, http.StatusNoContent)
	bc := newClient()
	if body := bc.get("/login", http.StatusOK); strings.Contains(body, footer) {
		t.Fatal("Caddy version shown on the login page")
	}
	bc.post("/login", url.Values{"email": {"bob@example.com"}, "password": {"bobpassword1"}}, http.StatusSeeOther)
	if body := bc.get("/hosts/proxy", http.StatusOK); strings.Contains(body, footer) {
		t.Fatal("Caddy version shown to a non-admin")
	}
}
