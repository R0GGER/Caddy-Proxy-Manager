package web

import (
	"log"
	"net/http"
	"net/mail"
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
	s.barePage(w, r, http.StatusOK, "login", s.T(r, "login.title"), authFormData{})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	email := strings.TrimSpace(r.PostFormValue("email"))
	ip := access.ClientIP(r)
	attempt := s.loginAttempt(r, "cpm", access.AccountKey(email))
	if s.access.Blocked(attempt) {
		s.barePage(w, r, http.StatusTooManyRequests, "login", s.T(r, "login.title"),
			authFormData{Email: email, Error: s.T(r, "login.err.blocked")})
		return
	}
	u, err := s.store.GetUserByEmail(email)
	if err != nil || !auth.CheckPassword(u.PasswordHash, r.PostFormValue("password")) || !(u.CanLogin || u.IsAdmin) {
		s.access.Fail(attempt)
		log.Printf("login: failed login for %q from %s", email, ip)
		time.Sleep(loginFailDelay)
		s.barePage(w, r, http.StatusUnauthorized, "login", s.T(r, "login.title"),
			authFormData{Email: email, Error: s.T(r, "login.err.invalid")})
		return
	}
	s.access.Succeed(attempt)
	s.auth.SetSession(w, r, u.ID)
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
	err := validateUser(&u, r.PostFormValue("password"), r.PostFormValue("password_confirm"), true)
	if err == nil {
		err = s.store.SaveUser(&u)
	}
	if err == nil {
		err = s.store.SetSettingIfEmpty(models.KeyErrorPageLang, lang)
	}
	if err != nil {
		s.barePage(w, r, http.StatusUnprocessableEntity, "setup", s.T(r, "setup.title"),
			authFormData{Name: u.Name, Email: u.Email, Language: u.Language, Error: s.errText(r, err)})
		return
	}
	s.auth.SetSession(w, r, u.ID)
	setFlash(w, "success", i18n.T(lang, "flash.welcome"))
	http.Redirect(w, r, "/global", http.StatusSeeOther)
}

// validateUser checks the input and sets the password hash when a password is given.
func validateUser(u *models.User, password, confirm string, passwordRequired bool) error {
	if _, err := mail.ParseAddress(u.Email); err != nil || strings.ContainsAny(u.Email, " <>") {
		return i18n.Errorf("users.err.email")
	}
	if password == "" && !passwordRequired {
		return nil
	}
	if len(password) < auth.MinPassword {
		return i18n.Errorf("users.err.password_length", auth.MinPassword)
	}
	if password != confirm {
		return i18n.Errorf("users.err.password_mismatch")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	u.PasswordHash = hash
	return nil
}
