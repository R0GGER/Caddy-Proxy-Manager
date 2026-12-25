package access

import (
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cpm/internal/models"
)

func testManager(now *time.Time) *Manager {
	m := NewManager(func(p string) string { return "sig:" + p })
	m.now = func() time.Time { return *now }
	return m
}

func TestSessionRoundTrip(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m := testManager(&now)
	rule := models.AccessRule{ID: 3, AuthMode: models.AuthPassword}
	s := m.NewSession(rule, 0, "hash", true)
	v := m.Encode(s)

	got, ok := m.Decode(v)
	if !ok || got != s || got.Issued != now.Unix() || !got.Remember {
		t.Fatalf("decode: %+v %v", got, ok)
	}
	payload, _, _ := strings.Cut(v, ".")
	if _, ok := m.Decode(payload + ".sig:other"); ok {
		t.Error("bad signature accepted")
	}
	if _, ok := m.Decode(payload); ok {
		t.Error("unsigned value accepted")
	}
	if got := s.Expires(2*time.Hour, true); !got.Equal(now.Add(models.RememberDuration)) {
		t.Errorf("remembered expiry: %v", got)
	}
	if got := s.Expires(2*time.Hour, false); !got.Equal(now.Add(2 * time.Hour)) {
		t.Errorf("expiry without remember: %v", got)
	}
}

func TestCheckSessionLength(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m := testManager(&now)
	rule := models.AccessRule{ID: 1, AuthMode: models.AuthPassword, PasswordHash: "h"}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", CookieName+"="+m.Encode(m.NewSession(rule, 0, "h", false)))
	remembered := httptest.NewRequest("GET", "/", nil)
	remembered.Header.Set("Cookie", CookieName+"="+m.Encode(m.NewSession(rule, 0, "h", true)))

	now = now.Add(2 * time.Hour)
	if _, ok := m.Check(r, nil, rule, 3*time.Hour, true); !ok {
		t.Error("session rejected within its length")
	}
	if _, ok := m.Check(r, nil, rule, time.Hour, true); ok {
		t.Error("shortened session length not applied")
	}
	now = now.Add(10 * 24 * time.Hour)
	if _, ok := m.Check(remembered, nil, rule, time.Hour, true); !ok {
		t.Error("remembered session rejected")
	}
	if _, ok := m.Check(remembered, nil, rule, time.Hour, false); ok {
		t.Error("remembered session accepted after remember me was switched off")
	}
	now = now.Add(20 * 24 * time.Hour)
	if _, ok := m.Check(remembered, nil, rule, time.Hour, true); ok {
		t.Error("remembered session outlived 30 days")
	}
}

func TestFingerprintChangesWithPassword(t *testing.T) {
	if Fingerprint(models.AuthPassword, "a") == Fingerprint(models.AuthPassword, "b") ||
		Fingerprint(models.AuthPassword, "a") == Fingerprint(models.AuthUser, "a") {
		t.Error("fingerprint must depend on mode and hash")
	}
}

func TestCheckPasswordRule(t *testing.T) {
	now := time.Now()
	m := testManager(&now)
	rule := models.AccessRule{ID: 1, AuthMode: models.AuthPassword, PasswordHash: "h1"}
	r := httptest.NewRequest("GET", "/", nil)
	if _, ok := m.Check(r, nil, rule, time.Hour, false); ok {
		t.Error("request without cookie passed")
	}
	r.Header.Set("Cookie", CookieName+"="+m.Encode(m.NewSession(rule, 0, "h1", false)))
	if _, ok := m.Check(r, nil, rule, time.Hour, false); !ok {
		t.Error("valid session rejected")
	}
	other := rule
	other.ID = 2
	if _, ok := m.Check(r, nil, other, time.Hour, false); ok {
		t.Error("session of another rule accepted")
	}
	rule.PasswordHash = "h2"
	if _, ok := m.Check(r, nil, rule, time.Hour, false); ok {
		t.Error("session survived a password change")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	if got := ClientIP(r); got != "127.0.0.1" {
		t.Errorf("peer: %s", got)
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if got := ClientIP(r); got != "203.0.113.9" {
		t.Errorf("forwarded: %s", got)
	}
	for xff, want := range map[string]string{
		"6.6.6.6, 203.0.113.9":              "203.0.113.9", // made up by the visitor
		"6.6.6.6, 203.0.113.9, 192.168.1.2": "203.0.113.9",
		"192.168.1.5, 10.0.0.1":             "192.168.1.5",
		"192.168.1.5":                       "192.168.1.5",
		"garbage, 2001:db8::1":              "2001:db8::1",
	} {
		r.Header.Set("X-Forwarded-For", xff)
		if got := ClientIP(r); got != want {
			t.Errorf("forwarded %q: %s, want %s", xff, got, want)
		}
	}
	r.Header.Set("X-Forwarded-For", "garbage")
	if got := ClientIP(r); got != "127.0.0.1" {
		t.Errorf("invalid forwarded: %s", got)
	}
	r.RemoteAddr = "198.51.100.1:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := ClientIP(r); got != "198.51.100.1" {
		t.Errorf("forwarded by a public peer: %s", got)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for range 3 {
		if !l.Take("ip") {
			t.Fatal("blocked too early")
		}
	}
	if l.Take("ip") || !l.Take("other") {
		t.Fatal("limit not per key")
	}
	l.Release("other")
	l.Release("ip")
	if !l.Take("ip") || l.Take("ip") {
		t.Fatal("release did not give back one attempt")
	}
	now = now.Add(time.Minute + time.Second)
	if !l.Take("ip") {
		t.Error("window did not slide")
	}
	l.Reset("ip")
	if len(l.fails) != 0 {
		t.Error("reset kept failures")
	}

	l.Take("old")
	now = now.Add(time.Minute + time.Second)
	l.Take("new")
	if _, ok := l.fails["old"]; ok || len(l.fails) != 1 {
		t.Errorf("expired keys not swept: %v", l.fails)
	}
}

func TestExempt(t *testing.T) {
	now := time.Now()
	m := testManager(&now)
	m.SetLimits(Limits{PerClient: 1, PerAccount: 1, Window: time.Minute, Exempt: []string{"203.0.113.5", "10.1.0.0/16", "private_ranges", "nonsense"}})
	if n := len(ParseNets([]string{"203.0.113.5", "10.1.0.0/16", "private_ranges", "nonsense"})); n != 8 {
		t.Errorf("nets: %d", n)
	}
	attempt := func(peer, xff string) Attempt {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = peer + ":5000"
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return m.NewAttempt(r, "cpm", "acct")
	}
	for _, c := range []struct {
		peer, xff string
		want      bool
	}{
		{"203.0.113.5", "", true},
		{"127.0.0.1", "203.0.113.5", true},
		{"127.0.0.1", "198.51.100.1", false},
		{"192.168.1.2", "", true},
		// A visitor who reaches CPM directly cannot pose as an exempt address.
		{"198.51.100.1", "203.0.113.5", false},
	} {
		if got := attempt(c.peer, c.xff).Exempt; got != c.want {
			t.Errorf("peer %s, forwarded %q: exempt %v, want %v", c.peer, c.xff, got, c.want)
		}
	}

	ex := attempt("203.0.113.5", "")
	other := attempt("198.51.100.9", "")
	if !m.Begin(ex) || !m.Begin(ex) || !m.Begin(other) {
		t.Error("exempt failures counted or blocked")
	}
	if m.Begin(other) {
		t.Error("configured limit of 1 not used")
	}
}

func TestManagerAttempt(t *testing.T) {
	now := time.Now()
	m := testManager(&now)
	for i := range 20 {
		a := Attempt{Client: "ip" + strings.Repeat("x", i), Account: AccountKey(" Bob@Example.com ")}
		if !m.Begin(a) {
			t.Fatalf("blocked after %d failures", i)
		}
	}
	fresh := Attempt{Client: "fresh", Account: AccountKey("bob@example.com")}
	if m.Begin(fresh) {
		t.Fatal("account not blocked over all addresses")
	}
	if len(m.Clients.fails["fresh"]) != 0 {
		t.Error("refused attempt counted for the address")
	}
	m.Succeed(fresh)
	if !m.Begin(fresh) {
		t.Error("success kept the account blocked")
	}
}

// Attempts that run at the same time must not pass the limit together.
func TestBeginParallel(t *testing.T) {
	now := time.Now()
	m := testManager(&now)
	m.SetLimits(Limits{PerClient: 5, PerAccount: 5, Window: time.Minute})
	var passed atomic.Int32
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if m.Begin(Attempt{Client: "ip", Account: "acct"}) {
				passed.Add(1)
			}
		})
	}
	wg.Wait()
	if passed.Load() != 5 {
		t.Errorf("%d attempts passed, want 5", passed.Load())
	}
}
