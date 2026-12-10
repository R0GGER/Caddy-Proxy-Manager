package web

import (
	"log"
	"net/http"
	netmail "net/mail"
	"net/url"
	"strconv"
	"strings"

	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/mail"
	"cpm/internal/models"
)

// MailSender replaces the function that sends mail, for tests.
func MailSender(f mail.Sender) Option {
	return func(s *Server) { s.sendMail = f }
}

// requestBase is the scheme and host the request came in on.
func requestBase(r *http.Request) string {
	scheme := "http"
	if secureRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// linkBase is the address of CPM in links that an administrator hands out.
func linkBase(r *http.Request, st models.Settings) string {
	if st.MailBaseURL != "" {
		return st.MailBaseURL
	}
	return requestBase(r)
}

// siteName is the host name of a base URL, to name CPM in messages.
func siteName(base string) string {
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Hostname()
	}
	return base
}

// deliver sends one message with the mail settings.
func (s *Server) deliver(st models.Settings, to, subject, body string) error {
	if !st.MailConfigured() {
		return i18n.Errorf("mail.err.not_configured")
	}
	err := s.sendMail(mail.ConfigFrom(st), to, subject, body)
	if err != nil {
		log.Printf("mail: sending %q to %s: %v", subject, to, err)
	}
	return err
}

// parseMailForm reads Settings > Mail into st.
func parseMailForm(r *http.Request, st *models.Settings) error {
	var err error
	setErr := func(e error) {
		if err == nil {
			err = e
		}
	}
	st.MailHost = strings.TrimSpace(r.PostFormValue("mail_host"))
	st.MailSecurity = oneOf(r.PostFormValue("mail_security"), models.MailSecurityStartTLS, models.MailSecurities...)
	st.MailUsername = strings.TrimSpace(r.PostFormValue("mail_username"))
	if pw := r.PostFormValue("mail_password"); pw != "" {
		st.MailPassword = pw
	} else if r.PostFormValue("clear_mail_password") == "on" {
		st.MailPassword = ""
	}
	st.MailFrom = strings.TrimSpace(r.PostFormValue("mail_from"))
	st.MailFromName = strings.TrimSpace(r.PostFormValue("mail_from_name"))
	st.MailPort = 0
	if raw := strings.TrimSpace(r.PostFormValue("mail_port")); raw != "" {
		n, convErr := strconv.Atoi(raw)
		st.MailPort = n
		if convErr != nil || n < 1 || n > 65535 {
			setErr(i18n.Errorf("global.err.mail_port"))
		}
	}
	if strings.ContainsAny(st.MailHost, " \t/") {
		setErr(i18n.Errorf("global.err.mail_host"))
	}
	if st.MailFrom != "" {
		if a, e := netmail.ParseAddress(st.MailFrom); e != nil || a.Address != st.MailFrom {
			setErr(i18n.Errorf("global.err.mail_from"))
		}
	}
	if strings.ContainsAny(st.MailFromName, "\r\n") {
		setErr(i18n.Errorf("global.err.mail_from"))
	}
	base, e := normalizeAdminURL(r.PostFormValue("mail_base_url"))
	st.MailBaseURL = base
	if e != nil {
		st.MailBaseURL = strings.TrimSpace(r.PostFormValue("mail_base_url"))
		setErr(i18n.Errorf("global.err.mail_base_url"))
	}

	st.PasswordChangeAllowed = r.PostFormValue("password_change_allowed") == "on"
	st.PasswordResetEnabled = r.PostFormValue("password_reset_enabled") == "on"
	st.PasswordComplex = r.PostFormValue("password_complex") == "on"
	st.PasswordMinLength = 0
	if raw := strings.TrimSpace(r.PostFormValue("password_min_length")); raw != "" {
		n, convErr := strconv.Atoi(raw)
		st.PasswordMinLength = n
		if convErr != nil || n < models.PasswordMinLengthMin || n > models.PasswordMinLengthMax {
			setErr(i18n.Errorf("global.err.password_min_length", models.PasswordMinLengthMin, models.PasswordMinLengthMax))
		}
	}
	if st.PasswordResetEnabled && (!st.MailConfigured() || st.MailBaseURL == "") {
		setErr(i18n.Errorf("global.err.password_reset_mail"))
	}
	return err
}

func (s *Server) mailSave(w http.ResponseWriter, r *http.Request) {
	current, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	st := current
	err = parseMailForm(r, &st)
	if err == nil {
		err = s.store.SaveMailSettings(st)
	}
	if err != nil {
		d := s.globalData(current)
		d.Settings = st
		d.Settings.MailPassword = ""
		d.Settings.CloudflareAPIToken = ""
		d.Settings.TurnstileSecretKey = ""
		d.Error = s.errText(r, err)
		s.renderSettings(w, r, http.StatusUnprocessableEntity, pageMail, d)
		return
	}
	setFlash(w, "success", s.T(r, "flash.settings_saved"))
	http.Redirect(w, r, pageMail.path, http.StatusSeeOther)
}

type mailTestResult struct {
	OK      bool
	Message string
}

// mailTest sends a test mail to the logged in administrator with the values
// in the form, so they can be tried before saving.
func (s *Server) mailTest(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	user := auth.UserFrom(r.Context())
	if err := parseMailForm(r, &st); err != nil && !isResetErr(err) {
		writeJSON(w, mailTestResult{Message: s.errText(r, err)})
		return
	}
	err = s.deliver(st, user.Email, s.T(r, "mail.test_subject"), s.T(r, "mail.test_body", siteName(linkBase(r, st))))
	if err != nil {
		writeJSON(w, mailTestResult{Message: s.errText(r, err)})
		return
	}
	writeJSON(w, mailTestResult{OK: true, Message: s.T(r, "global.mail_test_ok", user.Email)})
}

// isResetErr reports whether err only concerns the password settings, which
// do not matter for a test mail.
func isResetErr(err error) bool {
	e, ok := err.(*i18n.Error)
	return ok && (e.Key == "global.err.password_reset_mail" || e.Key == "global.err.password_min_length")
}
