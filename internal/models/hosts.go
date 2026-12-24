package models

import (
	"database/sql"
	"errors"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	HostProxy    = "proxy"
	HostRedirect = "redirect"
	HostFile     = "file"
)

// HostLinks holds the header sets, snippets and per-host plugins enabled for a
// host, plus the apply-to-all ones that are switched off for it.
type HostLinks struct {
	HeaderSetIDs []int64
	SnippetIDs   []int64
	Plugins      []string

	ExcludedHeaderSetIDs []int64
	ExcludedSnippetIDs   []int64
	ExcludedPlugins      []string

	// CertificateID is the custom certificate of the host; 0 means Caddy
	// manages the certificate itself (ACME).
	CertificateID int64

	AccessRuleIDs         []int64
	ExcludedAccessRuleIDs []int64

	// SessionHours is the session length of the login, one of
	// SessionChoices; 0 means the global setting.
	SessionHours int
	// SessionRemember is RememberOn or RememberOff; "" means the global setting.
	SessionRemember string

	// Badge is shown on the source link of the host, before snippet badges.
	Badge Badge
}

// Values of HostLinks.SessionRemember.
const (
	RememberOn  = "on"
	RememberOff = "off"
)

// AccessSession returns the session length of the login of the host and
// whether its login page offers "remember me", falling back to st.
func (l HostLinks) AccessSession(st Settings) (time.Duration, bool) {
	dur, remember := st.AccessSession()
	if ValidSessionHours(l.SessionHours) {
		dur = time.Duration(l.SessionHours) * time.Hour
	}
	switch l.SessionRemember {
	case RememberOn:
		remember = true
	case RememberOff:
		remember = false
	}
	return dur, remember
}

func (l HostLinks) HasAccessRule(id int64) bool { return slices.Contains(l.AccessRuleIDs, id) }

// UsesAccessRule reports whether the access rule protects the host.
func (l HostLinks) UsesAccessRule(r AccessRule) bool {
	if r.ApplyAll {
		return !slices.Contains(l.ExcludedAccessRuleIDs, r.ID)
	}
	return l.HasAccessRule(r.ID)
}

func (l HostLinks) HasHeaderSet(id int64) bool { return slices.Contains(l.HeaderSetIDs, id) }
func (l HostLinks) HasSnippet(id int64) bool   { return slices.Contains(l.SnippetIDs, id) }
func (l HostLinks) HasPlugin(key string) bool  { return slices.Contains(l.Plugins, key) }

// UsesHeaderSet reports whether the header set is active on the host: an
// apply-to-all set unless excluded, any other set when linked.
func (l HostLinks) UsesHeaderSet(st Set) bool {
	if st.ApplyAll {
		return !slices.Contains(l.ExcludedHeaderSetIDs, st.ID)
	}
	return l.HasHeaderSet(st.ID)
}

func (l HostLinks) UsesSnippet(st Set) bool {
	if st.ApplyAll {
		return !slices.Contains(l.ExcludedSnippetIDs, st.ID)
	}
	return l.HasSnippet(st.ID)
}

func (l HostLinks) UsesPlugin(key string, applyAll bool) bool {
	if applyAll {
		return !slices.Contains(l.ExcludedPlugins, key)
	}
	return l.HasPlugin(key)
}

type ProxyHost struct {
	ID             int64
	Domains        string
	Scheme         string // auto, http, https
	UpstreamScheme string // http, https, https_insecure
	Destination    string
	Enabled        bool
	ExtraConfig    string
	// Position is the place in the custom order of the host list.
	Position  int64
	CreatedAt int64
	UpdatedAt int64
	HostLinks
}

func (h ProxyHost) DomainList() []string { return SplitList(h.Domains) }

// DestinationURL is the upstream as a URL that can be opened in a browser.
func (h ProxyHost) DestinationURL() string {
	if h.UpstreamScheme == "http" {
		return "http://" + h.Destination
	}
	return "https://" + h.Destination
}

type RedirectHost struct {
	ID            int64
	Domains       string
	Scheme        string // auto, http, https
	ForwardScheme string // auto, http, https
	Target        string
	StatusCode    int
	PreservePath  bool
	Enabled       bool
	Position      int64
	CreatedAt     int64
	UpdatedAt     int64
	HostLinks
}

func (h RedirectHost) DomainList() []string { return SplitList(h.Domains) }

// TargetURL is the redirect target as a URL that can be opened in a browser;
// the "auto" forward scheme opens as https.
func (h RedirectHost) TargetURL() string {
	if strings.Contains(h.Target, "://") {
		return h.Target
	}
	if h.ForwardScheme == "http" {
		return "http://" + h.Target
	}
	return "https://" + h.Target
}

// TargetLabel shows the redirect target with "{scheme}" for the auto forward scheme.
func (h RedirectHost) TargetLabel() string {
	if h.ForwardScheme == "auto" && !strings.Contains(h.Target, "://") {
		return "{scheme}://" + h.Target
	}
	return h.TargetURL()
}

type FileHost struct {
	ID      int64
	Domains string
	Scheme  string // auto, http, https
	// Folder is the directory below the file server root that is served.
	Folder  string
	Browse  bool
	Enabled bool
	FileHostOptions
	Position  int64
	CreatedAt int64
	UpdatedAt int64
	HostLinks
}

// FileHostOptions are the optional file_server settings of a file host; the
// zero value leaves every Caddy default in place.
type FileHostOptions struct {
	Hide                 string // paths/globs, separated by whitespace or commas
	IndexFiles           string // index file names, separated by whitespace or commas
	DisableCanonicalURIs bool

	// Directory listing (browse) only.
	RevealSymlinks bool
	SortBy         string // "", name, namedirfirst, size, time
	SortOrder      string // "", asc, desc
	FileLimit      int
	Layout         string // "", list, grid
	PageLimit      int
	// Template replaces the listing page with a CPM template; "" keeps
	// Caddy's own listing. Valid values are in FileTemplates.
	Template string
}

// FileTemplates are the listing templates a file host can use.
var FileTemplates = []string{"gallery", "wiki"}

// ValidFileTemplate reports whether t is "" or one of FileTemplates.
func ValidFileTemplate(t string) bool { return t == "" || slices.Contains(FileTemplates, t) }

// ActiveTemplate returns the template that is in effect: templates read the
// listing as JSON, so they only apply with browse on.
func (h FileHost) ActiveTemplate() string {
	if !h.Browse || !ValidFileTemplate(h.Template) {
		return ""
	}
	return h.Template
}

func (h FileHost) DomainList() []string { return SplitList(h.Domains) }

var folderRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// ValidFolder reports whether folder is a relative path below the file server
// root that does not escape it and is not the template or plugin folder.
func ValidFolder(folder string) bool {
	if !folderRe.MatchString(folder) {
		return false
	}
	segs := strings.Split(folder, "/")
	for _, seg := range segs {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return !strings.EqualFold(segs[0], TemplateAssetsDir) && !strings.EqualFold(segs[0], PluginAssetsDir)
}

// HideList and IndexList keep the case of the names: file names are case
// sensitive, unlike domains.
func (o FileHostOptions) HideList() []string  { return splitNames(o.Hide) }
func (o FileHostOptions) IndexList() []string { return splitNames(o.IndexFiles) }

func splitNames(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == ';'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// ---- proxy hosts ----

const proxyCols = `id, domains, scheme, upstream_scheme, destination, enabled, extra_config, position, created_at, updated_at`

func scanProxy(row interface{ Scan(...any) error }) (ProxyHost, error) {
	var h ProxyHost
	err := row.Scan(&h.ID, &h.Domains, &h.Scheme, &h.UpstreamScheme, &h.Destination, &h.Enabled, &h.ExtraConfig, &h.Position, &h.CreatedAt, &h.UpdatedAt)
	return h, err
}

func (s *Store) ListProxyHosts() ([]ProxyHost, error) {
	rows, err := s.q.Query(`SELECT ` + proxyCols + ` FROM proxy_hosts ORDER BY domains`)
	if err != nil {
		return nil, err
	}
	var out []ProxyHost
	for rows.Next() {
		h, err := scanProxy(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].HostLinks, err = s.loadLinks(HostProxy, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetProxyHost(id int64) (ProxyHost, error) {
	h, err := scanProxy(s.q.QueryRow(`SELECT `+proxyCols+` FROM proxy_hosts WHERE id = ?`, id))
	if err != nil {
		return h, notFound(err)
	}
	h.HostLinks, err = s.loadLinks(HostProxy, id)
	return h, err
}

func (s *Store) SaveProxyHost(h *ProxyHost) error {
	h.UpdatedAt = now()
	if h.ID == 0 {
		h.CreatedAt = h.UpdatedAt
		var err error
		if h.Position, err = s.nextPosition(HostProxy); err != nil {
			return err
		}
		res, err := s.q.Exec(`INSERT INTO proxy_hosts (domains, scheme, upstream_scheme, destination, enabled, extra_config, position, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			h.Domains, h.Scheme, h.UpstreamScheme, h.Destination, boolInt(h.Enabled), h.ExtraConfig, h.Position, h.CreatedAt, h.UpdatedAt)
		if err != nil {
			return err
		}
		if h.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	} else {
		if _, err := s.q.Exec(`UPDATE proxy_hosts SET domains = ?, scheme = ?, upstream_scheme = ?, destination = ?, enabled = ?, extra_config = ?, updated_at = ? WHERE id = ?`,
			h.Domains, h.Scheme, h.UpstreamScheme, h.Destination, boolInt(h.Enabled), h.ExtraConfig, h.UpdatedAt, h.ID); err != nil {
			return err
		}
	}
	return s.saveLinks(HostProxy, h.ID, h.HostLinks)
}

func (s *Store) SetProxyHostEnabled(id int64, enabled bool) error {
	_, err := s.q.Exec(`UPDATE proxy_hosts SET enabled = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), now(), id)
	return err
}

func (s *Store) DeleteProxyHost(id int64) error {
	if _, err := s.q.Exec(`DELETE FROM proxy_hosts WHERE id = ?`, id); err != nil {
		return err
	}
	return s.deleteLinks(HostProxy, id)
}

// ---- redirect hosts ----

const redirectCols = `id, domains, scheme, forward_scheme, target, status_code, preserve_path, enabled, position, created_at, updated_at`

func scanRedirect(row interface{ Scan(...any) error }) (RedirectHost, error) {
	var h RedirectHost
	err := row.Scan(&h.ID, &h.Domains, &h.Scheme, &h.ForwardScheme, &h.Target, &h.StatusCode, &h.PreservePath, &h.Enabled, &h.Position, &h.CreatedAt, &h.UpdatedAt)
	return h, err
}

func (s *Store) ListRedirectHosts() ([]RedirectHost, error) {
	rows, err := s.q.Query(`SELECT ` + redirectCols + ` FROM redirect_hosts ORDER BY domains`)
	if err != nil {
		return nil, err
	}
	var out []RedirectHost
	for rows.Next() {
		h, err := scanRedirect(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].HostLinks, err = s.loadLinks(HostRedirect, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetRedirectHost(id int64) (RedirectHost, error) {
	h, err := scanRedirect(s.q.QueryRow(`SELECT `+redirectCols+` FROM redirect_hosts WHERE id = ?`, id))
	if err != nil {
		return h, notFound(err)
	}
	h.HostLinks, err = s.loadLinks(HostRedirect, id)
	return h, err
}

func (s *Store) SaveRedirectHost(h *RedirectHost) error {
	h.UpdatedAt = now()
	if h.ID == 0 {
		h.CreatedAt = h.UpdatedAt
		var err error
		if h.Position, err = s.nextPosition(HostRedirect); err != nil {
			return err
		}
		res, err := s.q.Exec(`INSERT INTO redirect_hosts (domains, scheme, forward_scheme, target, status_code, preserve_path, enabled, position, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			h.Domains, h.Scheme, h.ForwardScheme, h.Target, h.StatusCode, boolInt(h.PreservePath), boolInt(h.Enabled), h.Position, h.CreatedAt, h.UpdatedAt)
		if err != nil {
			return err
		}
		if h.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	} else {
		if _, err := s.q.Exec(`UPDATE redirect_hosts SET domains = ?, scheme = ?, forward_scheme = ?, target = ?, status_code = ?, preserve_path = ?, enabled = ?, updated_at = ? WHERE id = ?`,
			h.Domains, h.Scheme, h.ForwardScheme, h.Target, h.StatusCode, boolInt(h.PreservePath), boolInt(h.Enabled), h.UpdatedAt, h.ID); err != nil {
			return err
		}
	}
	return s.saveLinks(HostRedirect, h.ID, h.HostLinks)
}

func (s *Store) SetRedirectHostEnabled(id int64, enabled bool) error {
	_, err := s.q.Exec(`UPDATE redirect_hosts SET enabled = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), now(), id)
	return err
}

func (s *Store) DeleteRedirectHost(id int64) error {
	if _, err := s.q.Exec(`DELETE FROM redirect_hosts WHERE id = ?`, id); err != nil {
		return err
	}
	return s.deleteLinks(HostRedirect, id)
}

// ---- file hosts ----

const fileCols = `id, domains, scheme, folder, browse, enabled, hide, index_files, disable_canonical_uris,
	reveal_symlinks, sort_by, sort_order, file_limit, layout, page_limit, template, position, created_at, updated_at`

func scanFile(row interface{ Scan(...any) error }) (FileHost, error) {
	var h FileHost
	o := &h.FileHostOptions
	err := row.Scan(&h.ID, &h.Domains, &h.Scheme, &h.Folder, &h.Browse, &h.Enabled, &o.Hide, &o.IndexFiles, &o.DisableCanonicalURIs,
		&o.RevealSymlinks, &o.SortBy, &o.SortOrder, &o.FileLimit, &o.Layout, &o.PageLimit, &o.Template, &h.Position, &h.CreatedAt, &h.UpdatedAt)
	return h, err
}

func (s *Store) ListFileHosts() ([]FileHost, error) {
	rows, err := s.q.Query(`SELECT ` + fileCols + ` FROM file_hosts ORDER BY domains`)
	if err != nil {
		return nil, err
	}
	var out []FileHost
	for rows.Next() {
		h, err := scanFile(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].HostLinks, err = s.loadLinks(HostFile, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetFileHost(id int64) (FileHost, error) {
	h, err := scanFile(s.q.QueryRow(`SELECT `+fileCols+` FROM file_hosts WHERE id = ?`, id))
	if err != nil {
		return h, notFound(err)
	}
	h.HostLinks, err = s.loadLinks(HostFile, id)
	return h, err
}

func (s *Store) SaveFileHost(h *FileHost) error {
	o := h.FileHostOptions
	h.UpdatedAt = now()
	if h.ID == 0 {
		h.CreatedAt = h.UpdatedAt
		var err error
		if h.Position, err = s.nextPosition(HostFile); err != nil {
			return err
		}
		res, err := s.q.Exec(`INSERT INTO file_hosts (domains, scheme, folder, browse, enabled, hide, index_files,
			disable_canonical_uris, reveal_symlinks, sort_by, sort_order, file_limit, layout, page_limit, template, position, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			h.Domains, h.Scheme, h.Folder, boolInt(h.Browse), boolInt(h.Enabled), o.Hide, o.IndexFiles,
			boolInt(o.DisableCanonicalURIs), boolInt(o.RevealSymlinks), o.SortBy, o.SortOrder, o.FileLimit, o.Layout, o.PageLimit,
			o.Template, h.Position, h.CreatedAt, h.UpdatedAt)
		if err != nil {
			return err
		}
		if h.ID, err = res.LastInsertId(); err != nil {
			return err
		}
	} else {
		if _, err := s.q.Exec(`UPDATE file_hosts SET domains = ?, scheme = ?, folder = ?, browse = ?, enabled = ?,
			hide = ?, index_files = ?, disable_canonical_uris = ?, reveal_symlinks = ?, sort_by = ?, sort_order = ?,
			file_limit = ?, layout = ?, page_limit = ?, template = ?, updated_at = ? WHERE id = ?`,
			h.Domains, h.Scheme, h.Folder, boolInt(h.Browse), boolInt(h.Enabled),
			o.Hide, o.IndexFiles, boolInt(o.DisableCanonicalURIs), boolInt(o.RevealSymlinks), o.SortBy, o.SortOrder,
			o.FileLimit, o.Layout, o.PageLimit, o.Template, h.UpdatedAt, h.ID); err != nil {
			return err
		}
	}
	return s.saveLinks(HostFile, h.ID, h.HostLinks)
}

func (s *Store) SetFileHostEnabled(id int64, enabled bool) error {
	_, err := s.q.Exec(`UPDATE file_hosts SET enabled = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), now(), id)
	return err
}

func (s *Store) DeleteFileHost(id int64) error {
	if _, err := s.q.Exec(`DELETE FROM file_hosts WHERE id = ?`, id); err != nil {
		return err
	}
	return s.deleteLinks(HostFile, id)
}

// ---- links ----

func (s *Store) loadLinks(hostType string, id int64) (HostLinks, error) {
	var l HostLinks
	var err error
	if l.HeaderSetIDs, err = s.queryIDs(`SELECT set_id FROM host_header_sets WHERE host_type = ? AND host_id = ?`, hostType, id); err != nil {
		return l, err
	}
	if l.SnippetIDs, err = s.queryIDs(`SELECT set_id FROM host_snippets WHERE host_type = ? AND host_id = ?`, hostType, id); err != nil {
		return l, err
	}
	if l.Plugins, err = s.queryKeys(`SELECT plugin_key FROM host_plugins WHERE host_type = ? AND host_id = ? ORDER BY plugin_key`, hostType, id); err != nil {
		return l, err
	}
	if l.ExcludedHeaderSetIDs, err = s.queryIDs(`SELECT set_id FROM host_header_set_exclusions WHERE host_type = ? AND host_id = ?`, hostType, id); err != nil {
		return l, err
	}
	if l.ExcludedSnippetIDs, err = s.queryIDs(`SELECT set_id FROM host_snippet_exclusions WHERE host_type = ? AND host_id = ?`, hostType, id); err != nil {
		return l, err
	}
	if l.ExcludedPlugins, err = s.queryKeys(`SELECT plugin_key FROM host_plugin_exclusions WHERE host_type = ? AND host_id = ? ORDER BY plugin_key`, hostType, id); err != nil {
		return l, err
	}
	if l.AccessRuleIDs, err = s.queryIDs(`SELECT rule_id FROM host_access_rules WHERE host_type = ? AND host_id = ? ORDER BY rule_id`, hostType, id); err != nil {
		return l, err
	}
	if l.ExcludedAccessRuleIDs, err = s.queryIDs(`SELECT rule_id FROM host_access_rule_exclusions WHERE host_type = ? AND host_id = ? ORDER BY rule_id`, hostType, id); err != nil {
		return l, err
	}
	if l.SessionHours, l.SessionRemember, err = s.hostSession(hostType, id); err != nil {
		return l, err
	}
	if l.Badge, err = s.hostBadge(hostType, id); err != nil {
		return l, err
	}
	certs, err := s.queryIDs(`SELECT certificate_id FROM host_certificates WHERE host_type = ? AND host_id = ?`, hostType, id)
	if len(certs) > 0 {
		l.CertificateID = certs[0]
	}
	return l, err
}

func (s *Store) hostSession(hostType string, id int64) (hours int, remember string, err error) {
	err = s.q.QueryRow(`SELECT session_hours, remember FROM host_access_sessions WHERE host_type = ? AND host_id = ?`,
		hostType, id).Scan(&hours, &remember)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return hours, remember, err
}

func (s *Store) hostBadge(hostType string, id int64) (Badge, error) {
	var b Badge
	err := s.q.QueryRow(`SELECT badge_type, badge_text, badge_bg, badge_fg, badge_style, badge_dot_color, badge_dot_animated, badge_icon, badge_light
		FROM host_badges WHERE host_type = ? AND host_id = ?`, hostType, id).
		Scan(&b.BadgeType, &b.BadgeText, &b.BadgeBG, &b.BadgeFG, &b.BadgeStyle, &b.BadgeDotColor, &b.BadgeDotAnimated, &b.BadgeIcon, &b.BadgeLight)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return b.Normalize(), err
}

// HostAccessSession returns the session length of the login of a host and
// whether its login page offers "remember me".
func (s *Store) HostAccessSession(hostType string, id int64) (time.Duration, bool, error) {
	st, err := s.GetSettings()
	if err != nil {
		return 0, false, err
	}
	var l HostLinks
	if l.SessionHours, l.SessionRemember, err = s.hostSession(hostType, id); err != nil {
		return 0, false, err
	}
	dur, remember := l.AccessSession(st)
	return dur, remember, nil
}

// HostServes reports whether the host of hostType and id serves the request
// host name name, a port is ignored; "*.example.com" matches one label.
func (s *Store) HostServes(hostType string, id int64, name string) bool {
	table, ok := hostTable(hostType)
	if !ok {
		return false
	}
	var domains string
	if err := s.q.QueryRow(`SELECT domains FROM `+table+` WHERE id = ?`, id).Scan(&domains); err != nil {
		return false
	}
	name = strings.ToLower(stripPort(name))
	for _, d := range SplitList(domains) {
		if i := strings.Index(d, "://"); i >= 0 {
			d = d[i+3:]
		}
		d = stripPort(d)
		if d == name {
			return true
		}
		if rest, ok := strings.CutPrefix(d, "*."); ok {
			if label, parent, found := strings.Cut(name, "."); found && label != "" && parent == rest {
				return true
			}
		}
	}
	return false
}

func stripPort(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(h, "[]")
}

func (s *Store) queryKeys(query string, args ...any) ([]string, error) {
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Store) queryIDs(query string, args ...any) ([]int64, error) {
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) saveLinks(hostType string, id int64, l HostLinks) error {
	if err := s.deleteLinks(hostType, id); err != nil {
		return err
	}
	for _, sid := range l.HeaderSetIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_header_sets (host_type, host_id, set_id) VALUES (?, ?, ?)`, hostType, id, sid); err != nil {
			return err
		}
	}
	for _, sid := range l.SnippetIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_snippets (host_type, host_id, set_id) VALUES (?, ?, ?)`, hostType, id, sid); err != nil {
			return err
		}
	}
	for _, k := range l.Plugins {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_plugins (host_type, host_id, plugin_key) VALUES (?, ?, ?)`, hostType, id, k); err != nil {
			return err
		}
	}
	for _, sid := range l.ExcludedHeaderSetIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_header_set_exclusions (host_type, host_id, set_id) VALUES (?, ?, ?)`, hostType, id, sid); err != nil {
			return err
		}
	}
	for _, sid := range l.ExcludedSnippetIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_snippet_exclusions (host_type, host_id, set_id) VALUES (?, ?, ?)`, hostType, id, sid); err != nil {
			return err
		}
	}
	for _, k := range l.ExcludedPlugins {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_plugin_exclusions (host_type, host_id, plugin_key) VALUES (?, ?, ?)`, hostType, id, k); err != nil {
			return err
		}
	}
	for _, rid := range l.AccessRuleIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_access_rules (host_type, host_id, rule_id) VALUES (?, ?, ?)`, hostType, id, rid); err != nil {
			return err
		}
	}
	for _, rid := range l.ExcludedAccessRuleIDs {
		if _, err := s.q.Exec(`INSERT OR IGNORE INTO host_access_rule_exclusions (host_type, host_id, rule_id) VALUES (?, ?, ?)`, hostType, id, rid); err != nil {
			return err
		}
	}
	if l.CertificateID > 0 {
		if _, err := s.q.Exec(`INSERT OR REPLACE INTO host_certificates (host_type, host_id, certificate_id) VALUES (?, ?, ?)`, hostType, id, l.CertificateID); err != nil {
			return err
		}
	}
	if l.SessionHours > 0 || l.SessionRemember != "" {
		if _, err := s.q.Exec(`INSERT OR REPLACE INTO host_access_sessions (host_type, host_id, session_hours, remember) VALUES (?, ?, ?, ?)`,
			hostType, id, l.SessionHours, l.SessionRemember); err != nil {
			return err
		}
	}
	if b := l.Badge; b.HasBadge() {
		if _, err := s.q.Exec(`INSERT OR REPLACE INTO host_badges (host_type, host_id, badge_type, badge_text, badge_bg, badge_fg,
			badge_style, badge_dot_color, badge_dot_animated, badge_icon, badge_light) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			hostType, id, b.BadgeType, b.BadgeText, b.BadgeBG, b.BadgeFG, b.BadgeStyle, b.BadgeDotColor, boolInt(b.BadgeDotAnimated), b.BadgeIcon, boolInt(b.BadgeLight)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) deleteLinks(hostType string, id int64) error {
	for _, table := range []string{"host_header_sets", "host_snippets", "host_plugins",
		"host_header_set_exclusions", "host_snippet_exclusions", "host_plugin_exclusions", "host_certificates",
		"host_access_rules", "host_access_rule_exclusions", "host_access_sessions", "host_badges"} {
		if _, err := s.q.Exec(`DELETE FROM `+table+` WHERE host_type = ? AND host_id = ?`, hostType, id); err != nil {
			return err
		}
	}
	return nil
}
