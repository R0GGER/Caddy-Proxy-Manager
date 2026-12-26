package models

import "strconv"

type User struct {
	ID           int64
	Email        string
	Name         string
	PasswordHash string
	// IsAdmin gives access to CPM itself; other users can only log in to hosts
	// protected by an access rule that allows them.
	IsAdmin   bool
	CreatedAt int64
	// Language is the UI language code; empty follows the browser.
	Language string
	// Theme is "light", "dark", or empty to follow the system preference.
	Theme string
	// HostSort is the sort mode per host list as JSON, e.g. {"proxy":"domain"};
	// SaveUser leaves it alone, SetUserHostSort writes it.
	HostSort string
	// SessionEpoch counts how often the sessions of the user were revoked;
	// SaveUser leaves it alone, RevokeUserSessions raises it.
	SessionEpoch int64
	// GroupIDs are the groups the user is a member of; only filled by
	// ListUsers and GetUserGroupIDs.
	GroupIDs []int64
}

// DisplayName is the name of the user, or the email address without one.
func (u User) DisplayName() string {
	if u.Name != "" {
		return u.Name
	}
	return u.Email
}

// SessionKey is what the sessions of the user are tied to: a new password or
// revoking the sessions changes it. Without revocations it is the password
// hash alone, so sessions from before SessionEpoch existed stay valid.
func (u User) SessionKey() string {
	if u.SessionEpoch == 0 {
		return u.PasswordHash
	}
	return u.PasswordHash + "|" + strconv.FormatInt(u.SessionEpoch, 10)
}

// The column can_login is no longer used.
const userCols = `id, email, name, password_hash, is_admin, created_at, language, theme, host_sort, session_epoch`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.IsAdmin, &u.CreatedAt, &u.Language, &u.Theme, &u.HostSort, &u.SessionEpoch)
	return u, err
}

func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.q.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CountAdmins() (int, error) {
	var n int
	err := s.q.QueryRow(`SELECT COUNT(*) FROM users WHERE is_admin = 1`).Scan(&n)
	return n, err
}

func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.q.Query(`SELECT ` + userCols + ` FROM users ORDER BY email`)
	if err != nil {
		return nil, err
	}
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].GroupIDs, err = s.GetUserGroupIDs(out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetUser(id int64) (User, error) {
	u, err := scanUser(s.q.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
	return u, notFound(err)
}

func (s *Store) GetUserByEmail(email string) (User, error) {
	u, err := scanUser(s.q.QueryRow(`SELECT `+userCols+` FROM users WHERE email = ?`, email))
	return u, notFound(err)
}

// SaveUser stores the user. A new password, email address or role withdraws the
// invitation and reset links sent before it.
func (s *Store) SaveUser(u *User) error {
	if u.ID == 0 {
		u.CreatedAt = now()
		res, err := s.q.Exec(`INSERT INTO users (email, name, password_hash, is_admin, created_at, language, theme) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			u.Email, u.Name, u.PasswordHash, boolInt(u.IsAdmin), u.CreatedAt, u.Language, u.Theme)
		if err != nil {
			return err
		}
		u.ID, err = res.LastInsertId()
		return err
	}
	if _, err := s.q.Exec(`DELETE FROM password_tokens WHERE user_id = ? AND EXISTS (SELECT 1 FROM users
		WHERE id = ? AND (email != ? OR password_hash != ? OR is_admin != ?))`,
		u.ID, u.ID, u.Email, u.PasswordHash, boolInt(u.IsAdmin)); err != nil {
		return err
	}
	_, err := s.q.Exec(`UPDATE users SET email = ?, name = ?, password_hash = ?, is_admin = ?, language = ?, theme = ? WHERE id = ?`,
		u.Email, u.Name, u.PasswordHash, boolInt(u.IsAdmin), u.Language, u.Theme, u.ID)
	return err
}

// SetUserPassword stores a new password hash; the password tokens of the
// user stop working.
func (s *Store) SetUserPassword(id int64, hash string) error {
	if _, err := s.q.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
		return err
	}
	return s.DeleteUserTokens(id)
}

// RevokeUserSessions ends all sessions of the user, in CPM and on protected
// hosts.
func (s *Store) RevokeUserSessions(id int64) error {
	_, err := s.q.Exec(`UPDATE users SET session_epoch = session_epoch + 1 WHERE id = ?`, id)
	return err
}

func (s *Store) SetUserLanguage(id int64, lang string) error {
	_, err := s.q.Exec(`UPDATE users SET language = ? WHERE id = ?`, lang, id)
	return err
}

func (s *Store) SetUserTheme(id int64, theme string) error {
	_, err := s.q.Exec(`UPDATE users SET theme = ? WHERE id = ?`, theme, id)
	return err
}

func (s *Store) SetUserHostSort(id int64, hostSort string) error {
	_, err := s.q.Exec(`UPDATE users SET host_sort = ? WHERE id = ?`, hostSort, id)
	return err
}

func (s *Store) DeleteUser(id int64) error {
	_, err := s.q.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// GetUserGroupIDs returns the groups the user is a member of.
func (s *Store) GetUserGroupIDs(userID int64) ([]int64, error) {
	return s.queryIDs(`SELECT group_id FROM user_group_members WHERE user_id = ? ORDER BY group_id`, userID)
}

// SetUserGroups replaces the group memberships of a user.
func (s *Store) SetUserGroups(userID int64, groupIDs []int64) error {
	if _, err := s.q.Exec(`DELETE FROM user_group_members WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, gid := range groupIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO user_group_members (group_id, user_id)
			SELECT id, ? FROM user_groups WHERE id = ?`, userID, gid); err != nil {
			return err
		}
	}
	return nil
}
