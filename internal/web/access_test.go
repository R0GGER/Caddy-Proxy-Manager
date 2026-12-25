package web

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

var accessCSRFRe = regexp.MustCompile(`name="csrf_token" value="([0-9a-f]+)"`)

// accessClient talks to the /.cpm-access pages the way Caddy proxies them.
type accessClient struct {
	t       *testing.T
	base    string
	cookies map[string]string
}

func (c *accessClient) do(method, path string, header http.Header, form url.Values) (*http.Response, string) {
	c.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, c.base+path, body)
	for k, v := range header {
		req.Header[k] = v
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range c.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	for _, ck := range resp.Cookies() {
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	return resp, string(b)
}

func ruleHeader(id int64) http.Header {
	return http.Header{access.RuleHeader: {strconv.FormatInt(id, 10)}}
}

// login fetches the login page of the rule and posts the form.
func (c *accessClient) login(rule int64, username, password, rd string) *http.Response {
	c.t.Helper()
	return c.loginFrom("", rule, username, password, rd)
}

// loginFrom logs in as if Caddy forwarded the visitor address ip.
func (c *accessClient) loginFrom(ip string, rule int64, username, password, rd string) *http.Response {
	c.t.Helper()
	resp, body := c.do("GET", access.Prefix+"/login?rd="+url.QueryEscape(rd), ruleHeader(rule), nil)
	m := accessCSRFRe.FindStringSubmatch(body)
	if resp.StatusCode != http.StatusOK || m == nil {
		c.t.Fatalf("login page: %d\n%s", resp.StatusCode, body)
	}
	h := ruleHeader(rule)
	if ip != "" {
		h.Set("X-Forwarded-For", ip)
	}
	resp, _ = c.do("POST", access.Prefix+"/login", h, url.Values{
		"csrf_token": {m[1]}, "username": {username}, "password": {password}, "rd": {rd},
	})
	return resp
}

func (c *accessClient) verify(rule int64, method string) *http.Response {
	c.t.Helper()
	resp, _ := c.do("GET", access.Prefix+"/verify?rule="+strconv.FormatInt(rule, 10),
		http.Header{"X-Forwarded-Method": {method}, "X-Forwarded-Uri": {"/app?x=1"}}, nil)
	return resp
}

func TestParseLinksSession(t *testing.T) {
	for _, c := range []struct {
		hours, remember string
		wantHours       int
		wantRemember    string
	}{
		{"8", "on", 8, models.RememberOn},
		{"24", "off", 24, models.RememberOff},
		{"0", "", 0, ""},
		{"5", "maybe", 0, ""},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(url.Values{"session_hours": {c.hours}, "session_remember": {c.remember}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.ParseForm()
		if l := parseLinks(r); l.SessionHours != c.wantHours || l.SessionRemember != c.wantRemember {
			t.Errorf("%s/%s: %d %q", c.hours, c.remember, l.SessionHours, l.SessionRemember)
		}
	}
}

func TestAccessRules(t *testing.T) {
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
	store.SetSetting(models.KeyAccessAddress, "127.0.0.1:8080")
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
	noFollow := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: noFollow}}
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)
	for _, p := range []string{"/groups", "/groups/new/form", "/access-rules", "/access-rules/new/form", "/users/new/form"} {
		c.get(p, http.StatusOK)
	}
	body := c.get("/access-rules", http.StatusOK)
	if !regexp.MustCompile(`(?s)nav-item active">\s*<a class="nav-link" href="/users"`).MatchString(body) {
		t.Fatal("Permissions menu missing or not highlighted")
	}
	if !regexp.MustCompile(`list-group-item[^"]*active" href="/access-rules"`).MatchString(body) {
		t.Fatal("Access Rules sidebar item missing or not highlighted")
	}

	// A user who is not an administrator cannot log in to CPM itself, also not
	// with the can_login field of older versions.
	c.post("/users/new", url.Values{"name": {"Bob"}, "email": {"bob@example.com"}, "password": {"bobpassword1"}, "password_confirm": {"bobpassword1"}, "can_login": {"on"}}, http.StatusOK)
	bob, err := store.GetUserByEmail("bob@example.com")
	if err != nil || bob.IsAdmin {
		t.Fatalf("bob: %+v %v", bob, err)
	}
	bobJar, _ := cookiejar.New(nil)
	bc := &client{t: t, base: srv.URL, http: &http.Client{Jar: bobJar, CheckRedirect: noFollow}}
	bc.get("/login", http.StatusOK)
	const noAccess = "You do not have access"
	if status, body := bc.postBody("/login", url.Values{"email": {"bob@example.com"}, "password": {"bobpassword1"}}); status != http.StatusForbidden || !strings.Contains(body, noAccess) {
		t.Fatalf("login of a user: %d\n%s", status, body)
	}
	bc.get("/hosts/proxy", http.StatusUnauthorized)
	// With a wrong password the answer does not tell that the account exists.
	bc.get("/login", http.StatusOK)
	if status, body := bc.postBody("/login", url.Values{"email": {"bob@example.com"}, "password": {"wrong-password"}}); status != http.StatusUnauthorized || strings.Contains(body, noAccess) {
		t.Fatalf("wrong password of a user: %d\n%s", status, body)
	}

	// The only administrator cannot switch off admin.
	admin, _ := store.GetUserByEmail("admin@example.com")
	adminForm := "/users/" + strconv.FormatInt(admin.ID, 10) + "/form"
	locked := regexp.MustCompile(`name="is_admin"[^>]*disabled`)
	if !locked.MatchString(c.get(adminForm, http.StatusOK)) {
		t.Fatal("last admin switch not locked")
	}
	if locked.MatchString(c.get("/users/"+strconv.FormatInt(bob.ID, 10)+"/form", http.StatusOK)) {
		t.Fatal("non-admin switch locked")
	}

	c.get("/groups", http.StatusOK)
	c.post("/groups/new", url.Values{"name": {"Team"}, "members": {strconv.FormatInt(bob.ID, 10)}}, http.StatusNoContent)
	groups, _ := store.ListGroups()
	if len(groups) != 1 {
		t.Fatalf("groups: %+v", groups)
	}
	gid := strconv.FormatInt(groups[0].ID, 10)

	c.get("/access-rules", http.StatusOK)
	c.post("/access-rules/new", url.Values{"name": {"Empty"}, "auth_mode": {"none"}}, http.StatusUnprocessableEntity)
	c.post("/access-rules/new", url.Values{"name": {"Bad"}, "auth_mode": {"none"}, "allow_ips": {"10.0.0.0/33"}}, http.StatusUnprocessableEntity)
	c.post("/access-rules/new", url.Values{"name": {"Nobody"}, "auth_mode": {"user"}}, http.StatusUnprocessableEntity)
	c.post("/access-rules/new", url.Values{"name": {"Team"}, "auth_mode": {"user"}, "groups": {gid}}, http.StatusNoContent)
	c.post("/access-rules/new", url.Values{"name": {"Shared"}, "auth_mode": {"password"}, "password": {"sharedpass1"}, "password_confirm": {"sharedpass1"}}, http.StatusNoContent)
	c.post("/access-rules/new", url.Values{"name": {"Office"}, "auth_mode": {"none"}, "allow_ips": {"10.0.0.0/8, 192.168.1.1"}}, http.StatusNoContent)
	c.post("/access-rules/new", url.Values{"name": {"team"}, "auth_mode": {"none"}, "deny_ips": {"10.0.0.1"}}, http.StatusUnprocessableEntity)
	c.post("/access-rules/new", url.Values{"name": {"Login only"}, "auth_mode": {"user"}, "groups": {gid}, "satisfy": {"login"}, "allow_ips": {"10.0.0.0/8"}}, http.StatusNoContent)
	c.post("/access-rules/new", url.Values{"name": {"No login"}, "auth_mode": {"none"}, "satisfy": {"login"}, "allow_ips": {"10.0.0.0/8"}}, http.StatusNoContent)
	ids := map[string]int64{}
	rules, _ := store.ListAccessRules()
	for _, r := range rules {
		ids[r.Name] = r.ID
	}
	if office, _ := store.GetAccessRule(ids["Office"]); office.AllowIPs != "10.0.0.0/8\n192.168.1.1" {
		t.Fatalf("office allow list: %q", office.AllowIPs)
	}
	if lo, _ := store.GetAccessRule(ids["Login only"]); lo.Satisfy != models.SatisfyLogin || lo.AllowIPs != "" {
		t.Fatalf("login only: %+v", lo)
	}
	if nl, _ := store.GetAccessRule(ids["No login"]); nl.Satisfy != models.SatisfyAll || nl.AllowIPs != "10.0.0.0/8" {
		t.Fatalf("rule without login must keep its allow list: %+v", nl)
	}
	if body := c.get("/access-rules/"+strconv.FormatInt(ids["Login only"], 10)+"/form", http.StatusOK); !strings.Contains(body, `value="login" checked`) {
		t.Fatal("login only not selected in the form")
	}

	// Keeping the password: an empty field leaves the hash alone.
	shared, _ := store.GetAccessRule(ids["Shared"])
	c.post("/access-rules/"+strconv.FormatInt(shared.ID, 10), url.Values{"name": {"Shared"}, "auth_mode": {"password"}}, http.StatusNoContent)
	if again, _ := store.GetAccessRule(shared.ID); again.PasswordHash != shared.PasswordHash {
		t.Fatal("password hash changed without a new password")
	}

	// A rule used by a host cannot be deleted; the host shows up in the config.
	host := models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	host.AccessRuleIDs = []int64{ids["Team"]}
	if err := store.SaveProxyHost(&host); err != nil {
		t.Fatal(err)
	}
	c.post("/access-rules/"+strconv.FormatInt(ids["Team"], 10)+"/delete", url.Values{}, http.StatusSeeOther)
	if _, err := store.GetAccessRule(ids["Team"]); err != nil {
		t.Fatal("rule in use was deleted")
	}
	if body := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(body, `data-tag="access"`) || !strings.Contains(body, `data-filter-tag="access"`) {
		t.Fatal("access tag or filter missing on the host list")
	}
	if body := c.get("/hosts/proxy/"+strconv.FormatInt(host.ID, 10)+"/form", http.StatusOK); !strings.Contains(body, `name="access_rules" value="`+strconv.FormatInt(ids["Team"], 10)+`" checked`) {
		t.Fatal("access tab does not show the linked rule")
	}

	hid := strconv.FormatInt(host.ID, 10)
	if body := c.get("/hosts/proxy/bulk/links?ids="+hid, http.StatusOK); !strings.Contains(body, `name="access_rules"`) {
		t.Fatal("access tab missing in the bulk links form")
	}
	c.get("/hosts/proxy", http.StatusOK)
	c.post("/hosts/proxy/bulk/links", url.Values{"ids": {hid}, "mode": {"add"}, "access_rules": {strconv.FormatInt(ids["Office"], 10)}}, http.StatusNoContent)
	if ph, _ := store.GetProxyHost(host.ID); !ph.HasAccessRule(ids["Office"]) || !ph.HasAccessRule(ids["Team"]) {
		t.Fatalf("bulk add: %+v", ph.HostLinks)
	}
	ac := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
	team := ids["Team"]

	// Verify without a session sends GET requests to the login page.
	if resp := ac.verify(team, "GET"); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != access.Prefix+"/login?rd=%2Fapp%3Fx%3D1" {
		t.Fatalf("verify: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp := ac.verify(team, "POST"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("verify POST: %d", resp.StatusCode)
	}
	if resp := ac.verify(ids["Office"], "GET"); resp.StatusCode != http.StatusOK {
		t.Fatalf("rule without login: %d", resp.StatusCode)
	}
	if resp := ac.verify(9999, "GET"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unknown rule: %d", resp.StatusCode)
	}
	if resp, _ := ac.do("GET", access.Prefix+"/login", nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("login page without rule header: %d", resp.StatusCode)
	}

	// CSRF is enforced on the login form.
	if resp, _ := ac.do("POST", access.Prefix+"/login", ruleHeader(team), url.Values{"username": {"bob@example.com"}, "password": {"bobpassword1"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("login without CSRF: %d", resp.StatusCode)
	}
	if resp := ac.login(team, "bob@example.com", "wrong-password", "/"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", resp.StatusCode)
	}
	if resp := ac.login(team, "admin@example.com", "changeme1234", "/"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("user outside the rule: %d", resp.StatusCode)
	}
	resp := ac.login(team, "bob@example.com", "bobpassword1", "/app?x=1")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/app?x=1" || ac.cookies[access.CookieName] == "" {
		t.Fatalf("login: %d %s %v", resp.StatusCode, resp.Header.Get("Location"), ac.cookies)
	}
	resp = ac.verify(team, "POST")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-CPM-User") != "Bob" || resp.Header.Get("X-CPM-Email") != "bob@example.com" || resp.Header.Get("X-CPM-Groups") != "Team" {
		t.Fatalf("verify with session: %d %v", resp.StatusCode, resp.Header)
	}
	if resp := ac.verify(ids["Shared"], "GET"); resp.StatusCode != http.StatusFound {
		t.Fatalf("session of another rule passed: %d", resp.StatusCode)
	}
	if err := store.SetUserGroups(bob.ID, nil); err != nil {
		t.Fatal(err)
	}
	if resp := ac.verify(team, "GET"); resp.StatusCode != http.StatusFound {
		t.Fatalf("user removed from the group still passes: %d", resp.StatusCode)
	}

	// Only local paths outside the prefix are used to return to.
	var pc *accessClient
	for rd, want := range map[string]string{"//evil.example.com/x": "/", "https://evil.example.com": "/", access.Prefix + "/logout": "/", "/docs?a=b": "/docs?a=b"} {
		pc = &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
		if resp := pc.login(ids["Shared"], "", "sharedpass1", rd); resp.Header.Get("Location") != want {
			t.Errorf("rd %q: Location %q, want %q", rd, resp.Header.Get("Location"), want)
		}
	}
	if resp, _ := pc.do("GET", access.Prefix+"/login?rd=/x", ruleHeader(ids["Shared"]), nil); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/x" {
		t.Fatalf("login page with a session: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp = pc.verify(ids["Shared"], "GET")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-CPM-User") != "" {
		t.Fatalf("password session: %d %v", resp.StatusCode, resp.Header)
	}
	// Changing the shared password ends existing sessions.
	c.post("/access-rules/"+strconv.FormatInt(ids["Shared"], 10), url.Values{"name": {"Shared"}, "auth_mode": {"password"}, "password": {"newshared1"}, "password_confirm": {"newshared1"}}, http.StatusNoContent)
	if resp := pc.verify(ids["Shared"], "GET"); resp.StatusCode != http.StatusFound {
		t.Fatalf("session survived a password change: %d", resp.StatusCode)
	}
	if resp, _ := pc.do("GET", access.Prefix+"/logout", ruleHeader(ids["Shared"]), nil); resp.StatusCode != http.StatusSeeOther || pc.cookies[access.CookieName] != "" {
		t.Fatalf("logout: %d %v", resp.StatusCode, pc.cookies)
	}

	// Too many failures block the address, even with the right password.
	rc := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
	for range 10 {
		rc.login(ids["Shared"], "", "nope-nope", "/")
	}
	if resp := rc.login(ids["Shared"], "", "newshared1", "/"); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate limit: %d", resp.StatusCode)
	}

	// Guessing one account from ever new addresses is blocked as well.
	for i := range 20 {
		(&accessClient{t: t, base: srv.URL, cookies: map[string]string{}}).loginFrom("203.0.113."+strconv.Itoa(i+1), team, "BOB@example.com", "nope-nope", "/")
	}
	if resp := (&accessClient{t: t, base: srv.URL, cookies: map[string]string{}}).login(team, "bob@example.com", "bobpassword1", "/"); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("account limit: %d", resp.StatusCode)
	}

	// The CPM login page has the same limit per address; the failed login of
	// Bob above already counts.
	lcJar, _ := cookiejar.New(nil)
	lc := &client{t: t, base: srv.URL, http: &http.Client{Jar: lcJar, CheckRedirect: noFollow}}
	lc.get("/login", http.StatusOK)
	for i := range 9 {
		lc.post("/login", url.Values{"email": {"guess" + strconv.Itoa(i) + "@example.com"}, "password": {"nope-nope"}}, http.StatusUnauthorized)
	}
	lc.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}}, http.StatusTooManyRequests)

	// The limits and the exempt addresses are set on Settings > Login protection.
	c.get("/global/login", http.StatusOK)
	c.post("/global", url.Values{"section": {"general"}, "caddy_admin_url": {caddySrv.URL}, "access_address": {"127.0.0.1:8080"}}, http.StatusSeeOther)
	login := func(form url.Values, status int) {
		form.Set("section", "login")
		c.post("/global", form, status)
	}
	for k, v := range map[string]string{"login_window": "0", "login_max_client": "abc", "login_max_account": "1001", "login_exempt": "10.0.0.0/33"} {
		login(url.Values{k: {v}}, http.StatusUnprocessableEntity)
	}
	login(url.Values{"login_max_client": {"2"}, "login_max_account": {""}, "login_window": {"30"}, "login_exempt": {"198.51.100.7, 127.0.0.1"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.LoginMaxClient != 2 || st.LoginMaxAccount != 0 || st.LoginWindow != 30 || st.LoginExempt != "198.51.100.7\n127.0.0.1" {
		t.Fatalf("login settings: %+v", st)
	}
	if st, _ := store.GetSettings(); st.AccessAddress != "127.0.0.1:8080" || st.CaddyAdminURL != caddySrv.URL {
		t.Fatalf("saving login protection changed the general settings: %+v", st)
	}
	if body := c.get("/global/login", http.StatusOK); !strings.Contains(body, `name="login_max_client" min="1" max="1000" step="1"`) || !strings.Contains(body, "198.51.100.7\n127.0.0.1</textarea>") {
		t.Fatal("login settings missing on the login protection page")
	}
	// The blocked address is exempt now, so the right password works again.
	lc.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}}, http.StatusSeeOther)
	// A forwarded address only counts against the new limit of 2...
	for range 2 {
		(&accessClient{t: t, base: srv.URL, cookies: map[string]string{}}).loginFrom("203.0.113.99", ids["Shared"], "", "nope-nope", "/")
	}
	if resp := (&accessClient{t: t, base: srv.URL, cookies: map[string]string{}}).loginFrom("203.0.113.99", ids["Shared"], "", "newshared1", "/"); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("configured limit: %d", resp.StatusCode)
	}
	// ...and an exempt one is never blocked.
	for range 5 {
		(&accessClient{t: t, base: srv.URL, cookies: map[string]string{}}).loginFrom("198.51.100.7", ids["Shared"], "", "nope-nope", "/")
	}
	if resp := (&accessClient{t: t, base: srv.URL, cookies: map[string]string{}}).loginFrom("198.51.100.7", ids["Shared"], "", "newshared1", "/"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("exempt address: %d", resp.StatusCode)
	}

	// The session length and "remember me" are set on Settings > Login
	// protection, and each host can deviate from them.
	login(url.Values{"access_session_hours": {"5"}}, http.StatusUnprocessableEntity)
	login(url.Values{"access_session_hours": {"8"}}, http.StatusSeeOther)
	if st, _ := store.GetSettings(); st.AccessSessionHours != 8 || st.AccessRemember {
		t.Fatalf("session settings: %+v", st)
	}
	if body := c.get("/global/login", http.StatusOK); !strings.Contains(body, `<option value="8" selected>8 hours</option>`) {
		t.Fatal("session length missing on the login protection page")
	}
	ph, _ := store.GetProxyHost(host.ID)
	ph.AccessRuleIDs = []int64{ids["Shared"]}
	ph.SessionHours, ph.SessionRemember = 3, models.RememberOn
	if err := store.SaveProxyHost(&ph); err != nil {
		t.Fatal(err)
	}
	if body := c.get("/hosts/proxy/"+hid+"/form", http.StatusOK); !strings.Contains(body, `<option value="3" selected>3 hours</option>`) ||
		!strings.Contains(body, `<option value="0">Default (8 hours)</option>`) || !strings.Contains(body, `<option value="on" selected>On</option>`) {
		t.Fatal("session override missing on the access tab")
	}
	hostHeader := func() http.Header {
		h := ruleHeader(ids["Shared"])
		h.Set(access.HostHeader, access.HostRef(models.HostProxy, host.ID))
		return h
	}
	sc := &accessClient{t: t, base: srv.URL, cookies: map[string]string{}}
	if _, body := sc.do("GET", access.Prefix+"/login", ruleHeader(ids["Shared"]), nil); strings.Contains(body, `name="remember"`) {
		t.Fatal("remember me offered while switched off")
	}
	_, body = sc.do("GET", access.Prefix+"/login", hostHeader(), nil)
	m := accessCSRFRe.FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, `name="remember"`) {
		t.Fatalf("remember me missing on the login page of the host:\n%s", body)
	}
	resp, _ = sc.do("POST", access.Prefix+"/login", hostHeader(), url.Values{"csrf_token": {m[1]}, "password": {"newshared1"}, "rd": {"/"}, "remember": {"on"}})
	var expires time.Time
	for _, ck := range resp.Cookies() {
		if ck.Name == access.CookieName {
			expires = ck.Expires
		}
	}
	if left := time.Until(expires); left < 29*24*time.Hour || left > 31*24*time.Hour {
		t.Fatalf("remembered session expires in %v", left)
	}
	verifyHost := func(ref string) int {
		resp, _ := sc.do("GET", access.Prefix+"/verify?rule="+strconv.FormatInt(ids["Shared"], 10)+"&host="+ref, nil, nil)
		return resp.StatusCode
	}
	if got := verifyHost(access.HostRef(models.HostProxy, host.ID)); got != http.StatusOK {
		t.Fatalf("remembered session on its host: %d", got)
	}
	ph.SessionRemember = models.RememberOff
	if err := store.SaveProxyHost(&ph); err != nil {
		t.Fatal(err)
	}
	if got := verifyHost(access.HostRef(models.HostProxy, host.ID)); got != http.StatusOK {
		t.Fatalf("fresh session within 3 hours: %d", got)
	}

	// The CPM login page follows the same settings.
	anonJar, _ := cookiejar.New(nil)
	anon := &client{t: t, base: srv.URL, http: &http.Client{Jar: anonJar, CheckRedirect: noFollow}}
	if strings.Contains(anon.get("/login", http.StatusOK), `name="remember"`) {
		t.Fatal("remember me offered on the CPM login page while switched off")
	}
	login(url.Values{"access_session_hours": {"8"}, "access_remember": {"on"}}, http.StatusSeeOther)
	if !strings.Contains(anon.get("/login", http.StatusOK), `name="remember"`) {
		t.Fatal("remember me missing on the CPM login page")
	}
	anon.post("/login", url.Values{"email": {"admin@example.com"}, "password": {"changeme1234"}, "remember": {"on"}}, http.StatusSeeOther)
	anon.get("/global/login", http.StatusOK)

	// The access pages bring their own assets and never touch the CPM session.
	if resp, _ := ac.do("GET", access.Prefix+"/static/app.css", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("static: %d", resp.StatusCode)
	}
}
