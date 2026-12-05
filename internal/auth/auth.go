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
	"time"

	"golang.org/x/crypto/bcrypt"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

const (
	sessionCookie = "cpm_session"
	csrfCookie    = "cpm_csrf"
	sessionTTL    = 7 * 24 * time.Hour
	MinPassword   = 8
)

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
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(b), err
}

func CheckPassword(hash, pw string) bool {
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

// SetSession issues a signed session cookie: base64(uid|expiry).signature
func (m *Manager) SetSession(w http.ResponseWriter, r *http.Request, userID int64) {
	exp := time.Now().Add(sessionTTL)
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%d", userID, exp.Unix())))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    payload + "." + m.sign(payload),
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   isSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *Manager) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

func (m *Manager) sessionUserID(r *http.Request) (int64, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return 0, false
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(m.sign(payload))) {
		return 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return 0, false
	}
	uidStr, expStr, ok := strings.Cut(string(raw), "|")
	if !ok {
		return 0, false
	}
	uid, err1 := strconv.ParseInt(uidStr, 10, 64)
	exp, err2 := strconv.ParseInt(expStr, 10, 64)
	if err1 != nil || err2 != nil || time.Now().Unix() > exp {
		return 0, false
	}
	return uid, true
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
		uid, ok := m.sessionUserID(r)
		var user models.User
		if ok {
			user, err = m.store.GetUser(uid)
			ok = err == nil && (user.CanLogin || user.IsAdmin)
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

// CurrentUserID returns the logged in user id, or 0.
func (m *Manager) CurrentUserID(r *http.Request) int64 {
	uid, _ := m.sessionUserID(r)
	return uid
}
