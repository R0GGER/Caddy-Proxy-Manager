package web

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/mail"
	"cpm/internal/models"
)

type sentMail struct{ to, subject, body string }

// postBody posts a form and returns the status and body.
func (c *client) postBody(path string, form url.Values) (int, string) {
	c.t.Helper()
	form.Set("csrf_token", c.csrf)
	resp, err := c.http.PostForm(c.base+path, form)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

var resetLinkRe = regexp.MustCompile(`/password/reset\?token=([A-Za-z0-9_-]+)`)

func TestInvitationsAndPasswordReset(t *testing.T) {
	loginFailDelay = 0
	caddySrv := httptest.NewServer(&fakeCaddy{})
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

	mails := make(chan sentMail, 10)
	sender := func(cfg mail.Config, to, subject, body string) error {
		if cfg.Host != "smtp.example.com" || cfg.Username != "" {
			t.Errorf("mail config: %+v", cfg)
		}
		mails <- sentMail{to, subject, body}
		return nil
	}
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, health.New(store), false, MailSender(sender))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	newClient := func() *client {
		jar, _ := cookiejar.New(nil)
		return &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
	}
	waitMail := func() sentMail {
		t.Helper()
		select {
		case m := <-mails:
			return m
		case <-time.After(5 * time.Second):
			t.Fatal("no mail sent")
			return sentMail{}
		}
	}
	noMail := func() {
		t.Helper()
		select {
		case m := <-mails:
			t.Fatalf("unexpected mail to %s", m.to)
		case <-time.After(200 * time.Millisecond):
		}
	}

	c := newClient()
	c.get("/setup", http.StatusOK)
	// The setup follows the default policy of 12 characters.
	if status, _ := c.postBody("/setup", url.Values{"email": {"admin@example.com"}, "password": {"short-pass1"}, "password_confirm": {"short-pass1"}}); status != http.StatusUnprocessableEntity {
		t.Fatalf("short setup password: status %d", status)
	}
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)

	// Without mail settings an invitation cannot be mailed and the login has no "Forgot password?".
	c.get("/global/mail", http.StatusOK)
	if status, _ := c.postBody("/users/new", url.Values{"email": {"x@example.com"}, "password_mode": {"invite"}, "send_mail": {"on"}}); status != http.StatusUnprocessableEntity {
		t.Fatalf("mail without settings: status %d", status)
	}

	// "Forgot password?" needs the CPM address for links.
	form := url.Values{"mail_host": {"smtp.example.com"}, "mail_security": {"none"}, "mail_port": {"25"}, "mail_from": {"cpm@example.com"},
		"mail_password": {"relay-secret"}, "password_reset_enabled": {"on"}, "password_change_allowed": {"on"}}
	if status, _ := c.postBody("/global/mail", form); status != http.StatusUnprocessableEntity {
		t.Fatalf("reset without base URL: status %d", status)
	}
	form.Set("mail_base_url", "https://cpm.example.com/")
	form.Set("password_min_length", "8")
	if status, _ := c.postBody("/global/mail", form); status != http.StatusUnprocessableEntity {
		t.Fatalf("minimum length below 12: status %d", status)
	}
	form.Set("password_min_length", "14")
	form.Set("password_complex", "on")
	c.post("/global/mail", form, http.StatusSeeOther)
	st, _ := store.GetSettings()
	if !st.PasswordResetActive() || st.MailBaseURL != "https://cpm.example.com" || st.PasswordMin() != 14 || !st.PasswordComplex || st.MailPassword != "relay-secret" {
		t.Fatalf("mail settings: %+v", st)
	}
	if body := c.get("/global/mail", http.StatusOK); strings.Contains(body, "relay-secret") {
		t.Fatal("SMTP password shown on the settings page")
	}

	// A new user with a password that ignores the policy is refused.
	if status, _ := c.postBody("/users/new", url.Values{"email": {"weak@example.com"}, "password": {"alllowercase-pw"}, "password_confirm": {"alllowercase-pw"}}); status != http.StatusUnprocessableEntity {
		t.Fatalf("weak password: status %d", status)
	}

	// Invitation by link and mail.
	status, body := c.postBody("/users/new", url.Values{"name": {"Bob"}, "email": {"bob@example.com"}, "password_mode": {"invite"}, "send_mail": {"on"}})
	if status != http.StatusOK || !strings.Contains(body, "https://cpm.example.com/password/reset?token=") || !strings.Contains(body, "wa.me") {
		t.Fatalf("invitation screen: %d\n%s", status, body)
	}
	m := waitMail()
	if m.to != "bob@example.com" || !strings.Contains(m.body, "Hello Bob,") || !strings.Contains(m.body, "shared with you") || strings.Contains(m.body, "https://cpm.example.com/login") {
		t.Fatalf("invitation mail: %+v", m)
	}
	token := resetLinkRe.FindStringSubmatch(m.body)[1]
	bob, _ := store.GetUserByEmail("bob@example.com")
	if bob.PasswordHash != "" {
		t.Fatal("invited user has a password")
	}

	// The link sets the password once.
	bc := newClient()
	if body := bc.get("/password/reset?token="+token, http.StatusOK); !strings.Contains(body, "bob@example.com") {
		t.Fatalf("reset form:\n%s", body)
	}
	if status, _ := bc.postBody("/password/reset", url.Values{"token": {token}, "password": {"Short-1!"}, "password_confirm": {"Short-1!"}}); status != http.StatusUnprocessableEntity {
		t.Fatalf("short password accepted: %d", status)
	}
	// Users cannot log in to CPM, so the page does not link to its login.
	if status, body := bc.postBody("/password/reset", url.Values{"token": {token}, "password": {"Bobs-Password-1"}, "password_confirm": {"Bobs-Password-1"}}); status != http.StatusOK || strings.Contains(body, `href="/login"`) {
		t.Fatalf("reset: %d\n%s", status, body)
	}
	bc.get("/password/reset?token="+token, http.StatusNotFound)
	bc.get("/login", http.StatusOK)
	bc.post("/login", url.Values{"email": {"bob@example.com"}, "password": {"Bobs-Password-1"}}, http.StatusForbidden)

	// Administrators change their own password, also when users may not.
	form.Del("password_change_allowed")
	c.post("/global/mail", form, http.StatusSeeOther)
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `href="/profile/password"`) {
		t.Fatal("change password missing in the user menu")
	}
	c.get("/profile/password", http.StatusOK)
	if status, _ := c.postBody("/profile/password", url.Values{"current_password": {"wrong"}, "password": {"Admin-Password-2"}, "password_confirm": {"Admin-Password-2"}}); status != http.StatusUnprocessableEntity {
		t.Fatalf("wrong current password: %d", status)
	}
	c.post("/profile/password", url.Values{"current_password": {"changeme1234"}, "password": {"Admin-Password-2"}, "password_confirm": {"Admin-Password-2"}}, http.StatusSeeOther)
	c.get("/profile/password", http.StatusOK)

	// Forgot password: a mail for users, none for administrators, the same answer for both.
	anon := newClient()
	if body := anon.get("/login", http.StatusOK); !strings.Contains(body, `href="/password/forgot"`) {
		t.Fatal("forgot password link missing")
	}
	anon.get("/password/forgot", http.StatusOK)
	_, adminBody := anon.postBody("/password/forgot", url.Values{"email": {"admin@example.com"}})
	noMail()
	_, bobBody := anon.postBody("/password/forgot", url.Values{"email": {"bob@example.com"}})
	m = waitMail()
	if m.to != "bob@example.com" || !strings.Contains(m.body, "https://cpm.example.com/password/reset?token=") {
		t.Fatalf("reset mail: %+v", m)
	}
	if strings.ReplaceAll(adminBody, "admin@example.com", "x") != strings.ReplaceAll(bobBody, "bob@example.com", "x") {
		t.Fatal("forgot password answers differ between an administrator and a user")
	}
	anon.postBody("/password/forgot", url.Values{"email": {"nobody@example.com"}})
	noMail()

	// A reset link of a user who became administrator stops working.
	resetToken := resetLinkRe.FindStringSubmatch(m.body)[1]
	bob, _ = store.GetUserByEmail("bob@example.com")
	bob.IsAdmin = true
	store.SaveUser(&bob)
	anon.get("/password/reset?token="+resetToken, http.StatusNotFound)

	// Administrators are never invited: no action in the list, no link.
	if body := c.get("/users", http.StatusOK); strings.Contains(body, `/users/2/invite"`) || strings.Contains(body, `/users/1/invite"`) {
		t.Fatal("invite action shown for an administrator")
	}
	c.get("/users/2/invite", http.StatusNotFound)
	c.post("/users/2/invite", url.Values{}, http.StatusNotFound)
	// A new administrator needs a password and gets no invitation screen or mail.
	if status, _ := c.postBody("/users/new", url.Values{"email": {"boss@example.com"}, "is_admin": {"on"}, "password_mode": {"invite"}, "send_mail": {"on"}}); status != http.StatusUnprocessableEntity {
		t.Fatalf("administrator without password: status %d", status)
	}
	status, body = c.postBody("/users/new", url.Values{"email": {"boss@example.com"}, "is_admin": {"on"}, "password_mode": {"invite"}, "send_mail": {"on"},
		"password": {"Boss-Password-1"}, "password_confirm": {"Boss-Password-1"}})
	if status != http.StatusNoContent || strings.Contains(body, "wa.me") {
		t.Fatalf("administrator got an invitation: %d\n%s", status, body)
	}
	noMail()
	bob.IsAdmin = false
	store.SaveUser(&bob)

	// Re-inviting creates a new link; the earlier one stops working.
	if body := c.get("/users", http.StatusOK); !strings.Contains(body, `/users/2/invite"`) {
		t.Fatal("invite action missing for a user")
	}
	c.get("/users/2/invite", http.StatusOK)
	_, body = c.postBody("/users/2/invite", url.Values{})
	first := resetLinkRe.FindStringSubmatch(body)[1]
	_, body = c.postBody("/users/2/invite", url.Values{})
	second := resetLinkRe.FindStringSubmatch(body)[1]
	anon.get("/password/reset?token="+first, http.StatusNotFound)
	anon.get("/password/reset?token="+second, http.StatusOK)

	// Without the CPM address the link would follow the Host header.
	store.SetSetting(models.KeyMailBaseURL, "")
	anon.get("/password/forgot", http.StatusNotFound)
	store.SetSetting(models.KeyMailBaseURL, "https://cpm.example.com")
	anon.get("/password/forgot", http.StatusOK)

	// Switching the feature off hides the pages.
	form.Del("password_reset_enabled")
	c.post("/global/mail", form, http.StatusSeeOther)
	anon.get("/password/forgot", http.StatusNotFound)
	if body := anon.get("/login", http.StatusOK); strings.Contains(body, `/password/forgot`) {
		t.Fatal("forgot password link shown while switched off")
	}

	// Mail settings are for administrators only.
	bob.IsAdmin = false
	store.SaveUser(&bob)
	bc.get("/global/mail", http.StatusUnauthorized)

	// The pages of protected hosts need a login rule.
	resp, err := http.Get(srv.URL + access.Prefix + "/forgot")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("access forgot without a rule: %d", resp.StatusCode)
	}
}

func TestAccessPasswordChange(t *testing.T) {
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

	hash, _ := auth.HashPassword("Bobs-Password-1")
	bob := models.User{Name: "Bob", Email: "bob@example.com", PasswordHash: hash}
	if err := store.SaveUser(&bob); err != nil {
		t.Fatal(err)
	}
	rule := models.AccessRule{Name: "Team", AuthMode: models.AuthUser, Satisfy: models.SatisfyAny, UserIDs: []int64{bob.ID}}
	if err := store.SaveAccessRule(&rule); err != nil {
		t.Fatal(err)
	}
	hdr := ruleHeader(rule.ID)
	me := func(c *accessClient) string {
		_, body := c.do("GET", access.Prefix+"/me", hdr, nil)
		return body
	}

	ac := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
	if body := me(ac); strings.Contains(body, "password_url") {
		t.Fatalf("me before login: %s", body)
	}
	if resp, _ := ac.do("GET", access.Prefix+"/password", hdr, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("password page before login: %d", resp.StatusCode)
	}
	if resp := ac.login(rule.ID, "bob@example.com", "Bobs-Password-1", "/"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login: %d", resp.StatusCode)
	}

	// Users may change their password unless the settings say otherwise.
	if body := me(ac); !strings.Contains(body, `"password_url":"/.cpm-access/password"`) || !strings.Contains(body, `"name":"Bob"`) || !strings.Contains(body, `"logout_url"`) {
		t.Fatalf("me after login: %s", body)
	}
	resp, body := ac.do("GET", access.Prefix+"/password", hdr, nil)
	m := accessCSRFRe.FindStringSubmatch(body)
	if resp.StatusCode != http.StatusOK || m == nil || !strings.Contains(body, `name="current_password"`) {
		t.Fatalf("password page: %d\n%s", resp.StatusCode, body)
	}
	post := func(current, pw string) int {
		resp, _ := ac.do("POST", access.Prefix+"/password", hdr, url.Values{"csrf_token": {m[1]}, "current_password": {current}, "password": {pw}, "password_confirm": {pw}})
		return resp.StatusCode
	}
	if status := post("wrong", "Bobs-Password-2"); status != http.StatusUnprocessableEntity {
		t.Fatalf("wrong current password: %d", status)
	}
	if status := post("Bobs-Password-1", "short"); status != http.StatusUnprocessableEntity {
		t.Fatalf("short password: %d", status)
	}
	if status := post("Bobs-Password-1", "Bobs-Password-2"); status != http.StatusOK {
		t.Fatalf("change: %d", status)
	}
	bob, _ = store.GetUser(bob.ID)
	if !auth.CheckPassword(bob.PasswordHash, "Bobs-Password-2") {
		t.Fatal("password not changed")
	}
	// The session continues with the new password.
	if body := me(ac); !strings.Contains(body, "password_url") {
		t.Fatalf("session lost after the change: %s", body)
	}

	store.SetSetting(models.KeyPasswordChangeAllowed, "0")
	if body := me(ac); strings.Contains(body, "password_url") {
		t.Fatalf("me while switched off: %s", body)
	}
	if resp, _ := ac.do("GET", access.Prefix+"/password", hdr, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("password page while switched off: %d", resp.StatusCode)
	}
}

func TestPasswordTokens(t *testing.T) {
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	u := models.User{Email: "a@example.com"}
	if err := store.SaveUser(&u); err != nil {
		t.Fatal(err)
	}
	expired, _ := store.CreatePasswordToken(u.ID, models.TokenReset, -time.Minute)
	if _, err := store.LookupPasswordToken(expired); err == nil {
		t.Fatal("expired token accepted")
	}
	tok, _ := store.CreatePasswordToken(u.ID, models.TokenInvite, time.Hour)
	if got, err := store.LookupPasswordToken(tok); err != nil || got.UserID != u.ID || got.Purpose != models.TokenInvite {
		t.Fatalf("lookup: %+v %v", got, err)
	}
	if _, err := store.LookupPasswordToken(""); err == nil {
		t.Fatal("empty token accepted")
	}
	if err := store.SetUserPassword(u.ID, "hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LookupPasswordToken(tok); err == nil {
		t.Fatal("token still valid after a password change")
	}
	// Only a new password, email address or role withdraws the links.
	u, _ = store.GetUser(u.ID)
	for name, c := range map[string]struct {
		change func()
		valid  bool
	}{
		"name":     {func() { u.Name = "New name" }, true},
		"password": {func() { u.PasswordHash = "hash2" }, false},
		"email":    {func() { u.Email = "b@example.com" }, false},
		"role":     {func() { u.IsAdmin = true }, false},
	} {
		tok, _ = store.CreatePasswordToken(u.ID, models.TokenReset, time.Hour)
		c.change()
		if err := store.SaveUser(&u); err != nil {
			t.Fatal(err)
		}
		if _, err := store.LookupPasswordToken(tok); (err == nil) != c.valid {
			t.Errorf("token after a new %s: %v", name, err)
		}
	}
	tok, _ = store.CreatePasswordToken(u.ID, models.TokenInvite, time.Hour)
	store.DeleteUser(u.ID)
	if _, err := store.LookupPasswordToken(tok); err == nil {
		t.Fatal("token of a deleted user still valid")
	}
}
