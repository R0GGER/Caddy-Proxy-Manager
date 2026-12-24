package models

// SetKind is the table backing a named Caddyfile snippet collection.
type SetKind string

const (
	KindHeaderSets SetKind = "header_sets"
	KindSnippets   SetKind = "snippets"
)

func (k SetKind) linkTable() string {
	if k == KindHeaderSets {
		return "host_header_sets"
	}
	return "host_snippets"
}

// Set is a named Caddyfile snippet: a header set or a regular snippet.
// Body holds the inside of the `(name) { ... }` block.
type Set struct {
	ID          int64
	Name        string
	Description string
	Body        string
	ApplyAll    bool
	CreatedAt   int64
	UpdatedAt   int64
	UsageCount  int

	// Badge is shown on the source link of hosts using the set.
	Badge
}

const setCols = `id, name, description, body, apply_all, created_at, updated_at,
	badge_type, badge_text, badge_bg, badge_fg, badge_style, badge_dot_color, badge_dot_animated, badge_icon, badge_light`

func (s *Set) scanFields() []any {
	return []any{&s.ID, &s.Name, &s.Description, &s.Body, &s.ApplyAll, &s.CreatedAt, &s.UpdatedAt,
		&s.BadgeType, &s.BadgeText, &s.BadgeBG, &s.BadgeFG, &s.BadgeStyle, &s.BadgeDotColor, &s.BadgeDotAnimated, &s.BadgeIcon, &s.BadgeLight}
}

func scanSet(row interface{ Scan(...any) error }) (Set, error) {
	var s Set
	err := row.Scan(s.scanFields()...)
	s.Badge = s.Badge.Normalize()
	return s, err
}

func (s *Store) ListSets(kind SetKind) ([]Set, error) {
	rows, err := s.q.Query(`SELECT ` + setCols + `, (SELECT COUNT(*) FROM ` + kind.linkTable() + ` l WHERE l.set_id = t.id)
		FROM ` + string(kind) + ` t ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Set
	for rows.Next() {
		var st Set
		if err := rows.Scan(append(st.scanFields(), &st.UsageCount)...); err != nil {
			return nil, err
		}
		st.Badge = st.Badge.Normalize()
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) GetSet(kind SetKind, id int64) (Set, error) {
	st, err := scanSet(s.q.QueryRow(`SELECT `+setCols+` FROM `+string(kind)+` WHERE id = ?`, id))
	return st, notFound(err)
}

// SetNameTaken reports whether name is used by any header set or snippet
// other than (kind, id). Both end up as `(name)` snippets in one Caddyfile.
func (s *Store) SetNameTaken(name string, kind SetKind, id int64) (bool, error) {
	for _, k := range []SetKind{KindHeaderSets, KindSnippets} {
		var n int
		q := `SELECT COUNT(*) FROM ` + string(k) + ` WHERE name = ?`
		args := []any{name}
		if k == kind {
			q += ` AND id != ?`
			args = append(args, id)
		}
		if err := s.q.QueryRow(q, args...).Scan(&n); err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) SaveSet(kind SetKind, st *Set) error {
	st.UpdatedAt = now()
	if st.ID == 0 {
		st.CreatedAt = st.UpdatedAt
		res, err := s.q.Exec(`INSERT INTO `+string(kind)+` (name, description, body, apply_all, created_at, updated_at,
			badge_type, badge_text, badge_bg, badge_fg, badge_style, badge_dot_color, badge_dot_animated, badge_icon, badge_light)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			st.Name, st.Description, st.Body, boolInt(st.ApplyAll), st.CreatedAt, st.UpdatedAt,
			st.BadgeType, st.BadgeText, st.BadgeBG, st.BadgeFG, st.BadgeStyle, st.BadgeDotColor, boolInt(st.BadgeDotAnimated), st.BadgeIcon, boolInt(st.BadgeLight))
		if err != nil {
			return err
		}
		st.ID, err = res.LastInsertId()
		return err
	}
	_, err := s.q.Exec(`UPDATE `+string(kind)+` SET name = ?, description = ?, body = ?, apply_all = ?, updated_at = ?,
		badge_type = ?, badge_text = ?, badge_bg = ?, badge_fg = ?, badge_style = ?, badge_dot_color = ?, badge_dot_animated = ?, badge_icon = ?, badge_light = ? WHERE id = ?`,
		st.Name, st.Description, st.Body, boolInt(st.ApplyAll), st.UpdatedAt,
		st.BadgeType, st.BadgeText, st.BadgeBG, st.BadgeFG, st.BadgeStyle, st.BadgeDotColor, boolInt(st.BadgeDotAnimated), st.BadgeIcon, boolInt(st.BadgeLight), st.ID)
	return err
}

func (s *Store) DeleteSet(kind SetKind, id int64) error {
	_, err := s.q.Exec(`DELETE FROM `+string(kind)+` WHERE id = ?`, id)
	return err
}
