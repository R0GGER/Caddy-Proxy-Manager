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
	// HostHeader carries the protected host (see HostRef) from Caddy to CPM.
	HostHeader = "X-CPM-Host"
)

// HostRef names a host in the requests from Caddy, e.g. "proxy:12".
func HostRef(kind string, id int64) string {
	return kind + ":" + strconv.FormatInt(id, 10)
}

// ParseHostRef splits a HostRef into its kind and id.
func ParseHostRef(ref string) (kind string, id int64, ok bool) {
	kind, raw, found := strings.Cut(ref, ":")
	id, err := strconv.ParseInt(raw, 10, 64)
	return kind, id, found && err == nil && id > 0 && kind != ""
}

// Headers Caddy copies from a successful check to the upstream request.
var Headers = []string{"X-CPM-User", "X-CPM-Email", "X-CPM-Groups"}

// Session is the content of the access cookie. Fingerprint changes with the
// password and auth mode, and when the sessions of the user are revoked, so
// each of these ends existing sessions. The
// session length is not stored: Check applies the current settings of the
// host to Issued.
type Session struct {
	RuleID      int64
	UserID      int64
	Issued      int64
	Remember    bool
	Fingerprint string
}

// Lifetime is how long s lasts on a host with session length dur, where
// allowRemember tells whether the host offers "remember me".
func (s Session) Lifetime(dur time.Duration, allowRemember bool) time.Duration {
	if s.Remember && allowRemember {
		return models.RememberDuration
	}
	return dur
}

// Fingerprint derives a short value from the auth mode and session key: the
// hash of the shared password, or models.User.SessionKey.
func Fingerprint(authMode, key string) string {
	sum := sha256.Sum256([]byte(authMode + "|" + key))
	return hex.EncodeToString(sum[:8])
}

// Manager signs sessions and limits login attempts.
type Manager struct {
	sign func(string) string
	// Clients counts failures per login page and visitor address, Accounts
	// per account over all addresses, so changing address does not help.
	Clients  *Limiter
	Accounts *Limiter
	mu       sync.RWMutex
	exempt   []*net.IPNet
	now      func() time.Time
}

func NewManager(sign func(string) string) *Manager {
	return &Manager{
		sign:     sign,
		Clients:  NewLimiter(10, 15*time.Minute),
		Accounts: NewLimiter(20, 15*time.Minute),
		now:      time.Now,
	}
}

// Limits configures the protection of the login pages.
type Limits struct {
	PerClient  int
	PerAccount int
	Window     time.Duration
	// Exempt holds IP addresses, CIDR ranges and private_ranges that are
	// never blocked and not counted.
	Exempt []string
}

func (m *Manager) SetLimits(l Limits) {
	m.Clients.Configure(l.PerClient, l.Window)
	m.Accounts.Configure(l.PerAccount, l.Window)
	nets := ParseNets(l.Exempt)
	m.mu.Lock()
	m.exempt = nets
	m.mu.Unlock()
}

// privateRanges are the networks of the Caddy shortcut private_ranges.
var privateRanges = []string{"192.168.0.0/16", "172.16.0.0/12", "10.0.0.0/8", "127.0.0.1/8", "fd00::/8", "::1/128"}

// ParseNets turns IP addresses, CIDR ranges and private_ranges into networks,
// skipping invalid entries.
func ParseNets(list []string) []*net.IPNet {
	var out []*net.IPNet
	for _, e := range list {
		entries := []string{e}
		if strings.EqualFold(e, models.PrivateRanges) {
			entries = privateRanges
		}
		for _, v := range entries {
			if !strings.Contains(v, "/") {
				if ip := net.ParseIP(v); ip != nil && ip.To4() != nil {
					v += "/32"
				} else {
					v += "/128"
				}
			}
			if _, n, err := net.ParseCIDR(v); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

func (m *Manager) exempted(ip net.IP) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, n := range m.exempt {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Attempt names the counters of one login: Client for the address on one
// login page, Account for the user or shared password being guessed.
// Exempt attempts are never blocked or counted.
type Attempt struct {
	Client  string
	Account string
	Exempt  bool
}

// NewAttempt names the counters of a login from r on page.
func (m *Manager) NewAttempt(r *http.Request, page, account string) Attempt {
	client := ClientIP(r)
	a := Attempt{Client: page + "|" + client, Account: account}
	if ip := net.ParseIP(client); ip != nil {
		a.Exempt = m.exempted(ip)
	}
	return a
}

// Begin counts the attempt as failed before the password is checked and
// reports false when the address or the account has used up its attempts.
// Counting first keeps parallel requests from slipping past the limit. Follow
// with Succeed after a login, or Release when the attempt should not count.
func (m *Manager) Begin(a Attempt) bool {
	if a.Exempt {
		return true
	}
	if !m.Clients.Take(a.Client) {
		return false
	}
	if !m.Accounts.Take(a.Account) {
		m.Clients.Release(a.Client)
		return false
	}
	return true
}

// Release takes back an attempt counted by Begin.
func (m *Manager) Release(a Attempt) {
	if a.Exempt {
		return
	}
	m.Clients.Release(a.Client)
	m.Accounts.Release(a.Account)
}

// Succeed clears the counters after a login.
func (m *Manager) Succeed(a Attempt) {
	m.Clients.Reset(a.Client)
	m.Accounts.Reset(a.Account)
}

// AccountKey is the Accounts key of a user, independent of letter case.
func AccountKey(email string) string {
	return "user|" + strings.ToLower(strings.TrimSpace(email))
}

func (m *Manager) Encode(s Session) string {
	remember := 0
	if s.Remember {
		remember = 1
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%d|%d|%d|%s", s.RuleID, s.UserID, s.Issued, remember, s.Fingerprint)))
	return payload + "." + m.sign(payload)
}

// Decode returns the session of a cookie value with a valid signature. It
// does not check the session length; see Check.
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
	if len(parts) != 5 {
		return Session{}, false
	}
	var s Session
	var e1, e2, e3 error
	s.RuleID, e1 = strconv.ParseInt(parts[0], 10, 64)
	s.UserID, e2 = strconv.ParseInt(parts[1], 10, 64)
	s.Issued, e3 = strconv.ParseInt(parts[2], 10, 64)
	s.Remember = parts[3] == "1"
	s.Fingerprint = parts[4]
	if e1 != nil || e2 != nil || e3 != nil {
		return Session{}, false
	}
	return s, true
}

// NewSession starts a session for the rule, with userID 0 for a shared
// password. See Fingerprint for key.
func (m *Manager) NewSession(rule models.AccessRule, userID int64, key string, remember bool) Session {
	return Session{
		RuleID:      rule.ID,
		UserID:      userID,
		Issued:      m.now().Unix(),
		Remember:    remember,
		Fingerprint: Fingerprint(rule.AuthMode, key),
	}
}

// Expires returns when s ends on a host with session length dur.
func (s Session) Expires(dur time.Duration, allowRemember bool) time.Time {
	return time.Unix(s.Issued, 0).Add(s.Lifetime(dur, allowRemember))
}

// Identity is who passed the check; empty for a shared password.
type Identity struct {
	User   *models.User
	Groups []string
}

// Check verifies the session of the request against the current rule and the
// session length dur of the host; allowRemember tells whether the host offers
// "remember me". The user must still exist, have the same session key and be
// allowed by the rule.
func (m *Manager) Check(r *http.Request, store *models.Store, rule models.AccessRule, dur time.Duration, allowRemember bool) (Identity, bool) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return Identity{}, false
	}
	s, ok := m.Decode(c.Value)
	if !ok || s.RuleID != rule.ID || !m.now().Before(s.Expires(dur, allowRemember)) {
		return Identity{}, false
	}
	switch rule.AuthMode {
	case models.AuthPassword:
		return Identity{}, s.UserID == 0 && s.Fingerprint == Fingerprint(rule.AuthMode, rule.PasswordHash)
	case models.AuthUser:
		u, err := store.GetUser(s.UserID)
		if err != nil || s.Fingerprint != Fingerprint(rule.AuthMode, u.SessionKey()) {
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
// peer address for requests that do not come through Caddy. The header is
// only believed from a peer on a loopback or private address, such as Caddy:
// anyone who reaches CPM directly could otherwise pose as an exempt address
// or spread failed logins over made-up addresses.
//
// Each proxy appends to the header and visitors can send a start of their own,
// so it is read from the end: the last public address counts, or the first
// one when all are private.
func ClientIP(r *http.Request) string {
	peer := peerIP(r)
	if ip := net.ParseIP(peer); ip == nil || !(ip.IsLoopback() || ip.IsPrivate()) {
		return peer
	}
	client := peer
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(hops[i]))
		if ip == nil {
			break
		}
		client = ip.String()
		if !ip.IsLoopback() && !ip.IsPrivate() {
			break
		}
	}
	return client
}

func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiterSweep is how often Take drops expired keys of other visitors, so
// made-up addresses or user names cannot fill the memory.
const limiterSweep = time.Minute

// Limiter counts failed logins per key within a sliding window.
type Limiter struct {
	mu        sync.Mutex
	max       int
	window    time.Duration
	fails     map[string][]time.Time
	lastSweep time.Time
	now       func() time.Time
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

// Configure changes the limit; failures already counted are kept.
func (l *Limiter) Configure(max int, window time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.max, l.window = max, window
}

// Take counts a failure for the key, or reports false when the key has used up
// its attempts.
func (l *Limiter) Take(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.recent(key)
	if len(recent) >= l.max {
		return false
	}
	l.fails[key] = append(recent, l.now())
	if l.now().Sub(l.lastSweep) >= limiterSweep {
		l.lastSweep = l.now()
		for k := range l.fails {
			l.recent(k)
		}
	}
	return true
}

// Release takes back the latest failure of the key.
func (l *Limiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if f := l.fails[key]; len(f) > 1 {
		l.fails[key] = f[:len(f)-1]
	} else {
		delete(l.fails, key)
	}
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}
