package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/models"
)

const accessCSRFCookie = "cpm_access_csrf"

// loginFailDelay slows down guessing on top of the rate limiter.
var loginFailDelay = 500 * time.Millisecond

type accessLoginData struct {
	Host         string
	RuleName     string
	PasswordOnly bool
	Username     string
	Back         string
	Error        string
	// TurnstileSiteKey shows the Turnstile widget when not empty.
	TurnstileSiteKey string
	// Remember shows the "remember me" checkbox.
	Remember bool
	// Forgot shows the "Forgot password?" link.
	Forgot bool
}

// hostSession returns the session length of the protected host named by ref
// (see access.HostRef) and whether its login page offers "remember me". An
// unknown host, such as from a config generated before hosts were named,
// gets the global settings.
func (s *Server) hostSession(ref string) (time.Duration, bool) {
	if kind, id, ok := access.ParseHostRef(ref); ok && (kind == models.HostProxy || kind == models.HostRedirect || kind == models.HostFile) {
		if dur, remember, err := s.store.HostAccessSession(kind, id); err == nil {
			return dur, remember
		}
	}
	st, err := s.store.GetSettings()
	if err != nil {
		return time.Duration(models.SessionHoursDefault) * time.Hour, false
	}
	return st.AccessSession()
}

// accessRoutes serves the pages below access.Prefix. Caddy proxies them on
// every protected domain, so they use their own CSRF cookie and never the
// session of the CPM UI.
func (s *Server) accessRoutes(staticFS fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET "+access.Prefix+"/static/", http.StripPrefix(access.Prefix+"/static/", cacheControl(http.FileServerFS(staticFS))))
	mux.HandleFunc("GET "+access.Prefix+"/verify", s.accessVerify)
	mux.HandleFunc("GET "+access.Prefix+"/login", s.accessLoginForm)
	mux.HandleFunc("POST "+access.Prefix+"/login", s.accessLogin)
	mux.HandleFunc(access.Prefix+"/logout", s.accessLogout)
	mux.HandleFunc("GET "+access.Prefix+"/forgot", s.accessForgotForm)
	mux.HandleFunc("POST "+access.Prefix+"/forgot", s.accessForgot)
	mux.HandleFunc("GET "+access.Prefix+"/reset", s.accessResetForm)
	mux.HandleFunc("POST "+access.Prefix+"/reset", s.accessReset)
	mux.HandleFunc("GET "+access.Prefix+"/me", s.accessMe)
	mux.HandleFunc("GET "+access.Prefix+"/password", s.accessPasswordForm)
	mux.HandleFunc("POST "+access.Prefix+"/password", s.accessPassword)
	return securityHeaders(mux)
}

// accessBack is the local path to return to after logging in.
func accessBack(p string) string {
	p = localPath(p, "/")
	if strings.HasPrefix(p, access.Prefix+"/") {
		return "/"
	}
	return p
}

// accessVerify answers the forward_auth check of Caddy: 200 lets the request
// pass, anything else is returned to the visitor.
func (s *Server) accessVerify(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("rule"), 10, 64)
	rule, err := s.store.GetAccessRule(id)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	if !rule.HasLogin() {
		w.WriteHeader(http.StatusOK)
		return
	}
	dur, remember := s.hostSession(r.URL.Query().Get("host"))
	if ident, ok := s.access.Check(r, s.store, rule, dur, remember); ok {
		if u := ident.User; u != nil {
			w.Header().Set("X-CPM-User", u.DisplayName())
			w.Header().Set("X-CPM-Email", u.Email)
			if len(ident.Groups) > 0 {
				w.Header().Set("X-CPM-Groups", strings.Join(ident.Groups, ", "))
			}
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Header.Get("X-Forwarded-Method") != "" && r.Header.Get("X-Forwarded-Method") != http.MethodGet && r.Header.Get("X-Forwarded-Method") != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	back := accessBack(r.Header.Get("X-Forwarded-Uri"))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, access.Prefix+"/login?rd="+url.QueryEscape(back), http.StatusFound)
}

// accessRule returns the login rule Caddy named in the request.
func (s *Server) accessRule(r *http.Request) (models.AccessRule, bool) {
	id, err := strconv.ParseInt(r.Header.Get(access.RuleHeader), 10, 64)
	if err != nil {
		return models.AccessRule{}, false
	}
	rule, err := s.store.GetAccessRule(id)
	return rule, err == nil && rule.HasLogin()
}

func accessCSRF(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(accessCSRFCookie); err == nil && len(c.Value) == 64 {
		return c.Value
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)
	http.SetCookie(w, &http.Cookie{
		Name: accessCSRFCookie, Value: token, Path: access.Prefix + "/", HttpOnly: true,
		Secure: secureRequest(r), SameSite: http.SameSiteStrictMode,
	})
	return token
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) renderAccessLogin(w http.ResponseWriter, r *http.Request, status int, rule models.AccessRule, d accessLoginData) {
	d.Host = r.Host
	d.RuleName = rule.Name
	d.PasswordOnly = rule.AuthMode == models.AuthPassword
	d.TurnstileSiteKey = s.turnstileSiteKey(r)
	_, d.Remember = s.hostSession(r.Header.Get(access.HostHeader))
	d.Forgot = s.accessForgotAllowed(r)
	w.Header().Set("Cache-Control", "no-store")
	s.r.execute(w, status, s.lang(r), "access_login", "access_login", &PageData{
		Title: s.T(r, "access.login.title"),
		CSRF:  accessCSRF(w, r),
		D:     d,
	})
}

func (s *Server) accessLoginForm(w http.ResponseWriter, r *http.Request) {
	rule, ok := s.accessRule(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	back := accessBack(r.URL.Query().Get("rd"))
	dur, remember := s.hostSession(r.Header.Get(access.HostHeader))
	if _, ok := s.access.Check(r, s.store, rule, dur, remember); ok {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	s.renderAccessLogin(w, r, http.StatusOK, rule, accessLoginData{Back: back})
}

func (s *Server) accessLogin(w http.ResponseWriter, r *http.Request) {
	rule, ok := s.accessRule(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	c, err := r.Cookie(accessCSRFCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.PostFormValue("csrf_token"))) != 1 {
		http.Error(w, s.T(r, "error.csrf"), http.StatusForbidden)
		return
	}
	d := accessLoginData{Back: accessBack(r.PostFormValue("rd")), Username: strings.TrimSpace(r.PostFormValue("username"))}
	ip := access.ClientIP(r)
	id := strconv.FormatInt(rule.ID, 10)
	account := "rule|" + id
	if rule.AuthMode == models.AuthUser {
		account = access.AccountKey(d.Username)
	}
	attempt, st := s.loginAttempt(r, "rule|"+id, account)
	if !s.access.Begin(attempt) {
		d.Error = s.T(r, "access.login.err.blocked")
		s.renderAccessLogin(w, r, http.StatusTooManyRequests, rule, d)
		return
	}
	if err := s.checkTurnstile(r, st, attempt); err != nil {
		status, key := turnstileStatus(err, "access.login.")
		if status == http.StatusUnauthorized {
			log.Printf("access: failed Turnstile check for rule %q on %s from %s", rule.Name, r.Host, ip)
		} else {
			s.access.Release(attempt)
		}
		d.Error = s.T(r, key)
		s.renderAccessLogin(w, r, status, rule, d)
		return
	}

	password := r.PostFormValue("password")
	var userID int64
	var key string // session key; empty after a failed login
	reason := "wrong password"
	switch rule.AuthMode {
	case models.AuthPassword:
		if auth.CheckPassword(rule.PasswordHash, password) {
			key = rule.PasswordHash
		}
	case models.AuthUser:
		// Checked for unknown accounts too: the response time must not tell.
		u, err := s.store.GetUserByEmail(d.Username)
		valid := auth.CheckPassword(u.PasswordHash, password)
		switch {
		case err != nil:
			reason = fmt.Sprintf("unknown account %q", d.Username)
		case !valid:
			reason = fmt.Sprintf("wrong password for %q", d.Username)
		default:
			if groups, err := s.store.GetUserGroupIDs(u.ID); err != nil {
				reason = fmt.Sprintf("groups of %q: %v", d.Username, err)
			} else if !rule.AllowsUser(u, groups) {
				reason = fmt.Sprintf("%q not allowed by the rule", d.Username)
			} else {
				userID, key = u.ID, u.SessionKey()
			}
		}
	}
	if key == "" {
		log.Printf("access: failed login for rule %q on %s from %s: %s", rule.Name, r.Host, ip, reason)
		time.Sleep(loginFailDelay)
		d.Error = s.T(r, "access.login.err.invalid")
		if rule.AuthMode == models.AuthPassword {
			d.Error = s.T(r, "access.login.err.password")
		}
		s.renderAccessLogin(w, r, http.StatusUnauthorized, rule, d)
		return
	}
	s.access.Succeed(attempt)
	s.setAccessSession(w, r, s.access.NewSession(rule, userID, key, r.PostFormValue("remember") == "on"))
	http.Redirect(w, r, d.Back, http.StatusSeeOther)
}

// setAccessSession sets the session cookie of the protected host of r.
func (s *Server) setAccessSession(w http.ResponseWriter, r *http.Request, sess access.Session) {
	dur, allowRemember := s.hostSession(r.Header.Get(access.HostHeader))
	sess.Remember = sess.Remember && allowRemember
	http.SetCookie(w, &http.Cookie{
		Name:     access.CookieName,
		Value:    s.access.Encode(sess),
		Path:     "/",
		Expires:  sess.Expires(dur, allowRemember),
		HttpOnly: true,
		Secure:   secureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// loginAttempt applies the login protection of the settings and names the
// counters of a login from r on page. It also returns the settings.
func (s *Server) loginAttempt(r *http.Request, page, account string) (access.Attempt, models.Settings) {
	st, err := s.store.GetSettings()
	if err == nil {
		perClient, perAccount, window := st.LoginLimits()
		s.access.SetLimits(access.Limits{PerClient: perClient, PerAccount: perAccount, Window: window, Exempt: strings.Fields(st.LoginExempt)})
	}
	return s.access.NewAttempt(r, page, account), st
}

// accessLogout ends the session. It is a plain link, so another site could load
// it unseen; browsers mark that as cross-site without a click of the user.
func (s *Server) accessLogout(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Header.Get("Sec-Fetch-User") != "?1" {
		http.Error(w, s.T(r, "error.csrf"), http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: access.CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secureRequest(r)})
	http.Redirect(w, r, access.Prefix+"/login", http.StatusSeeOther)
}
