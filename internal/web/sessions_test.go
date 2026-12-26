package web

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func TestRevokeSessions(t *testing.T) {
	loginFailDelay = 0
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
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, health.New(store), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	const password = "Some-Password-1"
	hash, _ := auth.HashPassword(password)
	admin := models.User{Email: "admin@example.com", PasswordHash: hash, IsAdmin: true}
	boss := models.User{Email: "boss@example.com", PasswordHash: hash, IsAdmin: true}
	bob := models.User{Email: "bob@example.com", PasswordHash: hash}
	for _, u := range []*models.User{&admin, &boss, &bob} {
		if err := store.SaveUser(u); err != nil {
			t.Fatal(err)
		}
	}
	rule := models.AccessRule{Name: "Team", AuthMode: models.AuthUser, Satisfy: models.SatisfyAny, UserIDs: []int64{boss.ID, bob.ID}}
	if err := store.SaveAccessRule(&rule); err != nil {
		t.Fatal(err)
	}

	login := func(email string) *client {
		t.Helper()
		jar, _ := cookiejar.New(nil)
		c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
		c.get("/login", http.StatusOK)
		c.post("/login", url.Values{"email": {email}, "password": {password}}, http.StatusSeeOther)
		c.get("/users", http.StatusOK)
		return c
	}
	siteLogin := func(email string) *accessClient {
		t.Helper()
		c := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
		if resp := c.login(rule.ID, email, password, "/"); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("site login of %s: %d", email, resp.StatusCode)
		}
		return c
	}
	site := func(c *accessClient, want int) {
		t.Helper()
		if resp := c.verify(rule.ID, http.MethodGet); resp.StatusCode != want {
			t.Fatalf("verify: status %d, want %d", resp.StatusCode, want)
		}
	}
	revokePath := func(u models.User) string { return fmt.Sprintf("/users/%d/revoke-sessions", u.ID) }

	c := login("admin@example.com")
	boss1, boss2 := login("boss@example.com"), login("boss@example.com")
	bossSite, bobSite := siteLogin("boss@example.com"), siteLogin("bob@example.com")
	site(bossSite, http.StatusOK)
	site(bobSite, http.StatusOK)

	// The list offers it for others, the user menu for the own account.
	body := c.get("/users", http.StatusOK)
	if !strings.Contains(body, revokePath(boss)) || !strings.Contains(body, revokePath(bob)) || strings.Contains(body, revokePath(admin)) {
		t.Fatal("wrong revoke actions in the list of users")
	}
	if !strings.Contains(body, `action="/profile/revoke-sessions"`) {
		t.Fatal("log out everywhere missing in the user menu")
	}

	// Without a valid CSRF token nothing happens.
	for _, path := range []string{revokePath(boss), "/profile/revoke-sessions"} {
		resp, err := c.http.PostForm(srv.URL+path, url.Values{"csrf_token": {"wrong"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s without CSRF token: %d", path, resp.StatusCode)
		}
	}
	boss1.get("/users", http.StatusOK)
	c.post("/users/999/revoke-sessions", url.Values{}, http.StatusNotFound)

	// Revoking ends all sessions of that user and of nobody else.
	c.post(revokePath(boss), url.Values{}, http.StatusSeeOther)
	boss1.get("/users", http.StatusUnauthorized)
	boss2.get("/users", http.StatusUnauthorized)
	site(bossSite, http.StatusFound)
	site(bobSite, http.StatusOK)
	c.get("/users", http.StatusOK)

	// The same password still works, and saving the user, here with data from
	// before the revocation, does not bring the old sessions back.
	boss1 = login("boss@example.com")
	bossSite = siteLogin("boss@example.com")
	site(bossSite, http.StatusOK)
	if err := store.SaveUser(&boss); err != nil {
		t.Fatal(err)
	}
	boss2.get("/users", http.StatusUnauthorized)
	boss1.get("/users", http.StatusOK)

	// A password change after a revocation keeps the current browser logged in.
	boss1.post("/profile/password", url.Values{"current_password": {password}, "password": {"Other-Password-2"}, "password_confirm": {"Other-Password-2"}}, http.StatusSeeOther)
	boss1.get("/users", http.StatusOK)
	site(bossSite, http.StatusFound)

	c.post(revokePath(bob), url.Values{}, http.StatusSeeOther)
	site(bobSite, http.StatusFound)
	bobSite = siteLogin("bob@example.com")
	_, page := bobSite.do("GET", access.Prefix+"/password", ruleHeader(rule.ID), nil)
	m := accessCSRFRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("password page:\n%s", page)
	}
	if resp, _ := bobSite.do("POST", access.Prefix+"/password", ruleHeader(rule.ID), url.Values{"csrf_token": {m[1]},
		"current_password": {password}, "password": {"Other-Password-2"}, "password_confirm": {"Other-Password-2"}}); resp.StatusCode != http.StatusOK {
		t.Fatalf("password change on the site: %d", resp.StatusCode)
	}
	site(bobSite, http.StatusOK)

	// Log out everywhere includes the current browser.
	c2 := login("admin@example.com")
	if resp := c.post("/profile/revoke-sessions", url.Values{}, http.StatusSeeOther); resp.Header.Get("Location") != "/login" {
		t.Fatalf("log out everywhere: redirect to %q", resp.Header.Get("Location"))
	}
	c.get("/users", http.StatusUnauthorized)
	c2.get("/users", http.StatusUnauthorized)
	login("admin@example.com")
}
