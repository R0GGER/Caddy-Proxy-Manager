package models

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"
)

// Purposes of a password token.
const (
	// TokenInvite lets a new user choose a password.
	TokenInvite = "invite"
	// TokenReset lets a user who forgot the password choose a new one.
	TokenReset = "reset"
)

// Lifetimes of the password tokens.
const (
	InviteTokenTTL = 7 * 24 * time.Hour
	ResetTokenTTL  = time.Hour
)

// PasswordToken is a stored token; the token itself is only known to the
// person who received the link.
type PasswordToken struct {
	UserID    int64
	Purpose   string
	ExpiresAt int64
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// CreatePasswordToken returns a new token for the user. Earlier tokens of the
// user with the same purpose stop working.
func (s *Store) CreatePasswordToken(userID int64, purpose string, ttl time.Duration) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(buf)
	t := now()
	if _, err := s.q.Exec(`DELETE FROM password_tokens WHERE expires_at <= ? OR (user_id = ? AND purpose = ?)`, t, userID, purpose); err != nil {
		return "", err
	}
	_, err := s.q.Exec(`INSERT INTO password_tokens (token_hash, user_id, purpose, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		hashToken(raw), userID, purpose, t+int64(ttl/time.Second), t)
	return raw, err
}

// LookupPasswordToken returns the token for raw, or ErrNotFound when it does
// not exist or has expired.
func (s *Store) LookupPasswordToken(raw string) (PasswordToken, error) {
	var tok PasswordToken
	if raw == "" {
		return tok, ErrNotFound
	}
	err := s.q.QueryRow(`SELECT user_id, purpose, expires_at FROM password_tokens WHERE token_hash = ? AND expires_at > ?`,
		hashToken(raw), now()).Scan(&tok.UserID, &tok.Purpose, &tok.ExpiresAt)
	return tok, notFound(err)
}

// DeleteUserTokens removes all password tokens of the user.
func (s *Store) DeleteUserTokens(userID int64) error {
	_, err := s.q.Exec(`DELETE FROM password_tokens WHERE user_id = ?`, userID)
	return err
}
