package models

type User struct {
	ID           int64
	Email        string
	Name         string
	PasswordHash string
	IsAdmin      bool
	CreatedAt    int64
	// Language is the UI language code; empty follows the browser.
	Language string
	// Theme is "light", "dark", or empty to follow the system preference.
	Theme string
}

const userCols = `id, email, name, password_hash, is_admin, created_at, language, theme`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.IsAdmin, &u.CreatedAt, &u.Language, &u.Theme)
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
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) GetUser(id int64) (User, error) {
	u, err := scanUser(s.q.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
	return u, notFound(err)
}

func (s *Store) GetUserByEmail(email string) (User, error) {
	u, err := scanUser(s.q.QueryRow(`SELECT `+userCols+` FROM users WHERE email = ?`, email))
	return u, notFound(err)
}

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
	_, err := s.q.Exec(`UPDATE users SET email = ?, name = ?, password_hash = ?, is_admin = ?, language = ?, theme = ? WHERE id = ?`,
		u.Email, u.Name, u.PasswordHash, boolInt(u.IsAdmin), u.Language, u.Theme, u.ID)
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

func (s *Store) DeleteUser(id int64) error {
	_, err := s.q.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}
