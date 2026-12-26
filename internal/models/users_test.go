package models

import "testing"

// Sessions from before SessionEpoch existed are tied to the password hash
// alone, so they must stay valid until the first revocation.
func TestSessionKey(t *testing.T) {
	u := User{PasswordHash: "hash"}
	if got := u.SessionKey(); got != "hash" {
		t.Errorf("without revocations: %q", got)
	}
	seen := map[string]bool{u.SessionKey(): true}
	for range 3 {
		u.SessionEpoch++
		if seen[u.SessionKey()] {
			t.Errorf("epoch %d repeats the key %q", u.SessionEpoch, u.SessionKey())
		}
		seen[u.SessionKey()] = true
	}
}
