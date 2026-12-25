package web

import (
	"errors"
	"log"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type authFormData struct {
	Name     string
	Email    string
	Language string
	Error    string
	// TurnstileSiteKey shows the Turnstile widget when not empty.
	TurnstileSiteKey string
	// Remember shows the "remember me" checkbox.
	Remember bool
	// Forgot shows the "Forgot password?" link.
	Forgot bool
}

// loginFormData is the login form with the options of the settings.
func (s *Server) loginFormData(r *http.Request, email, errText string) authFormData {
	d := authFormData{Email: email, Error: errText, TurnstileSiteKey: s.turnstileSiteKey(r), Remember: s.auth.RememberOffered()}
	if st, err := s.store.GetSettings(); err == nil {
		d.Forgot = st.CPMPasswordResetActive()
	}
	return d
}

// formLanguage reads a posted language code; unsupported values mean "follow the browser".
func formLanguage(r *http.Request) string {
	if l := r.PostFormValue("language"); i18n.Supported(l) {
		return l
	}
	return ""
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	if n, _ := s.store.CountUsers(); n == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	s.barePage(w, r, http.StatusOK, "login", s.T(r, "login.title"), s.loginFormData(r, "", ""))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	email := strings.TrimSpace(r.PostFormValue("email"))
	ip := access.ClientIP(r)
	attempt, st := s.loginAttempt(r, "cpm", access.AccountKey(email))
	fail := func(status int, key string) {
		s.barePage(w, r, status, "login", s.T(r, "login.title"), s.loginFormData(r, email, s.T(r, key)))
	}
	if !s.access.Begin(attempt) {
		fail(http.StatusTooManyRequests, "login.err.blocked")
		return
	}
	if err := s.checkTurnstile(r, st, attempt); err != nil {
		status, key := turnstileStatus(err, "login.")
		if status == http.StatusUnauthorized {
			log.Printf("login: failed Turnstile check for %q from %s", email, ip)
		} else {
			s.access.Release(attempt)
		}
		fail(status, key)
		return
	}
	// The password is checked for unknown accounts too, so the response time
	// does not tell which accounts exist.
	u, err := s.store.GetUserByEmail(email)
	if ok := auth.CheckPassword(u.PasswordHash, r.PostFormValue("password")); err != nil || !ok {
		log.Printf("login: failed login for %q from %s", email, ip)
		time.Sleep(loginFailDelay)
		fail(http.StatusUnauthorized, "login.err.invalid")
		return
	}
	// Only told after the right password, so it does not reveal accounts. It
	// is no failed login, but does not reset the counters either: a user could
	// otherwise keep guessing the password of an administrator.
	if !u.IsAdmin {
		s.access.Release(attempt)
		log.Printf("login: %s is not an administrator, refused from %s", u.Email, ip)
		fail(http.StatusForbidden, "login.err.no_access")
		return
	}
	s.access.Succeed(attempt)
	s.auth.SetSession(w, r, u, r.PostFormValue("remember") == "on")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSession(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) setupForm(w http.ResponseWriter, r *http.Request) {
	if n, _ := s.store.CountUsers(); n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.barePage(w, r, http.StatusOK, "setup", s.T(r, "setup.title"), authFormData{Language: s.lang(r)})
}

// errSetupDone means another setup created the first administrator.
var errSetupDone = errors.New("setup: already done")

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	if n, _ := s.store.CountUsers(); n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	u := models.User{
		Name:     strings.TrimSpace(r.PostFormValue("name")),
		Email:    strings.TrimSpace(r.PostFormValue("email")),
		IsAdmin:  true,
		Language: formLanguage(r),
	}
	lang := i18n.Resolve(u.Language, r.Header.Get("Accept-Language"))
	err := validateUser(&u, r.PostFormValue("password"), r.PostFormValue("password_confirm"), true, s.passwordPolicy())
	if err == nil {
		// Counted again inside the transaction, so two setups at the same time
		// cannot both create an administrator.
		err = s.store.InTx(func(tx *models.Store) error {
			if n, err := tx.CountUsers(); err != nil {
				return err
			} else if n > 0 {
				return errSetupDone
			}
			if err := tx.SaveUser(&u); err != nil {
				return err
			}
			return tx.SetSettingIfEmpty(models.KeyErrorPageLang, lang)
		})
	}
	if errors.Is(err, errSetupDone) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.barePage(w, r, http.StatusUnprocessableEntity, "setup", s.T(r, "setup.title"),
			authFormData{Name: u.Name, Email: u.Email, Language: u.Language, Error: s.errText(r, err)})
		return
	}
	s.auth.SetSession(w, r, u, false)
	setFlash(w, "success", i18n.T(lang, "flash.welcome"))
	http.Redirect(w, r, "/global", http.StatusSeeOther)
}

// placeholderRe matches a Caddy placeholder such as {env.EMAIL} or {$EMAIL}.
var placeholderRe = regexp.MustCompile(`^\{\$?[A-Za-z0-9_.:@/-]+\}$`)

// validEmail reports whether s is a bare email address.
func validEmail(s string) bool {
	_, err := mail.ParseAddress(s)
	return err == nil && !strings.ContainsAny(s, " \t\r\n<>")
}

// validateUser checks the input and sets the password hash when a password is given.
func validateUser(u *models.User, password, confirm string, passwordRequired bool, policy auth.Policy) error {
	if !validEmail(u.Email) {
		return i18n.Errorf("users.err.email")
	}
	if password == "" && !passwordRequired {
		return nil
	}
	hash, err := newPasswordHash(password, confirm, policy)
	if err != nil {
		return err
	}
	u.PasswordHash = hash
	return nil
}

// newPasswordHash checks a new password against the policy and its
// confirmation, and hashes it.
func newPasswordHash(password, confirm string, policy auth.Policy) (string, error) {
	if err := policy.Check(password); err != nil {
		return "", err
	}
	if password != confirm {
		return "", i18n.Errorf("users.err.password_mismatch")
	}
	return auth.HashPassword(password)
}

// passwordPolicy returns the password policy of the current settings.
func (s *Server) passwordPolicy() auth.Policy {
	st, _ := s.store.GetSettings()
	return auth.PolicyOf(st)
}
