package web

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	netmail "net/mail"
	"strings"
	"time"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// Values of passwordPageData.Mode.
const (
	pwModeForgot  = "forgot"
	pwModeSent    = "sent"
	pwModeReset   = "reset"
	pwModeDone    = "done"
	pwModeInvalid = "invalid"
	pwModeChange  = "change"
	pwModeChanged = "changed"
)

// passwordPageData is the "forgot password" page and the page that sets a
// password from a link in a mail or an invitation.
type passwordPageData struct {
	Mode  string
	Email string
	Token string
	// Invite tells that the link is an invitation rather than a reset.
	Invite bool
	Error  string
	// TurnstileSiteKey shows the Turnstile widget when not empty.
	TurnstileSiteKey string
	Policy           auth.Policy
	// LoginURL is where the user logs in afterwards; empty hides the link.
	LoginURL string
	// Host is the protected domain, on the pages of protected hosts.
	Host string
	// Prefix is the path the forms post to.
	Prefix string
}

// passwordFlow holds what differs between the pages of CPM itself and those
// of protected hosts.
type passwordFlow struct {
	render func(w http.ResponseWriter, r *http.Request, status int, d passwordPageData)
	// resetURL returns the reset link without the token.
	resetURL func(r *http.Request, st models.Settings) string
	loginURL string
	// limitPage names the failed-login counters of the forgot form.
	limitPage string
	// hideLogin hides the login link after a reset: links are only for users
	// who are not administrators, and those cannot log in to CPM.
	hideLogin bool
}

func (s *Server) cpmFlow() passwordFlow {
	return passwordFlow{
		render: func(w http.ResponseWriter, r *http.Request, status int, d passwordPageData) {
			d.Prefix = "/password"
			s.barePage(w, r, status, "password", s.T(r, passwordTitle(d)), d)
		},
		resetURL:  func(r *http.Request, st models.Settings) string { return linkBase(r, st) + "/password/reset?token=" },
		loginURL:  "/login",
		limitPage: "forgot",
		hideLogin: true,
	}
}

func (s *Server) accessFlow() passwordFlow {
	return passwordFlow{
		render: func(w http.ResponseWriter, r *http.Request, status int, d passwordPageData) {
			d.Host, d.Prefix = r.Host, access.Prefix
			w.Header().Set("Cache-Control", "no-store")
			s.r.execute(w, status, s.lang(r), "access_password", "access_password", &PageData{
				Title: s.T(r, passwordTitle(d)),
				CSRF:  accessCSRF(w, r),
				D:     d,
			})
		},
		resetURL: func(r *http.Request, _ models.Settings) string {
			return requestBase(r) + access.Prefix + "/reset?token="
		},
		loginURL:  "/",
		limitPage: "forgot-access",
	}
}

func passwordTitle(d passwordPageData) string {
	switch {
	case d.Mode == pwModeForgot || d.Mode == pwModeSent:
		return "password.forgot_title"
	case d.Mode == pwModeChange || d.Mode == pwModeChanged:
		return "profile.password_title"
	case d.Invite:
		return "password.invite_title"
	default:
		return "password.reset_title"
	}
}

// ---- forgot password ----

func (s *Server) showForgot(w http.ResponseWriter, r *http.Request, f passwordFlow) {
	f.render(w, r, http.StatusOK, passwordPageData{Mode: pwModeForgot, LoginURL: f.loginURL, TurnstileSiteKey: s.turnstileSiteKey(r)})
}

// handleForgot mails a reset link when the address belongs to a user who is
// not an administrator. The answer is the same either way, so the form does
// not tell which addresses have an account.
func (s *Server) handleForgot(w http.ResponseWriter, r *http.Request, f passwordFlow) {
	email := strings.TrimSpace(r.PostFormValue("email"))
	d := passwordPageData{Mode: pwModeForgot, Email: email, LoginURL: f.loginURL, TurnstileSiteKey: s.turnstileSiteKey(r)}
	// Every request counts, which limits the mails one visitor can trigger.
	attempt, st := s.loginAttempt(r, f.limitPage, "forgot|"+strings.ToLower(email))
	if !s.access.Begin(attempt) {
		d.Error = s.T(r, "login.err.blocked")
		f.render(w, r, http.StatusTooManyRequests, d)
		return
	}
	if err := s.checkTurnstile(r, st, attempt); err != nil {
		status, key := turnstileStatus(err, "login.")
		if status != http.StatusUnauthorized {
			s.access.Release(attempt)
		}
		d.Error = s.T(r, key)
		f.render(w, r, status, d)
		return
	}
	if _, err := netmail.ParseAddress(email); err == nil {
		s.requestReset(r, st, email, f.resetURL(r, st))
	}
	d.Mode = pwModeSent
	f.render(w, r, http.StatusOK, d)
}

// requestReset mails a reset link to the user with this address, unless
// there is none or it is an administrator. The mail is sent in the
// background, so the response time does not tell either.
func (s *Server) requestReset(r *http.Request, st models.Settings, email, resetURL string) {
	u, err := s.store.GetUserByEmail(email)
	if err != nil || u.IsAdmin {
		log.Printf("password: no reset mail for %q from %s", email, access.ClientIP(r))
		return
	}
	token, err := s.store.CreatePasswordToken(u.ID, models.TokenReset, models.ResetTokenTTL)
	if err != nil {
		log.Printf("password: reset token for %s: %v", u.Email, err)
		return
	}
	lang := i18n.Resolve(u.Language, r.Header.Get("Accept-Language"))
	site := siteName(resetURL)
	subject := i18n.T(lang, "reset.subject", site)
	body := strings.Join([]string{
		i18n.T(lang, "invite.greeting", u.DisplayName()),
		i18n.T(lang, "reset.intro", site, u.Email),
		i18n.T(lang, "reset.link", resetURL+token, int(models.ResetTokenTTL.Minutes())),
		i18n.T(lang, "reset.ignore"),
	}, "\n\n")
	log.Printf("password: reset requested for %s from %s", u.Email, access.ClientIP(r))
	go s.deliver(st, u.Email, subject, body)
}

// ---- set a password from a link ----

// passwordToken returns the token of a link and its user, refusing links of
// administrators: an invitation made before a promotion stops working too.
func (s *Server) passwordToken(raw string) (models.PasswordToken, models.User, bool) {
	tok, err := s.store.LookupPasswordToken(raw)
	if err != nil {
		return tok, models.User{}, false
	}
	u, err := s.store.GetUser(tok.UserID)
	if err != nil || u.IsAdmin {
		return tok, u, false
	}
	return tok, u, true
}

func (s *Server) showReset(w http.ResponseWriter, r *http.Request, f passwordFlow) {
	d := passwordPageData{Mode: pwModeReset, Token: r.URL.Query().Get("token"), LoginURL: f.loginURL, Policy: s.passwordPolicy()}
	tok, u, ok := s.passwordToken(d.Token)
	if !ok {
		d.Mode, d.Token = pwModeInvalid, ""
		f.render(w, r, http.StatusNotFound, d)
		return
	}
	d.Invite, d.Email = tok.Purpose == models.TokenInvite, u.Email
	f.render(w, r, http.StatusOK, d)
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request, f passwordFlow) {
	d := passwordPageData{Mode: pwModeReset, Token: r.PostFormValue("token"), LoginURL: f.loginURL, Policy: s.passwordPolicy()}
	tok, u, ok := s.passwordToken(d.Token)
	if !ok {
		d.Mode, d.Token = pwModeInvalid, ""
		f.render(w, r, http.StatusNotFound, d)
		return
	}
	d.Invite, d.Email = tok.Purpose == models.TokenInvite, u.Email
	hash, err := newPasswordHash(r.PostFormValue("password"), r.PostFormValue("password_confirm"), d.Policy)
	if err == nil {
		err = s.store.InTx(func(tx *models.Store) error {
			// The link may have been used or withdrawn in the meantime.
			if _, err := tx.LookupPasswordToken(d.Token); err != nil {
				return err
			}
			return tx.SetUserPassword(u.ID, hash)
		})
	}
	if err != nil {
		d.Error = s.errText(r, err)
		f.render(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	log.Printf("password: %s set a new password through a %s link from %s", u.Email, tok.Purpose, access.ClientIP(r))
	d.Mode, d.Token = pwModeDone, ""
	if f.hideLogin {
		d.LoginURL = ""
	}
	f.render(w, r, http.StatusOK, d)
}

// ---- CPM pages ----

func (s *Server) resetActive() bool {
	st, err := s.store.GetSettings()
	return err == nil && st.PasswordResetActive()
}

// cpmResetActive is resetActive for the CPM login itself.
func (s *Server) cpmResetActive() bool {
	st, err := s.store.GetSettings()
	return err == nil && st.CPMPasswordResetActive()
}

func (s *Server) forgotForm(w http.ResponseWriter, r *http.Request) {
	if !s.cpmResetActive() {
		http.NotFound(w, r)
		return
	}
	s.showForgot(w, r, s.cpmFlow())
}

func (s *Server) forgot(w http.ResponseWriter, r *http.Request) {
	if !s.cpmResetActive() {
		http.NotFound(w, r)
		return
	}
	s.handleForgot(w, r, s.cpmFlow())
}

func (s *Server) resetForm(w http.ResponseWriter, r *http.Request) { s.showReset(w, r, s.cpmFlow()) }
func (s *Server) reset(w http.ResponseWriter, r *http.Request)     { s.handleReset(w, r, s.cpmFlow()) }

// ---- pages of protected hosts ----

// accessForgotAllowed reports whether the login of the protected host from r
// asks for a user and the settings offer "Forgot password?". The reset link
// is built from the Host header, so that must be a domain of the protected
// host; else anyone who reaches CPM directly could mail links to their own
// site.
func (s *Server) accessForgotAllowed(r *http.Request) bool {
	rule, ok := s.accessRule(r)
	if !ok || rule.AuthMode != models.AuthUser || !s.resetActive() {
		return false
	}
	kind, id, ok := access.ParseHostRef(r.Header.Get(access.HostHeader))
	return ok && s.store.HostServes(kind, id, r.Host)
}

// accessCSRFValid checks the CSRF token of a form posted on a protected host.
func accessCSRFValid(r *http.Request) bool {
	c, err := r.Cookie(accessCSRFCookie)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.PostFormValue("csrf_token"))) == 1
}

func (s *Server) accessForgotForm(w http.ResponseWriter, r *http.Request) {
	if !s.accessForgotAllowed(r) {
		http.NotFound(w, r)
		return
	}
	s.showForgot(w, r, s.accessFlow())
}

func (s *Server) accessForgot(w http.ResponseWriter, r *http.Request) {
	if !s.accessForgotAllowed(r) {
		http.NotFound(w, r)
		return
	}
	if !accessCSRFValid(r) {
		http.Error(w, s.T(r, "error.csrf"), http.StatusForbidden)
		return
	}
	s.handleForgot(w, r, s.accessFlow())
}

func (s *Server) accessResetForm(w http.ResponseWriter, r *http.Request) {
	s.showReset(w, r, s.accessFlow())
}

func (s *Server) accessReset(w http.ResponseWriter, r *http.Request) {
	if !accessCSRFValid(r) {
		http.Error(w, s.T(r, "error.csrf"), http.StatusForbidden)
		return
	}
	s.handleReset(w, r, s.accessFlow())
}

// ---- change the own password ----

type profilePasswordData struct {
	Policy auth.Policy
	Error  string
}

// passwordChangeAllowed reports whether the logged in user may change the
// own password: administrators always, users when the settings allow it.
func (s *Server) passwordChangeAllowed(u *models.User) bool {
	if u == nil {
		return false
	}
	if u.IsAdmin {
		return true
	}
	st, err := s.store.GetSettings()
	return err == nil && st.PasswordChangeAllowed
}

func (s *Server) profilePasswordForm(w http.ResponseWriter, r *http.Request) {
	if !s.passwordChangeAllowed(auth.UserFrom(r.Context())) {
		http.Error(w, s.T(r, "error.password_change_off"), http.StatusForbidden)
		return
	}
	s.page(w, r, http.StatusOK, "profile_password", s.T(r, "profile.password_title"), "", profilePasswordData{Policy: s.passwordPolicy()})
}

func (s *Server) profilePassword(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	if !s.passwordChangeAllowed(u) {
		http.Error(w, s.T(r, "error.password_change_off"), http.StatusForbidden)
		return
	}
	d := profilePasswordData{Policy: s.passwordPolicy()}
	var err error
	if !auth.CheckPassword(u.PasswordHash, r.PostFormValue("current_password")) {
		err = i18n.Errorf("profile.err.current_password")
	}
	var hash string
	if err == nil {
		hash, err = newPasswordHash(r.PostFormValue("password"), r.PostFormValue("password_confirm"), d.Policy)
	}
	if err == nil {
		err = s.store.InTx(func(tx *models.Store) error { return tx.SetUserPassword(u.ID, hash) })
	}
	if err != nil {
		d.Error = s.errText(r, err)
		s.page(w, r, http.StatusUnprocessableEntity, "profile_password", s.T(r, "profile.password_title"), "", d)
		return
	}
	renewed := *u
	renewed.PasswordHash = hash
	s.auth.RenewSession(w, r, renewed)
	setFlash(w, "success", s.T(r, "flash.password_changed"))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---- change the own password on a protected host ----

// accessPasswordUser returns the user logged in on the protected host of r,
// with the login rule, and whether that user may change the own password.
func (s *Server) accessPasswordUser(r *http.Request) (*models.User, models.AccessRule, bool, bool) {
	rule, ok := s.accessRule(r)
	if !ok || rule.AuthMode != models.AuthUser {
		return nil, rule, false, false
	}
	dur, remember := s.hostSession(r.Header.Get(access.HostHeader))
	ident, ok := s.access.Check(r, s.store, rule, dur, remember)
	if !ok || ident.User == nil {
		return nil, rule, false, false
	}
	return ident.User, rule, true, s.passwordChangeAllowed(ident.User)
}

// accessMe tells the pages of a protected host, such as the gallery and the
// wiki, who is logged in and what the visitor may do.
func (s *Server) accessMe(w http.ResponseWriter, r *http.Request) {
	var d struct {
		Name        string `json:"name,omitempty"`
		PasswordURL string `json:"password_url,omitempty"`
		LogoutURL   string `json:"logout_url,omitempty"`
	}
	if rule, ok := s.accessRule(r); ok {
		dur, remember := s.hostSession(r.Header.Get(access.HostHeader))
		if ident, ok := s.access.Check(r, s.store, rule, dur, remember); ok {
			d.LogoutURL = access.Prefix + "/logout"
			if u := ident.User; u != nil {
				d.Name = u.DisplayName()
				if s.passwordChangeAllowed(u) {
					d.PasswordURL = access.Prefix + "/password"
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d)
}

// accessPasswordStart answers the request when the visitor may not change
// the password and returns the user and rule otherwise.
func (s *Server) accessPasswordStart(w http.ResponseWriter, r *http.Request) (*models.User, models.AccessRule, bool) {
	u, rule, loggedIn, allowed := s.accessPasswordUser(r)
	switch {
	case !loggedIn:
		http.Redirect(w, r, access.Prefix+"/login", http.StatusSeeOther)
	case !allowed:
		http.Error(w, s.T(r, "error.password_change_off"), http.StatusForbidden)
	}
	return u, rule, allowed
}

func (s *Server) accessPasswordForm(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.accessPasswordStart(w, r)
	if !ok {
		return
	}
	s.accessFlow().render(w, r, http.StatusOK, passwordPageData{Mode: pwModeChange, Email: u.Email, LoginURL: "/", Policy: s.passwordPolicy()})
}

// accessPassword changes the password and starts a new session with it, as
// the old session ends with the old password.
func (s *Server) accessPassword(w http.ResponseWriter, r *http.Request) {
	u, rule, ok := s.accessPasswordStart(w, r)
	if !ok {
		return
	}
	if !accessCSRFValid(r) {
		http.Error(w, s.T(r, "error.csrf"), http.StatusForbidden)
		return
	}
	f := s.accessFlow()
	d := passwordPageData{Mode: pwModeChange, Email: u.Email, LoginURL: "/", Policy: s.passwordPolicy()}
	attempt, _ := s.loginAttempt(r, "password-access", access.AccountKey(u.Email))
	if !s.access.Begin(attempt) {
		d.Error = s.T(r, "login.err.blocked")
		f.render(w, r, http.StatusTooManyRequests, d)
		return
	}
	var err error
	if !auth.CheckPassword(u.PasswordHash, r.PostFormValue("current_password")) {
		time.Sleep(loginFailDelay)
		err = i18n.Errorf("profile.err.current_password")
	} else {
		s.access.Release(attempt)
	}
	var hash string
	if err == nil {
		hash, err = newPasswordHash(r.PostFormValue("password"), r.PostFormValue("password_confirm"), d.Policy)
	}
	if err == nil {
		err = s.store.InTx(func(tx *models.Store) error { return tx.SetUserPassword(u.ID, hash) })
	}
	if err != nil {
		d.Error = s.errText(r, err)
		f.render(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	s.access.Succeed(attempt)
	log.Printf("password: %s changed the password on %s from %s", u.Email, r.Host, access.ClientIP(r))
	remember := false
	if c, err := r.Cookie(access.CookieName); err == nil {
		if old, ok := s.access.Decode(c.Value); ok {
			remember = old.Remember
		}
	}
	renewed := *u
	renewed.PasswordHash = hash
	s.setAccessSession(w, r, s.access.NewSession(rule, u.ID, renewed.SessionKey(), remember))
	d.Mode = pwModeChanged
	f.render(w, r, http.StatusOK, d)
}
