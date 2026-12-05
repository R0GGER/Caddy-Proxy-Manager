package models

// Group is a named set of users that access rules can allow at once.
type Group struct {
	ID          int64
	Name        string
	Description string
	CreatedAt   int64
	// MemberIDs is filled by ListGroups and GetGroup.
	MemberIDs []int64
}

const groupCols = `id, name, description, created_at`

func scanGroup(row interface{ Scan(...any) error }) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt)
	return g, err
}

func (s *Store) ListGroups() ([]Group, error) {
	rows, err := s.q.Query(`SELECT ` + groupCols + ` FROM user_groups ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	var out []Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].MemberIDs, err = s.groupMembers(out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetGroup(id int64) (Group, error) {
	g, err := scanGroup(s.q.QueryRow(`SELECT `+groupCols+` FROM user_groups WHERE id = ?`, id))
	if err != nil {
		return g, notFound(err)
	}
	g.MemberIDs, err = s.groupMembers(id)
	return g, err
}

func (s *Store) groupMembers(id int64) ([]int64, error) {
	return s.queryIDs(`SELECT user_id FROM user_group_members WHERE group_id = ? ORDER BY user_id`, id)
}

// GroupNameTaken reports whether another group than id has this name.
func (s *Store) GroupNameTaken(name string, id int64) (bool, error) {
	var n int
	err := s.q.QueryRow(`SELECT COUNT(*) FROM user_groups WHERE name = ? AND id != ?`, name, id).Scan(&n)
	return n > 0, err
}

// SaveGroup stores the group and replaces its members.
func (s *Store) SaveGroup(g *Group) error {
	if g.ID == 0 {
		g.CreatedAt = now()
		res, err := s.q.Exec(`INSERT INTO user_groups (name, description, created_at) VALUES (?, ?, ?)`, g.Name, g.Description, g.CreatedAt)
		if err != nil {
			return err
		}
		if g.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	} else if _, err := s.q.Exec(`UPDATE user_groups SET name = ?, description = ? WHERE id = ?`, g.Name, g.Description, g.ID); err != nil {
		return err
	}
	if _, err := s.q.Exec(`DELETE FROM user_group_members WHERE group_id = ?`, g.ID); err != nil {
		return err
	}
	for _, uid := range g.MemberIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO user_group_members (group_id, user_id)
			SELECT ?, id FROM users WHERE id = ?`, g.ID, uid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteGroup(id int64) error {
	_, err := s.q.Exec(`DELETE FROM user_groups WHERE id = ?`, id)
	return err
}
