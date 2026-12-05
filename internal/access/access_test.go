package access

import (
	"net/http/httptest"
	"strings"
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
	rule := models.AccessRule{ID: 3, AuthMode: models.AuthPassword, SessionHours: 2}
	s := m.NewSession(rule, 0, "hash")
	v := m.Encode(s)

	got, ok := m.Decode(v)
	if !ok || got != s || got.Expires != now.Add(2*time.Hour).Unix() {
		t.Fatalf("decode: %+v %v", got, ok)
	}
	payload, _, _ := strings.Cut(v, ".")
	if _, ok := m.Decode(payload + ".sig:other"); ok {
		t.Error("bad signature accepted")
	}
	if _, ok := m.Decode(payload); ok {
		t.Error("unsigned value accepted")
	}
	now = now.Add(2*time.Hour + time.Second)
	if _, ok := m.Decode(v); ok {
		t.Error("expired session accepted")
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
	if _, ok := m.Check(r, nil, rule); ok {
		t.Error("request without cookie passed")
	}
	r.Header.Set("Cookie", CookieName+"="+m.Encode(m.NewSession(rule, 0, "h1")))
	if _, ok := m.Check(r, nil, rule); !ok {
		t.Error("valid session rejected")
	}
	other := rule
	other.ID = 2
	if _, ok := m.Check(r, nil, other); ok {
		t.Error("session of another rule accepted")
	}
	rule.PasswordHash = "h2"
	if _, ok := m.Check(r, nil, rule); ok {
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
	r.Header.Set("X-Forwarded-For", "garbage")
	if got := ClientIP(r); got != "127.0.0.1" {
		t.Errorf("invalid forwarded: %s", got)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for range 3 {
		if l.Blocked("ip") {
			t.Fatal("blocked too early")
		}
		l.Fail("ip")
	}
	if !l.Blocked("ip") || l.Blocked("other") {
		t.Fatal("limit not per key")
	}
	now = now.Add(time.Minute + time.Second)
	if l.Blocked("ip") {
		t.Error("window did not slide")
	}
	l.Fail("ip")
	l.Reset("ip")
	if len(l.fails) != 0 {
		t.Error("reset kept failures")
	}
}
