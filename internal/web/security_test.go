package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/db"
	"cpm/internal/models"
)

func TestFaviconSVGSandboxed(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old.svg" {
			http.Redirect(w, r, "/icon.svg", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write([]byte("<svg><script>alert(1)</script></svg>"))
	}))
	defer upstream.Close()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	s := &Server{store: store, favicons: newFaviconCache()}
	// An icon on the own network still works, also after a redirect.
	store.SetFaviconURL("a.example.com", upstream.URL+"/old.svg")
	req := httptest.NewRequest(http.MethodGet, "/favicon/a.example.com", nil)
	req.SetPathValue("domain", "a.example.com")
	w := httptest.NewRecorder()
	s.favicon(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("svg icon: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox;") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("svg without sandbox: %q", csp)
	}
}

func TestFaviconClientAddresses(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer local.Close()
	c := newFaviconClient()
	for _, u := range []string{"http://169.254.169.254/", "http://[fe80::1]/", "http://[::ffff:169.254.169.254]/", "http://224.0.0.1/"} {
		if _, err := c.Get(u); err == nil || !strings.Contains(err.Error(), errFaviconAddress.Error()) {
			t.Errorf("%s: %v", u, err)
		}
	}
	get := func(trip *faviconTrip) error {
		req, _ := http.NewRequestWithContext(context.WithValue(context.Background(), faviconTripKey{}, trip), http.MethodGet, local.URL, nil)
		resp, err := c.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	trip := &faviconTrip{}
	if err := get(trip); err != nil {
		t.Fatalf("internal icon refused: %v", err)
	}
	// After a public address, a redirect to an internal one is refused.
	trip.public.Store(true)
	req, _ := http.NewRequestWithContext(context.WithValue(context.Background(), faviconTripKey{}, trip), http.MethodGet, local.URL, nil)
	if err := c.CheckRedirect(req, nil); err != nil {
		t.Fatal(err)
	}
	if err := get(trip); err == nil || !strings.Contains(err.Error(), errFaviconAddress.Error()) {
		t.Fatalf("redirect to internal address: %v", err)
	}
}

func TestACMEEmailValues(t *testing.T) {
	for v, want := range map[string]bool{
		"me@example.com": true, "{env.EMAIL}": true, "{$EMAIL}": true,
		"me@example.com\nadmin 0.0.0.0:2019": false, "x }": false, "{a}\n{b}": false, "{$EMAIL}\n": false,
	} {
		if got := validEmail(v) || placeholderRe.MatchString(v); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
}

func TestLocalPath(t *testing.T) {
	for p, ok := range map[string]bool{
		"/": true, "/app?x=1": true, "/app?next=//a\\b#c": true, "/a%5Cb": true,
		"": false, "https://evil.example": false, "//evil.example": false, "/\\evil.example": false,
		"/\t/evil.example/": false, "/\t\\evil.example": false, "/\n/evil.example": false,
		"/./\\evil.example": false, "/x/../\\evil.example": false,
	} {
		if got := localPath(p, "DEF"); (got == p) != ok {
			t.Errorf("localPath(%q) = %q", p, got)
		}
		w := httptest.NewRecorder()
		http.Redirect(w, httptest.NewRequest(http.MethodGet, "/", nil), localPath(p, "/"), http.StatusSeeOther)
		if loc := w.Header().Get("Location"); strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") || strings.Contains(loc, "\t") {
			t.Errorf("%q leaves the site: %q", p, loc)
		}
	}
}
