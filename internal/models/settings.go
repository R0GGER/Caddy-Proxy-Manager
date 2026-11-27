package models

import (
	"encoding/json"
	"strconv"
	"strings"
)

const (
	KeyCaddyAdminURL      = "caddy_admin_url"
	KeyAdminListen        = "admin_listen"
	KeyACMEEmail          = "acme_email"
	KeyDryRun             = "dry_run"
	KeyCloudflareAPIToken = "cloudflare_api_token"
	KeyGlobalExtra        = "global_extra"
	KeyErrorPage404       = "error_page_404"
	KeyErrorPage503       = "error_page_503"
	KeyErrorPageLang      = "error_page_lang"
	KeyDefaultSite        = "default_site"
	KeyDefaultRedirect    = "default_site_redirect"
	KeyDefaultHTML        = "default_site_html"
	KeyDefaultHTTPS       = "default_site_https"
	KeyDefaultDomain      = "default_site_domain"
	KeyLogAddress         = "log_address"
	KeyLogLevel           = "log_level"
	KeyLastApplyAt        = "last_apply_at"
	KeyLastApplyError     = "last_apply_error"
	KeyConfigMode         = "config_mode"
	KeyConfigDir          = "config_dir"
	KeyCaddyConfigDir     = "caddy_config_dir"
	KeyFaviconsDisabled   = "favicons_disabled"
	KeyFileServerRoot     = "file_server_root"
)

// DefaultFileServerRoot is the file server root when none is set.
const DefaultFileServerRoot = "/file_server"

// Values of Settings.ConfigMode.
const (
	// ConfigModeMemory only loads the config through the Admin API; an empty
	// value means the same, but may still be filled from CPM_CONFIG_MODE.
	ConfigModeMemory = "memory"
	// ConfigModeFile writes the Caddyfile and import files, then loads them.
	ConfigModeFile = "file"
)

type Settings struct {
	CaddyAdminURL      string
	AdminListen        string
	ACMEEmail          string
	// DryRun signs all certificates with Caddy's local CA instead of
	// requesting them from an ACME CA, for testing without rate limits.
	DryRun             bool
	CloudflareAPIToken string
	GlobalExtra        string
	// LogAddress is the host:port Caddy sends its logs to; empty disables logging.
	LogAddress string
	// LogLevel is the minimum level of the system log (DEBUG, INFO, WARN, ERROR).
	LogLevel       string
	ErrorPage404   string
	ErrorPage503   string
	// ErrorPageLang is the language of the built-in error pages.
	ErrorPageLang  string
	DefaultSite    DefaultSite
	LastApplyAt    int64
	LastApplyError string
	ConfigMode     string
	// ConfigDir is where CPM writes the Caddyfile; CaddyConfigDir is the same
	// directory as Caddy sees it (empty means identical).
	ConfigDir      string
	CaddyConfigDir string
	// FaviconsDisabled hides the favicons in the host lists and forms.
	FaviconsDisabled bool
	// FileServerRoot is the directory, as Caddy sees it, that holds the
	// folders of the file server hosts.
	FileServerRoot string
}

func (s Settings) FileMode() bool { return s.ConfigMode == ConfigModeFile }

// FileRoot returns the file server root without trailing slash, so the
// filesystem root "/" yields "".
func (s Settings) FileRoot() string {
	raw := strings.TrimSpace(s.FileServerRoot)
	if raw == "" {
		return DefaultFileServerRoot
	}
	return strings.TrimRight(strings.ReplaceAll(raw, `\`, "/"), "/")
}

// FilePath returns the directory a file server host serves, as Caddy sees it.
func (s Settings) FilePath(folder string) string {
	return s.FileRoot() + "/" + folder
}

// CaddyDir returns the config dir as Caddy sees it.
func (s Settings) CaddyDir() string {
	if s.CaddyConfigDir != "" {
		return s.CaddyConfigDir
	}
	return s.ConfigDir
}

// Values of DefaultSite.Mode: what Caddy shows for hosts no site block matches.
const (
	DefaultSiteCaddy    = ""
	DefaultSite404      = "404"
	DefaultSiteAbort    = "abort"
	DefaultSiteRedirect = "redirect"
	DefaultSiteHTML     = "html"
)

// DefaultSite is the catch-all response for unknown hosts.
type DefaultSite struct {
	Mode     string
	Redirect string
	HTML     string
	HTTPS    bool
	// Domain gets a real certificate that is shown for every unknown name
	// over HTTPS, so Caddy never creates certificates for unknown names.
	Domain string
}

// HTTPSDomain returns the catch-all domain when unknown hosts are also
// caught over HTTPS, or "".
func (d DefaultSite) HTTPSDomain() string {
	if d.Mode == DefaultSiteCaddy || !d.HTTPS {
		return ""
	}
	return d.Domain
}

func (s *Store) GetSettings() (Settings, error) {
	rows, err := s.q.Query(`SELECT key, value FROM global_settings`)
	if err != nil {
		return Settings{}, err
	}
	defer rows.Close()
	kv := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return Settings{}, err
		}
		kv[k] = v
	}
	last, _ := strconv.ParseInt(kv[KeyLastApplyAt], 10, 64)
	return Settings{
		CaddyAdminURL:      kv[KeyCaddyAdminURL],
		AdminListen:        kv[KeyAdminListen],
		ACMEEmail:          kv[KeyACMEEmail],
		DryRun:             kv[KeyDryRun] == "1",
		CloudflareAPIToken: kv[KeyCloudflareAPIToken],
		GlobalExtra:        kv[KeyGlobalExtra],
		LogAddress:         kv[KeyLogAddress],
		LogLevel:           kv[KeyLogLevel],
		ErrorPage404:       kv[KeyErrorPage404],
		ErrorPage503:       kv[KeyErrorPage503],
		ErrorPageLang:      kv[KeyErrorPageLang],
		DefaultSite: DefaultSite{
			Mode:     kv[KeyDefaultSite],
			Redirect: kv[KeyDefaultRedirect],
			HTML:     kv[KeyDefaultHTML],
			HTTPS:    kv[KeyDefaultHTTPS] == "1",
			Domain:   kv[KeyDefaultDomain],
		},
		LastApplyAt:    last,
		LastApplyError: kv[KeyLastApplyError],
		ConfigMode:     kv[KeyConfigMode],
		ConfigDir:      kv[KeyConfigDir],
		CaddyConfigDir: kv[KeyCaddyConfigDir],
		FaviconsDisabled: kv[KeyFaviconsDisabled] == "1",
		FileServerRoot:   kv[KeyFileServerRoot],
	}, rows.Err()
}

// SaveStorage stores how the config reaches Caddy.
func (s *Store) SaveStorage(mode, dir, caddyDir string) error {
	for k, v := range map[string]string{
		KeyConfigMode:     mode,
		KeyConfigDir:      dir,
		KeyCaddyConfigDir: caddyDir,
	} {
		if err := s.SetSetting(k, v); err != nil {
			return err
		}
	}
	return nil
}

// SaveGlobalSettings stores the user editable settings.
func (s *Store) SaveGlobalSettings(st Settings) error {
	dryRun, noFavicons := "", ""
	if st.DryRun {
		dryRun = "1"
	}
	if st.FaviconsDisabled {
		noFavicons = "1"
	}
	for k, v := range map[string]string{
		KeyFaviconsDisabled:   noFavicons,
		KeyCaddyAdminURL:      st.CaddyAdminURL,
		KeyAdminListen:        st.AdminListen,
		KeyACMEEmail:          st.ACMEEmail,
		KeyDryRun:             dryRun,
		KeyCloudflareAPIToken: st.CloudflareAPIToken,
		KeyGlobalExtra:        st.GlobalExtra,
		KeyLogAddress:         st.LogAddress,
		KeyLogLevel:           st.LogLevel,
		KeyFileServerRoot:     st.FileServerRoot,
	} {
		if err := s.SetSetting(k, v); err != nil {
			return err
		}
	}
	return nil
}

// SaveErrorPages stores the custom HTML for the 404 and 503 pages and the
// language of the built-in pages; an empty page means the built-in page.
func (s *Store) SaveErrorPages(page404, page503, lang string) error {
	for k, v := range map[string]string{
		KeyErrorPage404:  page404,
		KeyErrorPage503:  page503,
		KeyErrorPageLang: lang,
	} {
		if err := s.SetSetting(k, v); err != nil {
			return err
		}
	}
	return nil
}

// SaveDefaultSite stores the catch-all response for unknown hosts.
func (s *Store) SaveDefaultSite(d DefaultSite) error {
	https := ""
	if d.HTTPS {
		https = "1"
	}
	for k, v := range map[string]string{
		KeyDefaultSite:     d.Mode,
		KeyDefaultRedirect: d.Redirect,
		KeyDefaultHTML:     d.HTML,
		KeyDefaultHTTPS:    https,
		KeyDefaultDomain:   d.Domain,
	} {
		if err := s.SetSetting(k, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.q.Exec(`INSERT INTO global_settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) SetSettingIfEmpty(key, value string) error {
	_, err := s.q.Exec(`INSERT INTO global_settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value WHERE global_settings.value = ''`, key, value)
	return err
}

// SetSettingIfFresh overwrites a setting as long as CPM has never loaded a
// config into Caddy, for settings that already have a default value.
func (s *Store) SetSettingIfFresh(key, value string) error {
	n, err := s.CountHistory()
	if err != nil || n > 0 {
		return err
	}
	return s.SetSetting(key, value)
}

func (s *Store) RecordApply(at int64, applyErr string) error {
	if err := s.SetSetting(KeyLastApplyAt, strconv.FormatInt(at, 10)); err != nil {
		return err
	}
	return s.SetSetting(KeyLastApplyError, applyErr)
}

// ---- plugins ----

type Plugin struct {
	Key      string
	Enabled  bool
	ApplyAll bool
	Settings map[string]string
}

func (s *Store) ListPlugins() (map[string]Plugin, error) {
	rows, err := s.q.Query(`SELECT key, enabled, apply_all, settings FROM plugins`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Plugin{}
	for rows.Next() {
		var p Plugin
		var raw string
		if err := rows.Scan(&p.Key, &p.Enabled, &p.ApplyAll, &raw); err != nil {
			return nil, err
		}
		p.Settings = map[string]string{}
		_ = json.Unmarshal([]byte(raw), &p.Settings)
		out[p.Key] = p
	}
	return out, rows.Err()
}

func (s *Store) SavePlugin(p Plugin) error {
	raw, err := json.Marshal(p.Settings)
	if err != nil {
		return err
	}
	_, err = s.q.Exec(`INSERT INTO plugins (key, enabled, apply_all, settings) VALUES (?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET enabled = excluded.enabled, apply_all = excluded.apply_all, settings = excluded.settings`,
		p.Key, boolInt(p.Enabled), boolInt(p.ApplyAll), string(raw))
	return err
}

// ---- config history ----

// ConfigFile is one file of a config written to disk; Path is relative to the
// config dir and uses forward slashes.
type ConfigFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type HistoryEntry struct {
	ID        int64
	Caddyfile string
	// Files is empty for versions that were only loaded into memory.
	Files     []ConfigFile
	Note      string
	UserID    int64
	UserEmail string
	CreatedAt int64
}

const historyKeep = 50

func (s *Store) AddHistory(caddyfile string, files []ConfigFile, note string, userID int64) error {
	var uid any
	if userID > 0 {
		uid = userID
	}
	rawFiles := ""
	if len(files) > 0 {
		b, err := json.Marshal(files)
		if err != nil {
			return err
		}
		rawFiles = string(b)
	}
	if _, err := s.q.Exec(`INSERT INTO config_history (caddyfile, files, note, user_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		caddyfile, rawFiles, note, uid, now()); err != nil {
		return err
	}
	_, err := s.q.Exec(`DELETE FROM config_history WHERE id NOT IN (SELECT id FROM config_history ORDER BY id DESC LIMIT ?)`, historyKeep)
	return err
}

func (s *Store) ListHistory(limit int) ([]HistoryEntry, error) {
	rows, err := s.q.Query(`SELECT h.id, h.note, COALESCE(h.user_id, 0), COALESCE(u.email, ''), h.created_at
		FROM config_history h LEFT JOIN users u ON u.id = h.user_id ORDER BY h.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryEntry
	for rows.Next() {
		var e HistoryEntry
		if err := rows.Scan(&e.ID, &e.Note, &e.UserID, &e.UserEmail, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) GetHistory(id int64) (HistoryEntry, error) {
	var e HistoryEntry
	var rawFiles string
	err := s.q.QueryRow(`SELECT h.id, h.caddyfile, h.files, h.note, COALESCE(h.user_id, 0), COALESCE(u.email, ''), h.created_at
		FROM config_history h LEFT JOIN users u ON u.id = h.user_id WHERE h.id = ?`, id).
		Scan(&e.ID, &e.Caddyfile, &rawFiles, &e.Note, &e.UserID, &e.UserEmail, &e.CreatedAt)
	if err == nil && rawFiles != "" {
		err = json.Unmarshal([]byte(rawFiles), &e.Files)
	}
	return e, notFound(err)
}

func (s *Store) CountHistory() (int, error) {
	var n int
	err := s.q.QueryRow(`SELECT COUNT(*) FROM config_history`).Scan(&n)
	return n, err
}
