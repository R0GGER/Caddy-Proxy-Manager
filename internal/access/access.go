// Package access checks the logins of hosts protected by an access rule.
// Caddy asks CPM through forward_auth whether a request may pass; the login
// page is served by CPM on the protected domain below Prefix.
package access

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"cpm/internal/models"
)

const (
	// Prefix is the path below which Caddy proxies the login pages to CPM.
	Prefix = "/.cpm-access"
	// CookieName holds the signed session of a protected host.
	CookieName = "cpm_access"
	// RuleHeader carries the id of the access rule from Caddy to CPM.
	RuleHeader = "X-CPM-Rule"
)

// Headers Caddy copies from a successful check to the upstream request.
var Headers = []string{"X-CPM-User", "X-CPM-Email", "X-CPM-Groups"}

// Session is the content of the access cookie. Fingerprint changes with the
// password and auth mode, so changing either ends existing sessions.
type Session struct {
	RuleID      int64
	UserID      int64
	Expires     int64
	Fingerprint string
}

// Fingerprint derives a short value from the auth mode and password hash.
func Fingerprint(authMode, passwordHash string) string {
	sum := sha256.Sum256([]byte(authMode + "|" + passwordHash))
	return hex.EncodeToString(sum[:8])
}

// Manager signs sessions and limits login attempts.
type Manager struct {
	sign    func(string) string
	Limiter *Limiter
	now     func() time.Time
}

func NewManager(sign func(string) string) *Manager {
	return &Manager{sign: sign, Limiter: NewLimiter(10, 15*time.Minute), now: time.Now}
}

func (m *Manager) Encode(s Session) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%d|%d|%s", s.RuleID, s.UserID, s.Expires, s.Fingerprint)))
	return payload + "." + m.sign(payload)
}

// Decode returns the session of a cookie value with a valid signature that
// has not expired.
func (m *Manager) Decode(v string) (Session, bool) {
	payload, sig, ok := strings.Cut(v, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(m.sign(payload))) {
		return Session{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Session{}, false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 {
		return Session{}, false
	}
	var s Session
	var e1, e2, e3 error
	s.RuleID, e1 = strconv.ParseInt(parts[0], 10, 64)
	s.UserID, e2 = strconv.ParseInt(parts[1], 10, 64)
	s.Expires, e3 = strconv.ParseInt(parts[2], 10, 64)
	s.Fingerprint = parts[3]
	if e1 != nil || e2 != nil || e3 != nil || m.now().Unix() > s.Expires {
		return Session{}, false
	}
	return s, true
}

// NewSession starts a session for the rule, with userID 0 for a shared password.
func (m *Manager) NewSession(rule models.AccessRule, userID int64, passwordHash string) Session {
	return Session{
		RuleID:      rule.ID,
		UserID:      userID,
		Expires:     m.now().Add(rule.SessionTTL()).Unix(),
		Fingerprint: Fingerprint(rule.AuthMode, passwordHash),
	}
}

// Identity is who passed the check; empty for a shared password.
type Identity struct {
	User   *models.User
	Groups []string
}

// Check verifies the session of the request against the current rule. The
// user must still exist, have the same password and be allowed by the rule.
func (m *Manager) Check(r *http.Request, store *models.Store, rule models.AccessRule) (Identity, bool) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return Identity{}, false
	}
	s, ok := m.Decode(c.Value)
	if !ok || s.RuleID != rule.ID {
		return Identity{}, false
	}
	switch rule.AuthMode {
	case models.AuthPassword:
		return Identity{}, s.UserID == 0 && s.Fingerprint == Fingerprint(rule.AuthMode, rule.PasswordHash)
	case models.AuthUser:
		u, err := store.GetUser(s.UserID)
		if err != nil || s.Fingerprint != Fingerprint(rule.AuthMode, u.PasswordHash) {
			return Identity{}, false
		}
		groupIDs, err := store.GetUserGroupIDs(u.ID)
		if err != nil || !rule.AllowsUser(u, groupIDs) {
			return Identity{}, false
		}
		id := Identity{User: &u}
		groups, err := store.ListGroups()
		if err != nil {
			return Identity{}, false
		}
		for _, g := range groups {
			for _, gid := range groupIDs {
				if g.ID == gid {
					id.Groups = append(id.Groups, g.Name)
				}
			}
		}
		return id, true
	}
	return Identity{}, false
}

// ClientIP is the visitor address Caddy passes on in X-Forwarded-For, or the
// peer address for requests that do not come through Caddy.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := strings.TrimSpace(first); net.ParseIP(ip) != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Limiter counts failed logins per key within a sliding window.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
	now    func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, fails: map[string][]time.Time{}, now: time.Now}
}

func (l *Limiter) recent(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	var keep []time.Time
	for _, t := range l.fails[key] {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = keep
	}
	return keep
}

// Blocked reports whether the key has used up its attempts.
func (l *Limiter) Blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(key)) >= l.max
}

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[key] = append(l.recent(key), l.now())
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}
