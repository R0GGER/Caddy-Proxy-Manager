package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

const (
	sessionCookie = "cpm_session"
	csrfCookie    = "cpm_csrf"
	// MinPassword is the minimum length of the shared password of an access
	// rule; user passwords follow Policy.
	MinPassword = 8
)

// Policy is what a new user password must look like.
type Policy struct {
	MinLength int
	// Complex requires an upper case letter, a lower case letter, a digit
	// and another character.
	Complex bool
}

// PolicyOf returns the password policy of the settings.
func PolicyOf(st models.Settings) Policy {
	return Policy{MinLength: st.PasswordMin(), Complex: st.PasswordComplex}
}

// Check returns why pw does not meet the policy, or nil.
func (p Policy) Check(pw string) error {
	min := max(p.MinLength, models.PasswordMinLengthMin)
	if utf8.RuneCountInString(pw) < min {
		return i18n.Errorf("users.err.password_length", min)
	}
	if !p.Complex {
		return nil
	}
	var upper, lower, digit, other bool
	for _, r := range pw {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	if !(upper && lower && digit && other) {
		return i18n.Errorf("users.err.password_complex")
	}
	return nil
}

type ctxKey int

const (
	userKey ctxKey = iota
	csrfKey
)

type Manager struct {
	secret []byte
	store  *models.Store
}

func NewManager(secret []byte, store *models.Store) *Manager {
	return &Manager{secret: secret, store: store}
}

func HashPassword(pw string) (string, error) {
	if len(pw) > models.PasswordMaxBytes {
		return "", i18n.Errorf("users.err.password_too_long", models.PasswordMaxBytes)
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

// dummyHash is compared when there is no hash to check against.
var dummyHash = sync.OnceValue(func() []byte {
	b, _ := bcrypt.GenerateFromPassword([]byte("no password"), bcrypt.DefaultCost)
	return b
})

// CheckPassword reports whether pw belongs to hash. An empty hash (an unknown
// user, or one without a password) never matches but takes as long.
func CheckPassword(hash, pw string) bool {
	if hash == "" {
		_ = bcrypt.CompareHashAndPassword(dummyHash(), []byte(pw))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func UserFrom(ctx context.Context) *models.User {
	u, _ := ctx.Value(userKey).(*models.User)
	return u
}

func CSRFToken(ctx context.Context) string {
	t, _ := ctx.Value(csrfKey).(string)
	return t
}

// Language is the UI language for the request: the logged in user's
// preference, else the browser language.
func Language(r *http.Request) string {
	pref := ""
	if u := UserFrom(r.Context()); u != nil {
		pref = u.Language
	}
	return i18n.Resolve(pref, r.Header.Get("Accept-Language"))
}

func isSecure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (m *Manager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Signer returns an HMAC signer for other cookies; the purpose keeps their
// signatures apart from the session cookie and from each other.
func (m *Manager) Signer(purpose string) func(payload string) string {
	return func(payload string) string { return m.sign(purpose + "|" + payload) }
}

// sessionLength returns the session length of the settings and whether
// "remember me" is offered; the same as for protected hosts.
func (m *Manager) sessionLength() (time.Duration, bool) {
	st, err := m.store.GetSettings()
	if err != nil {
		return time.Duration(models.SessionHoursDefault) * time.Hour, false
	}
	return st.AccessSession()
}

// RememberOffered reports whether the login page shows "remember me".
func (m *Manager) RememberOffered() bool {
	_, remember := m.sessionLength()
	return remember
}

func sessionLifetime(dur time.Duration, allowRemember, remember bool) time.Duration {
	if remember && allowRemember {
		return models.RememberDuration
	}
	return dur
}

// passwordFingerprint ties a session to the password hash of the user, so a
// new password ends the sessions issued before it.
func (m *Manager) passwordFingerprint(hash string) string {
	return m.sign("password|" + hash)[:16]
}

// SetSession issues a signed session cookie:
// base64(uid|issued|remember|fingerprint).signature. The session length is
// not stored, so a change in the settings also applies to existing sessions.
func (m *Manager) SetSession(w http.ResponseWriter, r *http.Request, u models.User, remember bool) {
	dur, allowRemember := m.sessionLength()
	remember = remember && allowRemember
	now := time.Now()
	flag := 0
	if remember {
		flag = 1
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%d|%d|%s", u.ID, now.Unix(), flag, m.passwordFingerprint(u.PasswordHash))))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    payload + "." + m.sign(payload),
		Path:     "/",
		Expires:  now.Add(sessionLifetime(dur, allowRemember, remember)),
		HttpOnly: true,
		Secure:   isSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

type session struct {
	userID      int64
	remember    bool
	fingerprint string
}

func (m *Manager) readSession(r *http.Request) (session, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return session{}, false
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(m.sign(payload))) {
		return session{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return session{}, false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 {
		return session{}, false
	}
	uid, err1 := strconv.ParseInt(parts[0], 10, 64)
	issued, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return session{}, false
	}
	s := session{userID: uid, remember: parts[2] == "1", fingerprint: parts[3]}
	dur, allowRemember := m.sessionLength()
	if !time.Now().Before(time.Unix(issued, 0).Add(sessionLifetime(dur, allowRemember, s.remember))) {
		return session{}, false
	}
	return s, true
}

// LoggedIn reports whether the request has a session cookie signed by CPM that
// has not expired; it does not look at the user.
func (m *Manager) LoggedIn(r *http.Request) bool {
	_, ok := m.readSession(r)
	return ok
}

// RenewSession issues a new session for u that keeps "remember me" of the
// current one; after a password change the old session no longer matches.
func (m *Manager) RenewSession(w http.ResponseWriter, r *http.Request, u models.User) {
	s, _ := m.readSession(r)
	m.SetSession(w, r, u, s.remember)
}

// CSRF implements the double-submit cookie pattern for all unsafe methods.
func (m *Manager) CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) == 64 {
			token = c.Value
		} else {
			buf := make([]byte, 32)
			_, _ = rand.Read(buf)
			token = hex.EncodeToString(buf)
			http.SetCookie(w, &http.Cookie{
				Name: csrfCookie, Value: token, Path: "/", HttpOnly: true,
				Secure: isSecure(r), SameSite: http.SameSiteStrictMode,
			})
		}

		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			sent := r.Header.Get("X-CSRF-Token")
			if sent == "" {
				sent = r.PostFormValue("csrf_token")
			}
			if subtle.ConstantTimeCompare([]byte(sent), []byte(token)) != 1 {
				http.Error(w, i18n.T(Language(r), "error.csrf"), http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), csrfKey, token)))
	})
}

func wantsJSONOrFragment(r *http.Request) bool {
	return r.Header.Get("X-Requested-With") == "fetch"
}

// RequireUser redirects to /setup when no users exist and to /login without a valid session.
// Only administrators have access to CPM; other users only log in to protected hosts.
func (m *Manager) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := m.store.CountUsers()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if n == 0 {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		sess, ok := m.readSession(r)
		var user models.User
		if ok {
			user, err = m.store.GetUser(sess.userID)
			ok = err == nil && user.IsAdmin &&
				hmac.Equal([]byte(sess.fingerprint), []byte(m.passwordFingerprint(user.PasswordHash)))
		}
		if !ok {
			m.ClearSession(w)
			if wantsJSONOrFragment(r) {
				w.Header().Set("X-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, &user)))
	})
}

func (m *Manager) RequireAdmin(next http.Handler) http.Handler {
	return m.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := UserFrom(r.Context()); u == nil || !u.IsAdmin {
			http.Error(w, i18n.T(Language(r), "error.admin_only"), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	}))
}
