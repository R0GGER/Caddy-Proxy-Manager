package web

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"cpm/internal/access"
	"cpm/internal/i18n"
	"cpm/internal/models"
	"cpm/internal/turnstile"
)

// Option changes how New sets up the server.
type Option func(*Server)

// TurnstileOff ignores the Turnstile settings, so a wrong site key or secret
// key can never lock everyone out (CPM_TURNSTILE=off).
func TurnstileOff() Option {
	return func(s *Server) { s.turnstileOff = true }
}

// turnstileOn reports whether the login pages ask for a Turnstile check.
func (s *Server) turnstileOn(st models.Settings) bool {
	return !s.turnstileOff && st.TurnstileActive()
}

// turnstileSiteKey returns the site key the login form from r shows, or ""
// when the visitor gets no Turnstile check.
func (s *Server) turnstileSiteKey(r *http.Request) string {
	attempt, st := s.loginAttempt(r, "", "")
	if attempt.Exempt || !s.turnstileOn(st) {
		return ""
	}
	return st.TurnstileSiteKey
}

// errTurnstileDown means Cloudflare could not check the token.
var errTurnstileDown = errors.New("turnstile: unavailable")

// checkTurnstile verifies the Turnstile token of a posted login form. Exempt
// addresses skip the check. A missing or rejected token returns
// turnstile.ErrNoToken or a *turnstile.Error; when Cloudflare does not answer
// the login is refused with errTurnstileDown.
func (s *Server) checkTurnstile(r *http.Request, st models.Settings, attempt access.Attempt) error {
	if attempt.Exempt || !s.turnstileOn(st) {
		return nil
	}
	err := turnstile.Verify(r.Context(), st.TurnstileSecretKey, r.PostFormValue(turnstile.ResponseField), access.ClientIP(r))
	var rejected *turnstile.Error
	switch {
	case err == nil, errors.Is(err, turnstile.ErrNoToken):
		return err
	case errors.As(err, &rejected):
		if rejected.BadSecret() {
			log.Printf("turnstile: Cloudflare rejects the secret key: %v", err)
		}
		return err
	default:
		log.Printf("turnstile: %v", err)
		return errTurnstileDown
	}
}

// checkTurnstileKeys refuses to switch Turnstile on, or to change its keys
// while on, until the test widget of the settings form has been solved with
// these keys, so a wrong key cannot lock everyone out.
func (s *Server) checkTurnstileKeys(r *http.Request, current, next models.Settings) error {
	if !next.TurnstileEnabled {
		return nil
	}
	if next.TurnstileSiteKey == "" || next.TurnstileSecretKey == "" {
		return i18n.Errorf("global.err.turnstile_keys")
	}
	if current.TurnstileActive() && current.TurnstileSiteKey == next.TurnstileSiteKey && current.TurnstileSecretKey == next.TurnstileSecretKey {
		return nil
	}
	err := turnstile.Verify(r.Context(), next.TurnstileSecretKey, r.PostFormValue(turnstile.ResponseField), access.ClientIP(r))
	var rejected *turnstile.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, turnstile.ErrNoToken):
		return i18n.Errorf("global.err.turnstile_solve")
	case errors.As(err, &rejected) && rejected.BadSecret():
		return i18n.Errorf("global.err.turnstile_secret")
	case errors.As(err, &rejected):
		return i18n.Errorf("global.err.turnstile_verify", strings.Join(rejected.Codes, ", "))
	default:
		log.Printf("turnstile: %v", err)
		return i18n.Errorf("global.err.turnstile_down")
	}
}

// turnstileStatus returns the status and message key of a failed check.
func turnstileStatus(err error, prefix string) (int, string) {
	if errors.Is(err, errTurnstileDown) {
		return http.StatusServiceUnavailable, prefix + "err.turnstile_down"
	}
	return http.StatusUnauthorized, prefix + "err.turnstile"
}
