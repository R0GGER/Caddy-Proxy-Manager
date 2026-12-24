package models

import (
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Sort modes of a host list.
const (
	SortName   = "name"
	SortDomain = "domain"
	SortManual = "manual"
	// SortType groups file hosts by browse on or off.
	SortType = "type"
)

// SortModes returns the sort modes a host list offers, the default first.
func SortModes(hostType string) []string {
	modes := []string{SortDomain, SortName, SortManual}
	if hostType == HostFile {
		modes = append(modes, SortType)
	}
	return modes
}

// ColorPreset is a Tabler theme color with its hex value. The hex value is
// stored, because Coloris can't parse Tabler's oklch() variables.
type ColorPreset struct {
	Name string
	Hex  string
}

// SeparatorColors are the swatches of the separator form. A separator can
// have any other #rrggbb color as well, picked with the color picker.
var SeparatorColors = []ColorPreset{
	{"blue", "#066fd1"}, {"azure", "#4299e1"}, {"indigo", "#4263eb"}, {"purple", "#ae3ec9"},
	{"pink", "#d6336c"}, {"red", "#d63939"}, {"orange", "#f76707"}, {"yellow", "#f59f00"},
	{"lime", "#74b816"}, {"green", "#2fb344"}, {"teal", "#0ca678"}, {"cyan", "#17a2b8"},
	{"dark", "#1d273b"},
}

// SeparatorColor returns c as a lowercase #rrggbb color, or "" when c is not
// a hex color or the name of one of the SeparatorColors.
func SeparatorColor(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	for _, p := range SeparatorColors {
		if c == p.Name {
			return p.Hex
		}
	}
	return HexColor(c)
}

// HexColor returns c as a lowercase #rrggbb color, or "" when c is not a
// #rgb or #rrggbb color.
func HexColor(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	if len(c) == 4 && c[0] == '#' {
		c = string([]byte{'#', c[1], c[1], c[2], c[2], c[3], c[3]})
	}
	if len(c) != 7 || c[0] != '#' {
		return ""
	}
	for _, r := range c[1:] {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return ""
		}
	}
	return c
}

// Separator is a labelled row between the hosts of a list in the custom order.
type Separator struct {
	ID       int64
	HostType string
	Position int64
	Label    string
	Color    string
}

func hostTable(hostType string) (string, bool) {
	switch hostType {
	case HostProxy:
		return "proxy_hosts", true
	case HostRedirect:
		return "redirect_hosts", true
	case HostFile:
		return "file_hosts", true
	}
	return "", false
}

// BaseDomain returns the registrable domain (eTLD+1) of a host domain, e.g.
// hibbit.cloud for app.hibbit.cloud. IP addresses and single-label names
// such as localhost yield "".
func BaseDomain(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	d = strings.TrimPrefix(d, "*.")
	d = strings.Trim(d, "[]")
	if d == "" || net.ParseIP(d) != nil || !strings.Contains(d, ".") {
		return ""
	}
	base, err := publicsuffix.EffectiveTLDPlusOne(d)
	if err != nil {
		return d
	}
	return base
}

// SubdomainKey sorts the domains of one base domain: the apex first, then
// the subdomains by their labels from right to left, so x.dev.example.com
// follows dev.example.com.
func SubdomainKey(domain, base string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	sub := strings.TrimSuffix(strings.TrimSuffix(d, base), ".")
	if sub == "" || base == "" {
		return sub
	}
	labels := strings.Split(sub, ".")
	slices.Reverse(labels)
	return strings.Join(labels, ".")
}

// nextPosition is the position after the last host or separator of a list.
func (s *Store) nextPosition(hostType string) (int64, error) {
	table, ok := hostTable(hostType)
	if !ok {
		return 0, ErrNotFound
	}
	var n int64
	err := s.q.QueryRow(`SELECT COALESCE(MAX(p), 0) + 1 FROM (
		SELECT position AS p FROM `+table+`
		UNION ALL SELECT position FROM host_separators WHERE host_type = ?)`, hostType).Scan(&n)
	return n, err
}

const separatorCols = `id, host_type, position, label, color`

func scanSeparator(row interface{ Scan(...any) error }) (Separator, error) {
	var sep Separator
	err := row.Scan(&sep.ID, &sep.HostType, &sep.Position, &sep.Label, &sep.Color)
	if sep.Color = SeparatorColor(sep.Color); sep.Color == "" {
		sep.Color = SeparatorColors[0].Hex
	}
	return sep, err
}

// ListSeparators returns the separators of a host list, or of all lists
// when hostType is "".
func (s *Store) ListSeparators(hostType string) ([]Separator, error) {
	q := `SELECT ` + separatorCols + ` FROM host_separators`
	var args []any
	if hostType != "" {
		q += ` WHERE host_type = ?`
		args = append(args, hostType)
	}
	rows, err := s.q.Query(q+` ORDER BY host_type, position, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Separator
	for rows.Next() {
		sep, err := scanSeparator(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sep)
	}
	return out, rows.Err()
}

func (s *Store) GetSeparator(id int64) (Separator, error) {
	sep, err := scanSeparator(s.q.QueryRow(`SELECT `+separatorCols+` FROM host_separators WHERE id = ?`, id))
	return sep, notFound(err)
}

// SaveSeparator adds a separator at the end of its list, or updates the
// label and color of an existing one.
func (s *Store) SaveSeparator(sep *Separator) error {
	if sep.Color = SeparatorColor(sep.Color); sep.Color == "" {
		sep.Color = SeparatorColors[0].Hex
	}
	if sep.ID > 0 {
		_, err := s.q.Exec(`UPDATE host_separators SET label = ?, color = ? WHERE id = ?`, sep.Label, sep.Color, sep.ID)
		return err
	}
	if sep.Position == 0 {
		var err error
		if sep.Position, err = s.nextPosition(sep.HostType); err != nil {
			return err
		}
	}
	res, err := s.q.Exec(`INSERT INTO host_separators (host_type, position, label, color) VALUES (?, ?, ?, ?)`,
		sep.HostType, sep.Position, sep.Label, sep.Color)
	if err != nil {
		return err
	}
	sep.ID, err = res.LastInsertId()
	return err
}

func (s *Store) DeleteSeparator(id int64) error {
	_, err := s.q.Exec(`DELETE FROM host_separators WHERE id = ?`, id)
	return err
}

// SetHostPosition moves a host to a position in the custom order.
func (s *Store) SetHostPosition(hostType string, id, position int64) error {
	table, ok := hostTable(hostType)
	if !ok {
		return ErrNotFound
	}
	_, err := s.q.Exec(`UPDATE `+table+` SET position = ? WHERE id = ?`, position, id)
	return err
}

// OrderToken names a host ("h:<id>") or separator ("s:<id>") in SaveOrder.
func OrderToken(separator bool, id int64) string {
	if separator {
		return "s:" + strconv.FormatInt(id, 10)
	}
	return "h:" + strconv.FormatInt(id, 10)
}

// SaveOrder stores the custom order of a host list. tokens lists hosts and
// separators top to bottom; items it leaves out move to the end.
func (s *Store) SaveOrder(hostType string, tokens []string) error {
	table, ok := hostTable(hostType)
	if !ok {
		return ErrNotFound
	}
	const offset = 1 << 40
	if _, err := s.q.Exec(`UPDATE ` + table + ` SET position = position + ` + strconv.Itoa(offset)); err != nil {
		return err
	}
	if _, err := s.q.Exec(`UPDATE host_separators SET position = position + `+strconv.Itoa(offset)+` WHERE host_type = ?`, hostType); err != nil {
		return err
	}
	for i, tok := range tokens {
		kind, raw, _ := strings.Cut(tok, ":")
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			continue
		}
		switch kind {
		case "h":
			_, err = s.q.Exec(`UPDATE `+table+` SET position = ? WHERE id = ?`, i+1, id)
		case "s":
			_, err = s.q.Exec(`UPDATE host_separators SET position = ? WHERE id = ? AND host_type = ?`, i+1, id, hostType)
		}
		if err != nil {
			return err
		}
	}
	return s.NormalizeOrder(hostType)
}

// NormalizeOrder numbers the hosts and separators of a list 1..n in their
// current order; on equal positions a separator comes first.
func (s *Store) NormalizeOrder(hostType string) error {
	table, ok := hostTable(hostType)
	if !ok {
		return ErrNotFound
	}
	type item struct {
		sep     bool
		id, pos int64
		domains string
	}
	var items []item
	rows, err := s.q.Query(`SELECT id, position, domains FROM ` + table)
	if err != nil {
		return err
	}
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.pos, &it.domains); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	seps, err := s.ListSeparators(hostType)
	if err != nil {
		return err
	}
	for _, sep := range seps {
		items = append(items, item{sep: true, id: sep.ID, pos: sep.Position})
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.sep != b.sep {
			return a.sep
		}
		if a.domains != b.domains {
			return a.domains < b.domains
		}
		return a.id < b.id
	})
	for i, it := range items {
		pos := int64(i + 1)
		if pos == it.pos {
			continue
		}
		if it.sep {
			_, err = s.q.Exec(`UPDATE host_separators SET position = ? WHERE id = ?`, pos, it.id)
		} else {
			_, err = s.q.Exec(`UPDATE `+table+` SET position = ? WHERE id = ?`, pos, it.id)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
