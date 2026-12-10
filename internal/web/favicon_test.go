package web

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/health"
	"cpm/internal/db"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestFaviconHost(t *testing.T) {
	cases := map[string]string{
		"App.Example.com":      "app.example.com",
		"a.b.example.com":      "a.b.example.com",
		"*.example.com":        "example.com",
		"adresboek.hibbit.net": "adresboek.hibbit.net",
		"a.example.com:8443":   "a.example.com",
	}
	for in, want := range cases {
		if got, ok := faviconHost(in); !ok || got != want {
			t.Errorf("faviconHost(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "bad domain", "../etc", "a_b.example.com", "*", strings.Repeat("a", 254)} {
		if _, ok := faviconHost(in); ok {
			t.Errorf("faviconHost(%q) accepted", in)
		}
	}
}

func TestFaviconSrc(t *testing.T) {
	if got := faviconSrc("App.example.com", ""); got != "/favicon/app.example.com" {
		t.Fatalf("auto src: %s", got)
	}
	a, b := faviconSrc("a.example.com", "https://x/1.png"), faviconSrc("a.example.com", "https://x/2.png")
	if !strings.HasPrefix(a, "/favicon/a.example.com?v=") || a == b {
		t.Fatalf("custom src not versioned: %s %s", a, b)
	}
}

func TestParseFaviconsName(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{
		"favicon_fields": {"1"}, "favicon_domain": {"emby.example.com"}, "favicon_url": {"Plex"},
	}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ParseForm()
	favs, err := parseFavicons(r, []string{"emby.example.com"})
	if err != nil || favs["emby.example.com"] != "https://faviconapi.com/plex" {
		t.Fatalf("bare name not turned into a faviconapi URL: %v %v", favs, err)
	}
	r.PostForm.Set("favicon_url", "not a url")
	if _, err := parseFavicons(r, []string{"emby.example.com"}); err == nil {
		t.Fatal("text with spaces accepted")
	}
}

func TestFaviconHandler(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/adresboek.hibbit.net", "/custom.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("png:" + r.URL.Path))
		case "/notimage":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>"))
		default:
			// faviconapi.com answers misses with 404 plus its own image.
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte("fallback"))
		}
	}))
	defer upstream.Close()

	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	s := &Server{store: store, favicons: newFaviconCache()}
	s.favicons.api = upstream.URL + "/"

	get := func(domain string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/favicon/"+url.PathEscape(domain), nil)
		req.SetPathValue("domain", domain)
		w := httptest.NewRecorder()
		s.favicon(w, req)
		return w
	}

	// Subdomains are looked up with their full hostname.
	w := get("adresboek.hibbit.net")
	if w.Code != http.StatusOK || w.Body.String() != "png:/adresboek.hibbit.net" || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("subdomain lookup: %d %q", w.Code, w.Body.String())
	}
	// Cached: no second upstream call.
	get("adresboek.hibbit.net")
	if n := calls.Load(); n != 1 {
		t.Fatalf("expected 1 upstream call, got %d", n)
	}

	// A 404 with an image body is still a miss and yields an empty 404.
	if w := get("unknown.example.com"); w.Code != http.StatusNotFound || w.Body.Len() != 0 {
		t.Fatalf("miss: %d %q", w.Code, w.Body.String())
	}
	if w := get("bad domain"); w.Code != http.StatusNotFound {
		t.Fatalf("invalid domain: %d", w.Code)
	}

	// A custom URL takes precedence over faviconapi.
	store.SetFaviconURL("unknown.example.com", upstream.URL+"/custom.png")
	if w := get("unknown.example.com"); w.Code != http.StatusOK || w.Body.String() != "png:/custom.png" {
		t.Fatalf("custom url: %d %q", w.Code, w.Body.String())
	}
	// Non-image responses are rejected.
	store.SetFaviconURL("unknown.example.com", upstream.URL+"/notimage")
	if w := get("unknown.example.com"); w.Code != http.StatusNotFound {
		t.Fatalf("non-image: %d", w.Code)
	}
}

func TestFaviconSaveAndCleanup(t *testing.T) {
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
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}

	// The favicon route requires a logged-in user.
	if resp, err := c.http.Get(srv.URL + "/favicon/example.com"); err != nil || resp.StatusCode == http.StatusOK {
		t.Fatalf("favicon route reachable without login: %v %v", resp, err)
	}

	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)
	c.get("/hosts/proxy", http.StatusOK)

	base := url.Values{"domains": {"a.example.com, b.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.1:80"}, "enabled": {"on"}}
	withFavs := func(v url.Values, pairs ...string) url.Values {
		out := url.Values{}
		for k, vs := range v {
			out[k] = append([]string(nil), vs...)
		}
		out.Set("favicon_fields", "1")
		for i := 0; i+1 < len(pairs); i += 2 {
			out.Add("favicon_domain", pairs[i])
			out.Add("favicon_url", pairs[i+1])
		}
		return out
	}

	c.post("/hosts/proxy/new", withFavs(base, "a.example.com", "ftp://x/icon.png", "b.example.com", ""), http.StatusUnprocessableEntity)
	// Only the first domain carries the host's favicon.
	c.post("/hosts/proxy/new", withFavs(base, "a.example.com", "https://icons.example/a.png", "b.example.com", "https://icons.example/ignored.png", "other.example.com", "https://x/o.png"), http.StatusNoContent)
	favs, _ := store.AllFaviconURLs()
	if len(favs) != 1 || favs["a.example.com"] != "https://icons.example/a.png" {
		t.Fatalf("saved favicons: %v", favs)
	}
	form := c.get("/hosts/proxy/1/form", http.StatusOK)
	if !strings.Contains(form, `value="https://icons.example/a.png"`) || strings.Contains(form, `name="favicon_domain" value="b.example.com"`) {
		t.Fatal("form should show one favicon field for the first domain")
	}
	list := c.get("/hosts/proxy", http.StatusOK)
	if !strings.Contains(list, "/favicon/a.example.com?v=") || strings.Contains(list, "/favicon/b.example.com") {
		t.Fatalf("list should show one favicon per host")
	}

	// Dropping a domain from the host drops its favicon.
	upd := withFavs(base, "b.example.com", "https://icons.example/b.png")
	upd.Set("domains", "b.example.com")
	c.post("/hosts/proxy/1", upd, http.StatusNoContent)
	favs, _ = store.AllFaviconURLs()
	if len(favs) != 1 || favs["b.example.com"] != "https://icons.example/b.png" {
		t.Fatalf("favicons after update: %v", favs)
	}

	// Disabled: no favicons in list or form, and saving keeps the custom URL.
	store.SetSetting(models.KeyFaviconsDisabled, "1")
	if list := c.get("/hosts/proxy", http.StatusOK); strings.Contains(list, "/favicon/") {
		t.Fatal("list shows favicons while disabled")
	}
	if form := c.get("/hosts/proxy/1/form", http.StatusOK); strings.Contains(form, "favicon_fields") {
		t.Fatal("form shows favicon fields while disabled")
	}
	plain := url.Values{}
	for k, vs := range base {
		plain[k] = vs
	}
	plain.Set("domains", "b.example.com")
	c.post("/hosts/proxy/1", plain, http.StatusNoContent)
	if favs, _ = store.AllFaviconURLs(); favs["b.example.com"] != "https://icons.example/b.png" {
		t.Fatalf("custom favicon lost while disabled: %v", favs)
	}
	c.get("/favicon/b.example.com", http.StatusNotFound)
	store.SetSetting(models.KeyFaviconsDisabled, "")

	c.post("/hosts/proxy/1/delete", url.Values{}, http.StatusSeeOther)
	if favs, _ = store.AllFaviconURLs(); len(favs) != 0 {
		t.Fatalf("favicons after delete: %v", favs)
	}
}
