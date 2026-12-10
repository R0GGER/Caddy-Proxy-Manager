package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestHostHealth(t *testing.T) {
	caddySrv := httptest.NewServer(&fakeCaddy{})
	defer caddySrv.Close()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer target.Close()
	addr := strings.TrimPrefix(target.URL, "http://")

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
	mon := health.New(store)
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, mon, false)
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

	c.post("/hosts/proxy/new", url.Values{"domains": {addr}, "scheme": {"http"}, "upstream_scheme": {"http"}, "destination": {addr}, "enabled": {"on"}}, http.StatusNoContent)
	st, _ := store.GetSettings()
	mon.Run(context.Background(), st)

	list := c.get("/hosts/proxy", http.StatusOK)
	if !strings.Contains(list, `class="health-bar health-up" data-health="proxy:1" data-health-side="both"`) || strings.Contains(list, "health-dot") {
		t.Error("proxy list does not show one bar by default")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/hosts/health/stream", nil)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	resp.Body.Close()
	if err != nil || !strings.Contains(line, `"type":"snapshot"`) || !strings.Contains(line, `"proxy:1":{"src":{"state":"up"`) {
		t.Fatalf("first event: %q %v", line, err)
	}

	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "health": {"on"}, "health_style": {"dots"}}, http.StatusSeeOther)
	list = c.get("/hosts/proxy", http.StatusOK)
	for _, want := range []string{`data-health="proxy:1" data-health-side="src"`, `data-health="proxy:1" data-health-side="dst"`, `health-dot health-up`} {
		if !strings.Contains(list, want) {
			t.Errorf("dots style misses %q", want)
		}
	}
	if strings.Contains(list, "health-bar") {
		t.Error("dots style still shows the bar")
	}
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "health": {"on"}, "health_style": {""}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.HealthStyle != models.HealthStyleBar {
		t.Fatalf("health style: %q", st.HealthStyle)
	}

	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "health": {"on"}, "health_interval": {"5"}}, http.StatusUnprocessableEntity)
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}, "health": {"on"}, "health_interval": {"120"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.HealthDisabled || st.HealthInterval != 120 {
		t.Fatalf("health settings: disabled %v, interval %d", st.HealthDisabled, st.HealthInterval)
	}
	// The interval field is not posted while it is disabled; the value is kept.
	c.post("/global", url.Values{"caddy_admin_url": {caddySrv.URL}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); !st.HealthDisabled || st.HealthInterval != 120 {
		t.Fatalf("health off: disabled %v, interval %d", st.HealthDisabled, st.HealthInterval)
	}

	list = c.get("/hosts/proxy", http.StatusOK)
	if strings.Contains(list, "data-health=") {
		t.Error("dots shown while checks are off")
	}
	if !strings.Contains(list, `action="/hosts/health/toggle"`) || strings.Contains(list, `data-submit-on-change checked`) {
		t.Error("filter bar misses the up/down toggle")
	}
	c.get("/hosts/health/stream", http.StatusNoContent)

	resp = c.post("/hosts/health/toggle", url.Values{"back": {"/hosts/redirect"}}, http.StatusSeeOther)
	if loc := resp.Header.Get("Location"); loc != "/hosts/redirect" {
		t.Errorf("toggle redirects to %q", loc)
	}
	if st, _ := store.GetSettings(); st.HealthDisabled || st.HealthInterval != 120 {
		t.Fatalf("toggle on: disabled %v, interval %d", st.HealthDisabled, st.HealthInterval)
	}
	if list := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(list, `data-submit-on-change checked`) || !strings.Contains(list, "data-health=") {
		t.Error("toggle did not switch the dots back on")
	}
	c.post("/hosts/redirect/new", url.Values{"domains": {"old.example.com"}, "scheme": {"auto"}, "forward_scheme": {"https"}, "target": {"new.example.com"}, "status_code": {"301"}, "enabled": {"on"}}, http.StatusNoContent)
	if list := c.get("/hosts/redirect", http.StatusOK); strings.Contains(list, "data-health=") || strings.Contains(list, "/hosts/health/toggle") {
		t.Error("redirect hosts show up/down")
	}
	mon.Run(context.Background(), models.Settings{})
	if _, ok := mon.Snapshot()["redirect:1"]; ok {
		t.Error("redirect hosts are checked")
	}
	c.post("/hosts/health/toggle", url.Values{"back": {"//evil.example"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); !st.HealthDisabled {
		t.Fatal("toggle off failed")
	}
}
