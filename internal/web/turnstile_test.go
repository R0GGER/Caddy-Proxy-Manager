package web

import (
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
	"cpm/internal/turnstile"
)

func TestTurnstile(t *testing.T) {
	loginFailDelay = 0
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch {
		case r.PostForm.Get("secret") != "s3cret":
			w.Write([]byte(`{"success":false,"error-codes":["invalid-input-secret"]}`))
		case r.PostForm.Get("response") == "good":
			w.Write([]byte(`{"success":true}`))
		default:
			w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
		}
	}))
	defer cf.Close()
	oldURL := turnstile.VerifyURL
	turnstile.VerifyURL = cf.URL
	defer func() { turnstile.VerifyURL = oldURL }()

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
	store.SetSetting(models.KeyAccessAddress, "127.0.0.1:8080")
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

	noFollow := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	newClient := func(base string) *client {
		jar, _ := cookiejar.New(nil)
		return &client{t: t, base: base, http: &http.Client{Jar: jar, CheckRedirect: noFollow}}
	}
	c := newClient(srv.URL)
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)
	c.get("/access-rules", http.StatusOK)
	c.post("/access-rules/new", url.Values{"name": {"Shared"}, "auth_mode": {"password"}, "password": {"sharedpass1"}, "password_confirm": {"sharedpass1"}}, http.StatusNoContent)
	rules, _ := store.ListAccessRules()
	rule := rules[0].ID

	// Switching Turnstile on needs both keys and a solved test widget.
	c.get("/global/login", http.StatusOK)
	save := func(form url.Values, status int) {
		t.Helper()
		form.Set("section", "login")
		c.post("/global", form, status)
	}
	on := func(site, secret, token string) url.Values {
		return url.Values{"turnstile_enabled": {"on"}, "turnstile_site_key": {site}, "turnstile_secret_key": {secret}, turnstile.ResponseField: {token}}
	}
	save(on("", "s3cret", "good"), http.StatusUnprocessableEntity)
	save(on("0xSITE", "", "good"), http.StatusUnprocessableEntity)
	save(on("0xSITE", "s3cret", ""), http.StatusUnprocessableEntity)
	save(on("0xSITE", "wrong", "good"), http.StatusUnprocessableEntity)
	save(on("0xSITE", "s3cret", "bad"), http.StatusUnprocessableEntity)
	if st, _ := store.GetSettings(); st.TurnstileEnabled || st.TurnstileSecretKey != "" {
		t.Fatalf("Turnstile saved without a valid test: %+v", st)
	}
	save(on("0xSITE", "s3cret", "good"), http.StatusSeeOther)
	if st, _ := store.GetSettings(); !st.TurnstileActive() || st.TurnstileSiteKey != "0xSITE" || st.TurnstileSecretKey != "s3cret" {
		t.Fatalf("Turnstile settings: %+v", st)
	}
	body := c.get("/global/login", http.StatusOK)
	if strings.Contains(body, "s3cret") || !strings.Contains(body, `value="0xSITE"`) || !strings.Contains(body, `name="clear_turnstile_secret"`) {
		t.Fatal("settings page leaks the secret key or misses the site key")
	}
	// Unchanged keys need no new test; other fields of the page save as before.
	save(on("0xSITE", "", ""), http.StatusSeeOther)
	save(url.Values{"login_max_client": {"8"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); !st.TurnstileActive() || st.TurnstileSecretKey != "s3cret" || st.LoginMaxClient != 8 {
		t.Fatalf("settings after saving again: %+v", st)
	}

	// The CPM login asks for the widget and checks its token.
	lc := newClient(srv.URL)
	if body := lc.get("/login", http.StatusOK); !strings.Contains(body, `class="cf-turnstile mb-3" data-sitekey="0xSITE"`) {
		t.Fatal("widget missing on the login page")
	}
	lc.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}}, http.StatusUnauthorized)
	lc.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}, turnstile.ResponseField: {"bad"}}, http.StatusUnauthorized)
	lc.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}, turnstile.ResponseField: {"good"}}, http.StatusSeeOther)

	// So does the login of an access rule.
	accessLogin := func(ip, token string) int {
		t.Helper()
		ac := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
		h := ruleHeader(rule)
		h.Set("X-Forwarded-For", ip)
		_, page := ac.do("GET", access.Prefix+"/login", h, nil)
		m := accessCSRFRe.FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("access login page:\n%s", page)
		}
		form := url.Values{"csrf_token": {m[1]}, "password": {"sharedpass1"}, "rd": {"/"}}
		if token != "" {
			form.Set(turnstile.ResponseField, token)
		}
		resp, _ := ac.do("POST", access.Prefix+"/login", h, form)
		return resp.StatusCode
	}
	if got := accessLogin("203.0.113.5", ""); got != http.StatusUnauthorized {
		t.Fatalf("access login without token: %d", got)
	}
	if got := accessLogin("203.0.113.5", "good"); got != http.StatusSeeOther {
		t.Fatalf("access login with token: %d", got)
	}
	ac := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
	if _, page := ac.do("GET", access.Prefix+"/login", ruleHeader(rule), nil); !strings.Contains(page, `data-sitekey="0xSITE"`) {
		t.Fatal("widget missing on the access login page")
	}

	// Addresses under Never block skip the check and do not see the widget.
	store.SetSetting(models.KeyLoginExempt, "198.51.100.7")
	if got := accessLogin("198.51.100.7", ""); got != http.StatusSeeOther {
		t.Fatalf("exempt access login: %d", got)
	}
	h2 := ruleHeader(rule)
	h2.Set("X-Forwarded-For", "198.51.100.7")
	if _, page := ac.do("GET", access.Prefix+"/login", h2, nil); strings.Contains(page, "cf-turnstile") {
		t.Fatal("exempt address sees the widget")
	}
	store.SetSetting(models.KeyLoginExempt, "")

	// When Cloudflare does not answer, the login is refused.
	turnstile.VerifyURL = "http://127.0.0.1:1/siteverify"
	if got := accessLogin("203.0.113.6", "good"); got != http.StatusServiceUnavailable {
		t.Fatalf("access login with Cloudflare down: %d", got)
	}
	turnstile.VerifyURL = cf.URL

	// CPM_TURNSTILE=off ignores the settings.
	off, err := New(store, am, caddy.NewApplier(store), logStore, health.New(store), false, TurnstileOff())
	if err != nil {
		t.Fatal(err)
	}
	offSrv := httptest.NewServer(off)
	defer offSrv.Close()
	oc := newClient(offSrv.URL)
	if body := oc.get("/login", http.StatusOK); strings.Contains(body, "cf-turnstile") {
		t.Fatal("widget shown with CPM_TURNSTILE=off")
	}
	oc.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}}, http.StatusSeeOther)
	if body := oc.get("/global/login", http.StatusOK); !strings.Contains(body, "CPM_TURNSTILE=off") {
		t.Fatal("settings page does not tell that Turnstile is switched off")
	}

	// Switching it off again needs no test.
	save(url.Values{"turnstile_site_key": {"0xSITE"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.TurnstileEnabled {
		t.Fatalf("Turnstile still on: %+v", st)
	}
}
