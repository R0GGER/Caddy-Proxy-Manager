package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

// publicRoutes are the only routes of CPM that work without a session. Add a
// route here only when everyone may open it.
var publicRoutes = []string{
	"GET /static/",
	"GET /setup",
	"POST /setup",
	"GET /login",
	"POST /login",
	"POST /logout",
	"GET /password/forgot",
	"POST /password/forgot",
	"GET /password/reset",
	"POST /password/reset",
}

var pathParamRe = regexp.MustCompile(`\{[^}]+\}`)

// registeredRoutes lists the routes; registering them does not use the fields
// of the server.
func registeredRoutes() []route {
	return (&Server{}).routes(fstest.MapFS{}).routes
}

func TestPublicRoutes(t *testing.T) {
	var got []string
	for _, rt := range registeredRoutes() {
		if rt.public {
			got = append(got, rt.pattern)
		}
	}
	want := slices.Clone(publicRoutes)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("public routes:\n got %q\nwant %q", got, want)
	}
}

// TestAdminRoutesBlocked opens every other route without a session and with
// the session of an administrator who has become a regular user.
func TestAdminRoutesBlocked(t *testing.T) {
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	logStore, err := logs.Open(filepath.Join(t.TempDir(), "logs"))
	if err != nil {
		t.Fatal(err)
	}
	defer logStore.Close()
	am := auth.NewManager([]byte("test-secret-test-secret-test-secret"), store)
	h, err := New(store, am, caddy.NewApplier(store), logStore, health.New(store), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	admin := models.User{Email: "admin@example.com", PasswordHash: "hash-admin", IsAdmin: true}
	user := models.User{Email: "user@example.com", PasswordHash: "hash-user", IsAdmin: true}
	for _, u := range []*models.User{&admin, &user} {
		if err := store.SaveUser(u); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	am.SetSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), user, false)
	session := rec.Result().Cookies()
	if len(session) == 0 {
		t.Fatal("no session cookie")
	}

	// The timeout makes an unprotected stream fail instead of hang.
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	// do sends a valid CSRF token, so that only the session can be refused.
	do := func(method, path string, cookies []*http.Cookie) (*http.Response, error) {
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			return nil, err
		}
		csrf := strings.Repeat("a", 64)
		req.Header.Set("X-Requested-With", "fetch")
		req.Header.Set("X-CSRF-Token", csrf)
		req.AddCookie(&http.Cookie{Name: "cpm_csrf", Value: csrf})
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return resp, err
	}

	// The session is valid as long as the user is an administrator.
	if resp, err := do(http.MethodGet, "/hosts/proxy", session); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("administrator: %v %v", resp, err)
	}
	user.IsAdmin = false
	if err := store.SaveUser(&user); err != nil {
		t.Fatal(err)
	}

	checked := 0
	for _, rt := range registeredRoutes() {
		if rt.public {
			continue
		}
		checked++
		method, pattern, _ := strings.Cut(rt.pattern, " ")
		path := pathParamRe.ReplaceAllString(strings.TrimSuffix(pattern, "{$}"), "1")
		for name, cookies := range map[string][]*http.Cookie{"no session": nil, "regular user": session} {
			resp, err := do(method, path, cookies)
			if err != nil {
				t.Errorf("%s, %s: %v", rt.pattern, name, err)
				continue
			}
			if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("X-Redirect") != "/login" {
				t.Errorf("%s, %s: status %d, X-Redirect %q", rt.pattern, name, resp.StatusCode, resp.Header.Get("X-Redirect"))
			}
		}
	}
	if checked < 100 {
		t.Fatalf("checked only %d routes; is the route list complete?", checked)
	}
}
