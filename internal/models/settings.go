package models

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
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
	KeyAccessAddress      = "access_address"
	KeyLogLevel           = "log_level"
	KeyLastApplyAt        = "last_apply_at"
	KeyLastApplyError     = "last_apply_error"
	KeyConfigMode         = "config_mode"
	KeyConfigDir          = "config_dir"
	KeyCaddyConfigDir     = "caddy_config_dir"
	KeyFaviconsDisabled   = "favicons_disabled"
	KeyHelpDisabled       = "help_disabled"
	KeyFileServerRoot     = "file_server_root"
	KeyHealthDisabled     = "health_disabled"
	KeyHealthInterval     = "health_interval"
	KeyHealthStyle        = "health_style"
	KeyPrimaryColor       = "primary_color"
	KeyLogoColor          = "logo_color"
	KeyLoginMaxClient     = "login_max_client"
	KeyLoginMaxAccount    = "login_max_account"
	KeyLoginWindow        = "login_window"
	KeyLoginExempt        = "login_exempt"
	KeyTurnstileEnabled   = "turnstile_enabled"
	KeyTurnstileSiteKey   = "turnstile_site_key"
	KeyTurnstileSecretKey = "turnstile_secret_key"
	KeyAccessSession      = "access_session_hours"
	KeyAccessRemember     = "access_remember"

	KeyMailHost              = "mail_host"
	KeyMailPort              = "mail_port"
	KeyMailSecurity          = "mail_security"
	KeyMailUsername          = "mail_username"
	KeyMailPassword          = "mail_password"
	KeyMailFrom              = "mail_from"
	KeyMailFromName          = "mail_from_name"
	KeyMailBaseURL           = "mail_base_url"
	KeyPasswordChangeAllowed = "password_change_allowed"
	KeyPasswordResetEnabled  = "password_reset_enabled"
	KeyPasswordMinLength     = "password_min_length"
	KeyPasswordComplex       = "password_complex"
)

// Values of Settings.MailSecurity.
const (
	MailSecurityStartTLS = "starttls"
	MailSecurityTLS      = "tls"
	MailSecurityNone     = "none"
)

// MailSecurities lists the values of Settings.MailSecurity in menu order.
var MailSecurities = []string{MailSecurityStartTLS, MailSecurityTLS, MailSecurityNone}

// Bounds of Settings.PasswordMinLength; 0 means PasswordMinLengthMin.
const (
	PasswordMinLengthMin = 12
	PasswordMinLengthMax = PasswordMaxBytes
	// PasswordMaxBytes is the longest password bcrypt accepts.
	PasswordMaxBytes = 72
)

// SessionChoices are the session lengths in hours a protected host can have.
var SessionChoices = []int{1, 3, 8, 24}

const (
	// SessionHoursDefault is the session length of protected hosts when none is set.
	SessionHoursDefault = 1
	// RememberDuration is the session length after ticking "remember me".
	RememberDuration = 30 * 24 * time.Hour
)

// ValidSessionHours reports whether h is one of SessionChoices.
func ValidSessionHours(h int) bool { return slices.Contains(SessionChoices, h) }

// Bounds and defaults of the login protection: failed logins per address,
// per account and the window in minutes they are counted in.
const (
	LoginMaxMin            = 1
	LoginMaxMax            = 1000
	LoginMaxClientDefault  = 10
	LoginMaxAccountDefault = 20
	LoginWindowMin         = 1
	LoginWindowMax         = 1440
	LoginWindowDefault     = 15
)

// PrimaryColors are the values of Tabler's data-bs-theme-primary attribute.
var PrimaryColors = []string{
	"blue", "azure", "indigo", "purple", "pink", "red", "orange",
	"yellow", "lime", "green", "teal", "cyan", "inverted",
}

// LogoColors are the Tabler colors (--tblr-<name>) of the logo background.
var LogoColors = []string{
	"blue", "azure", "indigo", "purple", "pink", "red", "orange",
	"yellow", "lime", "green", "teal", "cyan", "dark",
}

// LogoColorDefault is the logo background when none is set.
const LogoColorDefault = "blue"

// Values of Settings.HealthStyle.
const (
	// HealthStyleBar shows one bar at the left edge of the row.
	HealthStyleBar = ""
	// HealthStyleDots shows a dot before the source and the destination.
	HealthStyleDots = "dots"
)

// Bounds and default of Settings.HealthInterval, in seconds.
const (
	HealthIntervalMin     = 10
	HealthIntervalMax     = 3600
	HealthIntervalDefault = 30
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
	CaddyAdminURL string
	AdminListen   string
	ACMEEmail     string
	// DryRun signs all certificates with Caddy's local CA instead of
	// requesting them from an ACME CA, for testing without rate limits.
	DryRun             bool
	CloudflareAPIToken string
	GlobalExtra        string
	// LogAddress is the host:port Caddy sends its logs to; empty disables logging.
	LogAddress string
	// AccessAddress is the host:port where Caddy reaches CPM to check the
	// logins of access rules.
	AccessAddress string
	// LogLevel is the minimum level of the system log (DEBUG, INFO, WARN, ERROR).
	LogLevel     string
	ErrorPage404 string
	ErrorPage503 string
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
	// HelpDisabled hides the Help menu in the navigation.
	HelpDisabled bool
	// FileServerRoot is the directory, as Caddy sees it, that holds the
	// folders of the file server hosts.
	FileServerRoot string
	// HealthDisabled switches off the up/down checks of the hosts.
	HealthDisabled bool
	// HealthInterval is the time between two up/down checks in seconds;
	// 0 means the default.
	HealthInterval int
	// HealthStyle is how the host lists show the up/down state.
	HealthStyle string
	// PrimaryColor is one fixed accent color for every page, one of
	// PrimaryColors; empty gives each menu item its own color.
	PrimaryColor string
	// LogoColor is the background of the logo, one of LogoColors; empty
	// means LogoColorDefault.
	LogoColor string
	// LoginMaxClient, LoginMaxAccount and LoginWindow (minutes) limit failed
	// logins; 0 means the default.
	LoginMaxClient  int
	LoginMaxAccount int
	LoginWindow     int
	// LoginExempt holds IP addresses and CIDR ranges, one per line, that are
	// never blocked on the login pages.
	LoginExempt string
	// TurnstileEnabled asks for a Cloudflare Turnstile check on the login
	// pages, with TurnstileSiteKey and TurnstileSecretKey of the widget.
	TurnstileEnabled   bool
	TurnstileSiteKey   string
	TurnstileSecretKey string
	// AccessSessionHours is the session length of protected hosts, one of
	// SessionChoices; 0 means the default.
	AccessSessionHours int
	// AccessRemember offers "remember me" on the login pages of protected hosts.
	AccessRemember bool

	// MailHost, MailPort and MailSecurity (one of MailSecurities, empty
	// means STARTTLS) are the SMTP server; without MailUsername CPM sends
	// without authentication, as to a relay.
	MailHost     string
	MailPort     int
	MailSecurity string
	MailUsername string
	MailPassword string
	MailFrom     string
	MailFromName string
	// MailBaseURL is the address of CPM in links in mails, e.g.
	// https://cpm.example.com; empty takes the address of the request.
	MailBaseURL string
	// PasswordChangeAllowed lets users who are not administrators change
	// their own password.
	PasswordChangeAllowed bool
	// PasswordResetEnabled shows "Forgot password?" on the login pages.
	PasswordResetEnabled bool
	// PasswordMinLength is the minimum length of user passwords; 0 means
	// PasswordMinLengthMin.
	PasswordMinLength int
	// PasswordComplex requires an upper case letter, a lower case letter, a
	// digit and another character in user passwords.
	PasswordComplex bool
}

// MailConfigured reports whether CPM can send mail.
func (s Settings) MailConfigured() bool {
	return s.MailHost != "" && s.MailFrom != ""
}

// PasswordResetActive reports whether the login pages offer "Forgot password?".
func (s Settings) PasswordResetActive() bool {
	return s.PasswordResetEnabled && s.MailConfigured()
}

// CPMPasswordResetActive reports whether the CPM login offers it too. That needs
// MailBaseURL: without it the link in the mail would follow the Host header,
// which anyone can forge.
func (s Settings) CPMPasswordResetActive() bool {
	return s.PasswordResetActive() && s.MailBaseURL != ""
}

// PasswordMin returns the minimum length of user passwords.
func (s Settings) PasswordMin() int {
	return orDefault(min(s.PasswordMinLength, PasswordMinLengthMax), PasswordMinLengthMin, PasswordMinLengthMax, PasswordMinLengthMin)
}

// AccessSession returns the default session length of protected hosts and
// whether their login pages offer "remember me".
func (s Settings) AccessSession() (time.Duration, bool) {
	return time.Duration(s.SessionHours()) * time.Hour, s.AccessRemember
}

// SessionHours returns AccessSessionHours, or the default when unset.
func (s Settings) SessionHours() int {
	if !ValidSessionHours(s.AccessSessionHours) {
		return SessionHoursDefault
	}
	return s.AccessSessionHours
}

func (s Settings) FileMode() bool { return s.ConfigMode == ConfigModeFile }

// TurnstileActive reports whether the login pages ask for a Turnstile check.
func (s Settings) TurnstileActive() bool {
	return s.TurnstileEnabled && s.TurnstileSiteKey != "" && s.TurnstileSecretKey != ""
}

func orDefault(v, lo, hi, def int) int {
	if v < lo || v > hi {
		return def
	}
	return v
}

// LoginLimits returns the failed logins per address and per account, and the
// window they are counted in, with defaults for unset values.
func (s Settings) LoginLimits() (perClient, perAccount int, window time.Duration) {
	return orDefault(s.LoginMaxClient, LoginMaxMin, LoginMaxMax, LoginMaxClientDefault),
		orDefault(s.LoginMaxAccount, LoginMaxMin, LoginMaxMax, LoginMaxAccountDefault),
		time.Duration(orDefault(s.LoginWindow, LoginWindowMin, LoginWindowMax, LoginWindowDefault)) * time.Minute
}

// HealthSeconds returns the up/down check interval, or the default when unset.
func (s Settings) HealthSeconds() int {
	if s.HealthInterval < HealthIntervalMin || s.HealthInterval > HealthIntervalMax {
		return HealthIntervalDefault
	}
	return s.HealthInterval
}

func (s Settings) HealthEvery() time.Duration {
	return time.Duration(s.HealthSeconds()) * time.Second
}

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

// TemplateAssetsDir is the folder below the file server root that holds the
// listing templates; no file host may use it as folder.
const TemplateAssetsDir = ".cpm-assets"

// TemplateAssetsPath returns the template folder as Caddy sees it.
func (s Settings) TemplateAssetsPath() string {
	return s.FilePath(TemplateAssetsDir)
}

// PluginAssetsDir is the folder below the file server root that holds the
// uploaded plugin files; no file host may use it as folder.
const PluginAssetsDir = ".cpm-plugins"

// PluginRoot returns the plugin files folder as Caddy sees it.
func (s Settings) PluginRoot() string { return s.FilePath(PluginAssetsDir) }

// PluginDir returns the files folder of one plugin as Caddy sees it.
func (s Settings) PluginDir(key string) string { return s.PluginRoot() + "/" + key }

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
	kv, err := s.SettingValues()
	if err != nil {
		return Settings{}, err
	}
	last, _ := strconv.ParseInt(kv[KeyLastApplyAt], 10, 64)
	healthInterval, _ := strconv.Atoi(kv[KeyHealthInterval])
	loginMaxClient, _ := strconv.Atoi(kv[KeyLoginMaxClient])
	loginMaxAccount, _ := strconv.Atoi(kv[KeyLoginMaxAccount])
	loginWindow, _ := strconv.Atoi(kv[KeyLoginWindow])
	accessSession, _ := strconv.Atoi(kv[KeyAccessSession])
	mailPort, _ := strconv.Atoi(kv[KeyMailPort])
	passwordMin, _ := strconv.Atoi(kv[KeyPasswordMinLength])
	return Settings{
		CaddyAdminURL:      kv[KeyCaddyAdminURL],
		AdminListen:        kv[KeyAdminListen],
		ACMEEmail:          kv[KeyACMEEmail],
		DryRun:             kv[KeyDryRun] == "1",
		CloudflareAPIToken: kv[KeyCloudflareAPIToken],
		GlobalExtra:        kv[KeyGlobalExtra],
		LogAddress:         kv[KeyLogAddress],
		AccessAddress:      kv[KeyAccessAddress],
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
		LastApplyAt:      last,
		LastApplyError:   kv[KeyLastApplyError],
		ConfigMode:       kv[KeyConfigMode],
		ConfigDir:        kv[KeyConfigDir],
		CaddyConfigDir:   kv[KeyCaddyConfigDir],
		FaviconsDisabled: kv[KeyFaviconsDisabled] == "1",
		HelpDisabled:     kv[KeyHelpDisabled] == "1",
		FileServerRoot:   kv[KeyFileServerRoot],
		HealthDisabled:   kv[KeyHealthDisabled] == "1",
		HealthInterval:   healthInterval,
		HealthStyle:      kv[KeyHealthStyle],
		PrimaryColor:     kv[KeyPrimaryColor],
		LogoColor:        kv[KeyLogoColor],
		LoginMaxClient:   loginMaxClient,
		LoginMaxAccount:  loginMaxAccount,
		LoginWindow:      loginWindow,
		LoginExempt:      kv[KeyLoginExempt],

		TurnstileEnabled:   kv[KeyTurnstileEnabled] == "1",
		TurnstileSiteKey:   kv[KeyTurnstileSiteKey],
		TurnstileSecretKey: kv[KeyTurnstileSecretKey],
		AccessSessionHours: accessSession,
		AccessRemember:     kv[KeyAccessRemember] != "0",

		MailHost:              kv[KeyMailHost],
		MailPort:              mailPort,
		MailSecurity:          kv[KeyMailSecurity],
		MailUsername:          kv[KeyMailUsername],
		MailPassword:          kv[KeyMailPassword],
		MailFrom:              kv[KeyMailFrom],
		MailFromName:          kv[KeyMailFromName],
		MailBaseURL:           kv[KeyMailBaseURL],
		PasswordChangeAllowed: kv[KeyPasswordChangeAllowed] != "0",
		PasswordResetEnabled:  kv[KeyPasswordResetEnabled] == "1",
		PasswordMinLength:     passwordMin,
		PasswordComplex:       kv[KeyPasswordComplex] == "1",
	}, nil
}

// SaveMailSettings stores the settings of Settings > Mail.
func (s *Store) SaveMailSettings(st Settings) error {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	optional := func(n int) string {
		if n > 0 {
			return strconv.Itoa(n)
		}
		return ""
	}
	for k, v := range map[string]string{
		KeyMailHost:              st.MailHost,
		KeyMailPort:              optional(st.MailPort),
		KeyMailSecurity:          st.MailSecurity,
		KeyMailUsername:          st.MailUsername,
		KeyMailPassword:          st.MailPassword,
		KeyMailFrom:              st.MailFrom,
		KeyMailFromName:          st.MailFromName,
		KeyMailBaseURL:           st.MailBaseURL,
		KeyPasswordChangeAllowed: flag(st.PasswordChangeAllowed),
		KeyPasswordResetEnabled:  flag(st.PasswordResetEnabled),
		KeyPasswordMinLength:     optional(st.PasswordMinLength),
		KeyPasswordComplex:       flag(st.PasswordComplex),
	} {
		if err := s.SetSetting(k, v); err != nil {
			return err
		}
	}
	return nil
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
	dryRun, noFavicons, noHelp, noHealth, healthInterval := "", "", "", "", ""
	if st.DryRun {
		dryRun = "1"
	}
	if st.FaviconsDisabled {
		noFavicons = "1"
	}
	if st.HelpDisabled {
		noHelp = "1"
	}
	if st.HealthDisabled {
		noHealth = "1"
	}
	if st.HealthInterval > 0 {
		healthInterval = strconv.Itoa(st.HealthInterval)
	}
	turnstile := ""
	if st.TurnstileEnabled {
		turnstile = "1"
	}
	remember := "0"
	if st.AccessRemember {
		remember = "1"
	}
	optional := func(n int) string {
		if n > 0 {
			return strconv.Itoa(n)
		}
		return ""
	}
	for k, v := range map[string]string{
		KeyLoginMaxClient:     optional(st.LoginMaxClient),
		KeyLoginMaxAccount:    optional(st.LoginMaxAccount),
		KeyLoginWindow:        optional(st.LoginWindow),
		KeyLoginExempt:        st.LoginExempt,
		KeyTurnstileEnabled:   turnstile,
		KeyTurnstileSiteKey:   st.TurnstileSiteKey,
		KeyTurnstileSecretKey: st.TurnstileSecretKey,
		KeyAccessSession:      optional(st.AccessSessionHours),
		KeyAccessRemember:     remember,
		KeyFaviconsDisabled:   noFavicons,
		KeyHelpDisabled:       noHelp,
		KeyHealthDisabled:     noHealth,
		KeyHealthInterval:     healthInterval,
		KeyHealthStyle:        st.HealthStyle,
		KeyPrimaryColor:       st.PrimaryColor,
		KeyLogoColor:          st.LogoColor,
		KeyCaddyAdminURL:      st.CaddyAdminURL,
		KeyAdminListen:        st.AdminListen,
		KeyACMEEmail:          st.ACMEEmail,
		KeyDryRun:             dryRun,
		KeyCloudflareAPIToken: st.CloudflareAPIToken,
		KeyGlobalExtra:        st.GlobalExtra,
		KeyLogAddress:         st.LogAddress,
		KeyAccessAddress:      st.AccessAddress,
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

// SettingValues returns the stored value of every setting by key.
func (s *Store) SettingValues() (map[string]string, error) {
	rows, err := s.q.Query(`SELECT key, value FROM global_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kv := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		kv[k] = v
	}
	return kv, rows.Err()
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
	rawFiles, err := marshalFiles(files)
	if err != nil {
		return err
	}
	if _, err := s.q.Exec(`INSERT INTO config_history (caddyfile, files, note, user_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		caddyfile, rawFiles, note, uid, now()); err != nil {
		return err
	}
	_, err = s.q.Exec(`DELETE FROM config_history WHERE id NOT IN (SELECT id FROM config_history ORDER BY id DESC LIMIT ?)`, historyKeep)
	return err
}

func marshalFiles(files []ConfigFile) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	b, err := json.Marshal(files)
	return string(b), err
}

// HistoryUnchanged reports whether the latest history entry holds exactly
// this config.
func (s *Store) HistoryUnchanged(caddyfile string, files []ConfigFile) (bool, error) {
	rawFiles, err := marshalFiles(files)
	if err != nil {
		return false, err
	}
	var lastCaddyfile, lastFiles string
	err = s.q.QueryRow(`SELECT caddyfile, files FROM config_history ORDER BY id DESC LIMIT 1`).Scan(&lastCaddyfile, &lastFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && lastCaddyfile == caddyfile && lastFiles == rawFiles, err
}

// DeleteUnchangedHistory removes entries whose config equals the entry before
// them, except those for which keep returns true; it returns the number removed.
func (s *Store) DeleteUnchangedHistory(keep func(note string) bool) (int, error) {
	rows, err := s.q.Query(`SELECT h.id, h.note FROM config_history h JOIN config_history p
			ON p.id = (SELECT MAX(x.id) FROM config_history x WHERE x.id < h.id)
		WHERE p.caddyfile = h.caddyfile AND p.files = h.files`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var note string
		if err := rows.Scan(&id, &note); err != nil {
			rows.Close()
			return 0, err
		}
		if !keep(note) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if _, err := s.q.Exec(`DELETE FROM config_history WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// ListHistoryPage returns history entries newest first, including the
// Caddyfile but not the files.
func (s *Store) ListHistoryPage(limit, offset int) ([]HistoryEntry, error) {
	rows, err := s.q.Query(`SELECT h.id, h.caddyfile, h.note, COALESCE(h.user_id, 0), COALESCE(u.email, ''), h.created_at
		FROM config_history h LEFT JOIN users u ON u.id = h.user_id ORDER BY h.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryEntry
	for rows.Next() {
		var e HistoryEntry
		if err := rows.Scan(&e.ID, &e.Caddyfile, &e.Note, &e.UserID, &e.UserEmail, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PreviousHistory returns the newest entry older than id, without files.
func (s *Store) PreviousHistory(id int64) (HistoryEntry, error) {
	var e HistoryEntry
	err := s.q.QueryRow(`SELECT h.id, h.caddyfile, h.note, COALESCE(h.user_id, 0), COALESCE(u.email, ''), h.created_at
		FROM config_history h LEFT JOIN users u ON u.id = h.user_id WHERE h.id < ? ORDER BY h.id DESC LIMIT 1`, id).
		Scan(&e.ID, &e.Caddyfile, &e.Note, &e.UserID, &e.UserEmail, &e.CreatedAt)
	return e, notFound(err)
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
