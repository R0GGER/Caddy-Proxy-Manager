package models

import (
	"net"
	"slices"
	"strings"
	"time"
)

// Auth modes of an access rule.
const (
	AuthNone     = "none"
	AuthUser     = "user"
	AuthPassword = "password"
)

// Satisfy modes: with SatisfyAll a visitor needs an allowed IP and a login,
// with SatisfyAny an allowed IP skips the login and with SatisfyLogin only
// the login counts.
const (
	SatisfyAll   = "all"
	SatisfyAny   = "any"
	SatisfyLogin = "login"
)

// PrivateRanges is the Caddy shortcut for all private IPv4 and IPv6 ranges.
const PrivateRanges = "private_ranges"

// Bounds and default of AccessRule.SessionHours.
const (
	SessionHoursMin     = 1
	SessionHoursMax     = 8760
	SessionHoursDefault = 24
)

// AccessRule limits who can open the hosts that use it: by client IP, by a
// login with a CPM user or by a shared password.
type AccessRule struct {
	ID          int64
	Name        string
	Description string
	AuthMode    string
	// PasswordHash is the bcrypt hash of the shared password (AuthPassword).
	PasswordHash string
	Satisfy      string
	// AllowIPs and DenyIPs hold IP addresses and CIDR ranges, one per line.
	AllowIPs     string
	DenyIPs      string
	SessionHours int
	ApplyAll     bool
	CreatedAt    int64
	UpdatedAt    int64
	// UserIDs and GroupIDs may log in with AuthUser.
	UserIDs  []int64
	GroupIDs []int64
	// UsageCount is the number of hosts linking the rule (ListAccessRules).
	UsageCount int
}

// HasLogin reports whether visitors have to log in.
func (r AccessRule) HasLogin() bool { return r.AuthMode == AuthUser || r.AuthMode == AuthPassword }

// AllowList is empty for a rule where only the login counts.
func (r AccessRule) AllowList() []string {
	if r.HasLogin() && r.Satisfy == SatisfyLogin {
		return nil
	}
	return splitNames(r.AllowIPs)
}
func (r AccessRule) DenyList() []string  { return splitNames(r.DenyIPs) }

// LoginSkippable reports whether an allowed IP opens the host without login.
func (r AccessRule) LoginSkippable() bool {
	return r.HasLogin() && r.Satisfy == SatisfyAny && len(r.AllowList()) > 0
}

// SessionTTL is how long a login stays valid.
func (r AccessRule) SessionTTL() time.Duration {
	h := r.SessionHours
	if h < SessionHoursMin || h > SessionHoursMax {
		h = SessionHoursDefault
	}
	return time.Duration(h) * time.Hour
}

// AllowsUser reports whether the user, a member of groupIDs, may log in.
func (r AccessRule) AllowsUser(u User, groupIDs []int64) bool {
	if r.AuthMode != AuthUser {
		return false
	}
	if slices.Contains(r.UserIDs, u.ID) {
		return true
	}
	for _, g := range groupIDs {
		if slices.Contains(r.GroupIDs, g) {
			return true
		}
	}
	return false
}

// NormalizeIPList checks a list of IP addresses and CIDR ranges and returns it
// in canonical form, one entry per line and without duplicates. bad is the
// first invalid entry.
func NormalizeIPList(raw string) (list string, bad string) {
	var out []string
	for _, e := range splitNames(raw) {
		v := e
		switch {
		case strings.EqualFold(e, PrivateRanges):
			v = PrivateRanges
		case strings.Contains(e, "/"):
			_, n, err := net.ParseCIDR(e)
			if err != nil {
				return "", e
			}
			v = n.String()
		default:
			ip := net.ParseIP(e)
			if ip == nil {
				return "", e
			}
			v = ip.String()
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return strings.Join(out, "\n"), ""
}

const accessRuleCols = `id, name, description, auth_mode, password_hash, satisfy, allow_ips, deny_ips, session_hours, apply_all, created_at, updated_at`

func scanAccessRule(row interface{ Scan(...any) error }) (AccessRule, error) {
	var r AccessRule
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.AuthMode, &r.PasswordHash, &r.Satisfy, &r.AllowIPs, &r.DenyIPs,
		&r.SessionHours, &r.ApplyAll, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

func (s *Store) ListAccessRules() ([]AccessRule, error) {
	rows, err := s.q.Query(`SELECT ` + accessRuleCols + `, (SELECT COUNT(*) FROM host_access_rules h WHERE h.rule_id = t.id)
		FROM access_rules t ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	var out []AccessRule
	for rows.Next() {
		var r AccessRule
		var n int
		err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.AuthMode, &r.PasswordHash, &r.Satisfy, &r.AllowIPs, &r.DenyIPs,
			&r.SessionHours, &r.ApplyAll, &r.CreatedAt, &r.UpdatedAt, &n)
		if err != nil {
			rows.Close()
			return nil, err
		}
		r.UsageCount = n
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := s.loadRuleMembers(&out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetAccessRule(id int64) (AccessRule, error) {
	r, err := scanAccessRule(s.q.QueryRow(`SELECT `+accessRuleCols+` FROM access_rules WHERE id = ?`, id))
	if err != nil {
		return r, notFound(err)
	}
	return r, s.loadRuleMembers(&r)
}

func (s *Store) loadRuleMembers(r *AccessRule) error {
	var err error
	if r.UserIDs, err = s.queryIDs(`SELECT user_id FROM access_rule_users WHERE rule_id = ? ORDER BY user_id`, r.ID); err != nil {
		return err
	}
	r.GroupIDs, err = s.queryIDs(`SELECT group_id FROM access_rule_groups WHERE rule_id = ? ORDER BY group_id`, r.ID)
	return err
}

// AccessRuleNameTaken reports whether another rule than id has this name.
func (s *Store) AccessRuleNameTaken(name string, id int64) (bool, error) {
	var n int
	err := s.q.QueryRow(`SELECT COUNT(*) FROM access_rules WHERE name = ? AND id != ?`, name, id).Scan(&n)
	return n > 0, err
}

// SaveAccessRule stores the rule and replaces its allowed users and groups.
func (s *Store) SaveAccessRule(r *AccessRule) error {
	r.UpdatedAt = now()
	if r.ID == 0 {
		r.CreatedAt = r.UpdatedAt
		res, err := s.q.Exec(`INSERT INTO access_rules (name, description, auth_mode, password_hash, satisfy, allow_ips, deny_ips,
			session_hours, apply_all, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Name, r.Description, r.AuthMode, r.PasswordHash, r.Satisfy, r.AllowIPs, r.DenyIPs,
			r.SessionHours, boolInt(r.ApplyAll), r.CreatedAt, r.UpdatedAt)
		if err != nil {
			return err
		}
		if r.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	} else if _, err := s.q.Exec(`UPDATE access_rules SET name = ?, description = ?, auth_mode = ?, password_hash = ?, satisfy = ?,
		allow_ips = ?, deny_ips = ?, session_hours = ?, apply_all = ?, updated_at = ? WHERE id = ?`,
		r.Name, r.Description, r.AuthMode, r.PasswordHash, r.Satisfy, r.AllowIPs, r.DenyIPs,
		r.SessionHours, boolInt(r.ApplyAll), r.UpdatedAt, r.ID); err != nil {
		return err
	}
	for _, table := range []string{"access_rule_users", "access_rule_groups"} {
		if _, err := s.q.Exec(`DELETE FROM `+table+` WHERE rule_id = ?`, r.ID); err != nil {
			return err
		}
	}
	for _, uid := range r.UserIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO access_rule_users (rule_id, user_id) SELECT ?, id FROM users WHERE id = ?`, r.ID, uid); err != nil {
			return err
		}
	}
	for _, gid := range r.GroupIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO access_rule_groups (rule_id, group_id) SELECT ?, id FROM user_groups WHERE id = ?`, r.ID, gid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteAccessRule(id int64) error {
	_, err := s.q.Exec(`DELETE FROM access_rules WHERE id = ?`, id)
	return err
}

// AccessRuleUsage returns the hosts that link each access rule.
func (s *Store) AccessRuleUsage() (map[int64][]HostRef, error) {
	rows, err := s.q.Query(`
		SELECT h.rule_id, h.host_type, h.host_id, COALESCE(p.domains, r.domains, f.domains, ''), COALESCE(p.enabled, r.enabled, f.enabled, 0)
		FROM host_access_rules h
		LEFT JOIN proxy_hosts p ON h.host_type = 'proxy' AND p.id = h.host_id
		LEFT JOIN redirect_hosts r ON h.host_type = 'redirect' AND r.id = h.host_id
		LEFT JOIN file_hosts f ON h.host_type = 'file' AND f.id = h.host_id
		ORDER BY h.host_type, h.host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]HostRef{}
	for rows.Next() {
		var id int64
		var h HostRef
		if err := rows.Scan(&id, &h.Type, &h.ID, &h.Domains, &h.Enabled); err != nil {
			return nil, err
		}
		out[id] = append(out[id], h)
	}
	return out, rows.Err()
}
