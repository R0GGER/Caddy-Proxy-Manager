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

	// Badge shown on the source link of hosts using the set: a text badge
	// (empty text means none) or a coloured dot, with BadgeText as its tooltip.
	BadgeType        string
	BadgeText        string
	BadgeBG          string
	BadgeFG          string
	BadgeStyle       string
	BadgeDotColor    string
	BadgeDotAnimated bool
}

// Badge types.
const (
	BadgeTypeText = "text"
	BadgeTypeDot  = "dot"
)

// Badge styles: a notification sits on the top-right corner of the link,
// an inline badge follows the link text.
const (
	BadgeNotification = "notification"
	BadgeInline       = "inline"
)

// IsDot reports whether the badge is a coloured dot rather than text.
func (s Set) IsDot() bool { return s.BadgeType == BadgeTypeDot }

// HasBadge reports whether a badge is shown for the set.
func (s Set) HasBadge() bool {
	if s.IsDot() {
		return s.BadgeDotColor != ""
	}
	return s.BadgeText != ""
}

// BadgeColors are the Tabler palette colours a badge can use.
var BadgeColors = []string{"blue", "azure", "indigo", "purple", "pink", "red", "orange", "yellow", "lime", "green", "teal", "cyan"}

// BadgeBGClasses and BadgeFGClasses list the allowed background and text classes.
var BadgeBGClasses, BadgeFGClasses = badgeClasses()

func badgeClasses() (bg, fg []string) {
	fg = []string{"text-white", "text-dark"}
	for _, c := range BadgeColors {
		bg = append(bg, "bg-"+c)
	}
	for _, c := range BadgeColors {
		bg = append(bg, "bg-"+c+"-lt")
	}
	for _, c := range BadgeColors {
		fg = append(fg, "text-"+c+"-fg")
	}
	for _, c := range BadgeColors {
		fg = append(fg, "text-"+c)
	}
	return bg, fg
}

// BadgeClass returns the CSS classes of the badge span.
func (s Set) BadgeClass() string {
	if s.IsDot() {
		cls := "status-dot status-" + s.BadgeDotColor
		if s.BadgeDotAnimated {
			cls += " status-dot-animated"
		}
		if s.BadgeStyle != BadgeInline {
			cls += " badge-notification"
		}
		return cls
	}
	cls := "badge"
	if s.BadgeBG != "" {
		cls += " " + s.BadgeBG
	}
	if s.BadgeFG != "" {
		cls += " " + s.BadgeFG
	}
	if s.BadgeStyle != BadgeInline {
		cls += " badge-notification"
	}
	return cls
}

const setCols = `id, name, description, body, apply_all, created_at, updated_at,
	badge_type, badge_text, badge_bg, badge_fg, badge_style, badge_dot_color, badge_dot_animated`

func (s *Set) scanFields() []any {
	return []any{&s.ID, &s.Name, &s.Description, &s.Body, &s.ApplyAll, &s.CreatedAt, &s.UpdatedAt,
		&s.BadgeType, &s.BadgeText, &s.BadgeBG, &s.BadgeFG, &s.BadgeStyle, &s.BadgeDotColor, &s.BadgeDotAnimated}
}

func scanSet(row interface{ Scan(...any) error }) (Set, error) {
	var s Set
	err := row.Scan(s.scanFields()...)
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
			badge_type, badge_text, badge_bg, badge_fg, badge_style, badge_dot_color, badge_dot_animated)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			st.Name, st.Description, st.Body, boolInt(st.ApplyAll), st.CreatedAt, st.UpdatedAt,
			st.BadgeType, st.BadgeText, st.BadgeBG, st.BadgeFG, st.BadgeStyle, st.BadgeDotColor, boolInt(st.BadgeDotAnimated))
		if err != nil {
			return err
		}
		st.ID, err = res.LastInsertId()
		return err
	}
	_, err := s.q.Exec(`UPDATE `+string(kind)+` SET name = ?, description = ?, body = ?, apply_all = ?, updated_at = ?,
		badge_type = ?, badge_text = ?, badge_bg = ?, badge_fg = ?, badge_style = ?, badge_dot_color = ?, badge_dot_animated = ? WHERE id = ?`,
		st.Name, st.Description, st.Body, boolInt(st.ApplyAll), st.UpdatedAt,
		st.BadgeType, st.BadgeText, st.BadgeBG, st.BadgeFG, st.BadgeStyle, st.BadgeDotColor, boolInt(st.BadgeDotAnimated), st.ID)
	return err
}

func (s *Store) DeleteSet(kind SetKind, id int64) error {
	_, err := s.q.Exec(`DELETE FROM `+string(kind)+` WHERE id = ?`, id)
	return err
}
