package caddy

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cpm/internal/db"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// fakeCaddy mimics the parts of the Caddy Admin API that CPM uses.
type fakeCaddy struct {
	mu     sync.Mutex
	loaded string
	reject string
	// rejectLoad is only refused by /load, like an error while Caddy starts
	// the config.
	rejectLoad string
	// When localDir is set, imports of files below caddyDir must exist in
	// localDir, like a Caddy that shares a directory with CPM.
	caddyDir, localDir string
}

func (f *fakeCaddy) missingImport(body string) string {
	if f.localDir == "" {
		return ""
	}
	for _, line := range strings.Split(body, "\n") {
		arg, ok := strings.CutPrefix(strings.TrimSpace(line), "import ")
		if !ok || !strings.Contains(arg, "/") || strings.Contains(arg, "*") {
			continue
		}
		rel, ok := strings.CutPrefix(arg, f.caddyDir+"/")
		if !ok {
			return arg
		}
		if _, err := os.Stat(filepath.Join(f.localDir, filepath.FromSlash(rel))); err != nil {
			return arg
		}
	}
	return ""
}

func (f *fakeCaddy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/config/":
		w.Write([]byte(`{"apps":{}}`))
	case r.Method == http.MethodPost && (r.URL.Path == "/adapt" || r.URL.Path == "/load"):
		if r.Header.Get("Content-Type") != "text/caddyfile" {
			http.Error(w, `{"error":"wrong content type"}`, http.StatusBadRequest)
			return
		}
		if missing := f.missingImport(string(body)); missing != "" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"File to import not found: ` + missing + `"}`))
			return
		}
		if f.reject != "" && strings.Contains(string(body), f.reject) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"adapting config using caddyfile adapter: parsing caddyfile tokens for 'order': ` + f.reject + ` is not a registered directive, at Caddyfile:3"}`))
			return
		}
		if r.URL.Path == "/load" {
			if f.rejectLoad != "" {
				http.Error(w, `{"error":"loading new config: `+f.rejectLoad+`"}`, http.StatusBadRequest)
				return
			}
			f.loaded = string(body)
			return
		}
		w.Write([]byte(`{"result":{},"warnings":[{"file":"Caddyfile","line":2,"message":"input is not formatted"}]}`))
	default:
		http.NotFound(w, r)
	}
}

func newTestStore(t *testing.T) *models.Store {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	return models.NewStore(sqlDB)
}

func TestClient(t *testing.T) {
	fc := &fakeCaddy{reject: "bogus"}
	srv := httptest.NewServer(fc)
	defer srv.Close()

	c := NewClient(srv.URL + "/")
	warnings, err := c.Adapt("example.com {\n}\n")
	if err != nil || len(warnings) != 1 {
		t.Fatalf("adapt: %v %v", warnings, err)
	}
	if err := c.Load("example.com {\n}\n"); err != nil || fc.loaded == "" {
		t.Fatalf("load: %v", err)
	}
	_, err = c.Adapt("example.com {\n\tbogus\n}\n")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !strings.Contains(apiErr.Message, "not a registered directive") {
		t.Fatalf("expected api error, got %v", err)
	}
	if !Test(srv.URL).Reachable {
		t.Fatal("expected reachable")
	}
	if Test("http://127.0.0.1:1").Reachable {
		t.Fatal("expected unreachable")
	}
	if _, err := NewClient("").Config(); !errors.Is(err, ErrNoAdminURL) {
		t.Fatalf("expected ErrNoAdminURL, got %v", err)
	}
}

func TestMutateCommitsAndRollsBack(t *testing.T) {
	fc := &fakeCaddy{reject: "crowdsec"}
	srv := httptest.NewServer(fc)
	defer srv.Close()

	store := newTestStore(t)
	if err := store.SetSetting(models.KeyCaddyAdminURL, srv.URL); err != nil {
		t.Fatal(err)
	}
	a := NewApplier(store)

	host := models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	warn, err := a.Mutate(1, "add", func(tx *models.Store) error { return tx.SaveProxyHost(&host) })
	if err != nil || warn != nil {
		t.Fatalf("mutate: %v %v", warn, err)
	}
	if !strings.Contains(fc.loaded, "reverse_proxy 10.0.0.1:80") {
		t.Fatalf("not loaded: %s", fc.loaded)
	}
	if n, _ := store.CountHistory(); n != 1 {
		t.Fatalf("history = %d", n)
	}

	// Caddy rejects: the transaction must be rolled back.
	_, err = a.Mutate(1, "bad", func(tx *models.Store) error {
		if err := tx.SavePlugin(models.Plugin{Key: "crowdsec", Enabled: true, Settings: map[string]string{"api_key": "k"}}); err != nil {
			return err
		}
		h, _ := tx.GetProxyHost(host.ID)
		h.Plugins = []string{"crowdsec"}
		return tx.SaveProxyHost(&h)
	})
	var rejected *RejectedError
	if !errors.As(err, &rejected) || !strings.Contains(rejected.Error(), "xcaddy build --with github.com/hslatman/caddy-crowdsec-bouncer/http") {
		t.Fatalf("expected rejection with hint, got %v", err)
	}
	plugins, _ := store.ListPlugins()
	if plugins["crowdsec"].Enabled {
		t.Fatal("rejected change was committed")
	}

	// Rollback reloads an older version.
	hist, _ := store.ListHistoryPage(10, 0)
	fc.loaded = ""
	if err := a.Rollback(1, hist[0].ID); err != nil || fc.loaded == "" {
		t.Fatalf("rollback: %v", err)
	}

	// Unreachable Caddy: change is saved with a warning.
	srv.Close()
	host2 := models.ProxyHost{Domains: "b.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: true}
	warn, err = a.Mutate(1, "offline", func(tx *models.Store) error { return tx.SaveProxyHost(&host2) })
	var warnErr *i18n.Error
	if err != nil || !errors.As(warn, &warnErr) || warnErr.Key != "caddy.saved_not_applied" {
		t.Fatalf("expected warning, got %v %v", warn, err)
	}
	if _, err := store.GetProxyHost(host2.ID); err != nil {
		t.Fatalf("offline change not saved: %v", err)
	}
	st, _ := store.GetSettings()
	if st.LastApplyError == "" {
		t.Fatal("expected last apply error")
	}
}

func TestSetChecks(t *testing.T) {
	cfg := "(cf) {\n\theader_up X-Real-IP {remote_host}\n}\n\n"
	text := withSetChecks(cfg, []string{"cf", "other"})
	if !strings.Contains(text, "http://cpm-check-0.invalid {\n\timport cf\n}") || !strings.Contains(text, "http://cpm-check-1.invalid {\n\timport other\n}") {
		t.Fatalf("missing check sites:\n%s", text)
	}

	hints := func(e *RejectedError) string {
		var out []string
		for _, h := range e.Hints {
			out = append(out, h.Error())
		}
		return strings.Join(out, "; ")
	}
	msg := "unrecognized directive: header_up, at Caddyfile:2 import chain [Caddyfile:6 (import cf)]"
	inSnippet := &RejectedError{Message: msg, Hints: []*i18n.Error{lineContext(msg, text), i18n.Errorf("caddy.hint_missing_plugin")}}
	err := explainSets(inSnippet, text, []string{"cf", "other"})
	if got := hints(err.(*RejectedError)); got != "the content of cf does not work inside a site block; a plugin may be missing from your Caddy build" {
		t.Fatalf("snippet line: %s", got)
	}
	inCheckSite := &RejectedError{Message: "Caddyfile:10: something"}
	if got := hints(explainSets(inCheckSite, text, []string{"cf", "other"}).(*RejectedError)); got != "the content of other does not work inside a site block" {
		t.Fatalf("check site line: %s", got)
	}
	keep := i18n.Errorf("caddy.hint_missing_plugin")
	elsewhere := &RejectedError{Message: "no line", Hints: []*i18n.Error{keep}}
	if e := explainSets(elsewhere, text, []string{"cf"}).(*RejectedError); len(e.Hints) != 1 || e.Hints[0] != keep {
		t.Fatalf("unrelated error changed: %s", hints(e))
	}
}

func TestLineContext(t *testing.T) {
	cfg := "{\n\tadmin 0.0.0.0:2019\n}\n\na.example.com {\n\timport sec\n\treverse_proxy 10.0.0.1:80\n}\n"
	got := lineContext("adapting config using caddyfile adapter: Caddyfile:7: parsed 'reverse_proxy' as a site address", cfg).Error()
	want := `line 7 of the generated config: "reverse_proxy 10.0.0.1:80" (in block "a.example.com" on line 5)`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := lineContext("Caddyfile:5: x", cfg).Error(); got != `line 5 of the generated config: "a.example.com {"` {
		t.Fatalf("block header line: %s", got)
	}
	for _, msg := range []string{"no line", "Caddyfile:0: x", "Caddyfile:99: x"} {
		if got := lineContext(msg, cfg); got != nil {
			t.Fatalf("%q: expected no context, got %s", msg, got)
		}
	}
}
