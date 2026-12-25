package web

import (
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

const historyPerPage = 10

// historyItem is one row of the audit log with what changed compared to the
// version before it.
type historyItem struct {
	models.HistoryEntry
	Changes caddy.Changes
}

// historySitesShown is the number of changed sites listed per audit log row.
const historySitesShown = 5

func (h historyItem) ShownSites() []caddy.SiteChange {
	return h.Changes.Sites[:min(len(h.Changes.Sites), historySitesShown)]
}

func (h historyItem) MoreSites() int {
	return max(len(h.Changes.Sites)-historySitesShown, 0)
}

// historyDetail is the data of the history detail page.
type historyDetail struct {
	models.HistoryEntry
	Changes caddy.Changes
	Hunks   []caddy.Hunk
	PrevID  int64
}

type globalData struct {
	Settings     models.Settings
	HasToken     bool
	Preview      string
	PreviewErr   string
	History      []historyItem
	HistoryPager pager
	Error        string
	ImportText   string
	ImportMode   string
	ImportError  string
	ExtraError   string
	// Path is the URL of the settings page, to return to after a re-apply.
	Path string
	// Files is the generated file set in file mode.
	Files        []caddy.File
	StorageError string
	// Certificates are the uploaded certificates, on the Certificates page.
	Certificates []models.Certificate

	// HasTurnstileSecret tells that a Turnstile secret key is stored;
	// TurnstileOff that CPM_TURNSTILE=off ignores the Turnstile settings.
	HasTurnstileSecret bool
	TurnstileOff       bool
	// HasMailPassword tells that an SMTP password is stored.
	HasMailPassword bool
}

// settingsView is one page of the Settings menu.
type settingsView struct {
	template, active, title, path string
}

var (
	pageGlobal       = settingsView{"settings_general", "settings-global", "nav.settings_global", "/global"}
	pageCertificates = settingsView{"settings_certificates", "settings-certificates", "nav.settings_certificates", "/global/certificates"}
	pageInterface    = settingsView{"settings_interface", "settings-interface", "nav.settings_interface", "/global/interface"}
	pageLogin        = settingsView{"settings_login", "settings-login", "nav.settings_login", "/global/login"}
	pageStorage      = settingsView{"settings_storage", "settings-storage", "nav.settings_storage", "/global/storage"}
	pageCaddyfile    = settingsView{"settings_caddyfile", "settings-caddyfile", "nav.settings_caddyfile", "/global/caddyfile"}
	pageHistory      = settingsView{"settings_history", "audit", "nav.audit_logs", "/global/history"}
	pageBackup       = settingsView{"settings_backup", "settings-backup", "nav.settings_backup", "/global/backup"}
	pageMail         = settingsView{"settings_mail", "settings-mail", "nav.settings_mail", "/global/mail"}
)

// settingsSections maps the section posted by a settings form to its page.
var settingsSections = map[string]settingsView{
	"general":      pageGlobal,
	"certificates": pageCertificates,
	"interface":    pageInterface,
	"login":        pageLogin,
	"storage":      pageStorage,
}

func (s *Server) globalData(st models.Settings) globalData {
	d := globalData{Settings: st, HasToken: st.CloudflareAPIToken != "",
		HasTurnstileSecret: st.TurnstileSecretKey != "", TurnstileOff: s.turnstileOff, HasMailPassword: st.MailPassword != ""}
	d.Settings.CloudflareAPIToken = ""
	d.Settings.TurnstileSecretKey = ""
	d.Settings.MailPassword = ""
	return d
}

// renderSettings loads what only some pages show and renders page v.
func (s *Server) renderSettings(w http.ResponseWriter, r *http.Request, status int, v settingsView, d globalData) {
	d.Path = v.path
	switch v {
	case pageCaddyfile:
		var err error
		if d.Preview, err = s.applier.Preview(); err != nil {
			d.PreviewErr = s.errText(r, err)
		}
	case pageStorage:
		d.Files, _ = s.applier.Files()
	case pageCertificates:
		d.Certificates, _ = s.store.ListCertificates()
	case pageHistory:
		s.loadHistoryPage(r, &d)
	}
	s.page(w, r, status, v.template, s.T(r, v.title), v.active, d)
}

// pager is a server-side page navigation; Links holds page numbers with 0
// for a gap, like the client-side pager in app.js.
type pager struct {
	Page, Pages, Prev, Next int
	First, Last, Total      int
	Links                   []int
}

func newPager(r *http.Request, total, size int) pager {
	p := pager{Total: total, Pages: max((total+size-1)/size, 1)}
	p.Page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	p.Page = min(max(p.Page, 1), p.Pages)
	p.Prev, p.Next = p.Page-1, p.Page+1
	if p.Next > p.Pages {
		p.Next = 0
	}
	p.First, p.Last = (p.Page-1)*size+1, min(p.Page*size, total)
	for i := 1; i <= p.Pages; i++ {
		if i == 1 || i == p.Pages || abs(i-p.Page) <= 1 {
			p.Links = append(p.Links, i)
		} else if abs(i-p.Page) == 2 {
			p.Links = append(p.Links, 0)
		}
	}
	return p
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// loadHistoryPage fills the audit log page selected by ?page=.
func (s *Server) loadHistoryPage(r *http.Request, d *globalData) {
	total, _ := s.store.CountHistory()
	d.HistoryPager = newPager(r, total, historyPerPage)
	// One extra entry so the last row on the page has a version to compare with.
	entries, _ := s.store.ListHistoryPage(historyPerPage+1, (d.HistoryPager.Page-1)*historyPerPage)
	for i, e := range entries {
		if i == historyPerPage {
			break
		}
		item := historyItem{HistoryEntry: e}
		if i+1 < len(entries) {
			item.Changes = caddy.CompareConfigs(entries[i+1].Caddyfile, e.Caddyfile)
		} else {
			item.Changes.Initial = true
		}
		d.History = append(d.History, item)
	}
}

func (s *Server) settingsPage(v settingsView) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := s.store.GetSettings()
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.renderSettings(w, r, http.StatusOK, v, s.globalData(st))
	}
}

// settingsHome opens the first settings page the user may change.
func (s *Server) settingsHome(w http.ResponseWriter, r *http.Request) {
	if !isAdmin(r) {
		http.Redirect(w, r, pageCertificates.path, http.StatusSeeOther)
		return
	}
	s.settingsPage(pageGlobal)(w, r)
}

// userSections are the settings sections users who are not administrators
// may save.
var userSections = map[string]bool{"certificates": true, "interface": true}

func normalizeAdminURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", i18n.Errorf("global.err.admin_url")
	}
	return raw, nil
}

func (s *Server) globalSave(w http.ResponseWriter, r *http.Request) {
	current, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// A form posts only its own section; without one, every section is read.
	section := r.PostFormValue("section")
	view, ok := settingsSections[section]
	if !ok {
		section, view = "", pageGlobal
	}
	if !userSections[section] && !isAdmin(r) {
		http.Error(w, s.T(r, "error.admin_only"), http.StatusForbidden)
		return
	}
	has := func(s string) bool { return section == "" || section == s }

	st := current
	if has("general") {
		st.AdminListen = strings.TrimSpace(r.PostFormValue("admin_listen"))
		st.LogAddress = strings.TrimSpace(r.PostFormValue("log_address"))
		st.LogLevel = oneOf(r.PostFormValue("log_level"), "INFO", "DEBUG", "INFO", "WARN", "ERROR")
		st.CaddyAdminURL, err = normalizeAdminURL(r.PostFormValue("caddy_admin_url"))
		if err == nil && st.LogAddress != "" {
			if host, port, e := net.SplitHostPort(st.LogAddress); e != nil || host == "" || port == "" || strings.ContainsAny(st.LogAddress, " \t\r\n{}") {
				err = i18n.Errorf("global.err.log_address")
			}
		}
		st.AccessAddress = strings.TrimSpace(r.PostFormValue("access_address"))
		if err == nil && st.AccessAddress != "" {
			if host, port, e := net.SplitHostPort(st.AccessAddress); e != nil || host == "" || port == "" || strings.ContainsAny(st.AccessAddress, " \t\r\n{}") {
				err = i18n.Errorf("global.err.access_address")
			}
		}
		if err == nil && strings.ContainsAny(st.AdminListen, " \t\r\n{}") {
			err = i18n.Errorf("global.err.admin_listen")
		}
	}

	if has("certificates") {
		st.ACMEEmail = strings.TrimSpace(r.PostFormValue("acme_email"))
		if err == nil && st.ACMEEmail != "" && st.ACMEEmail != current.ACMEEmail && !validEmail(st.ACMEEmail) && !placeholderRe.MatchString(st.ACMEEmail) {
			err = i18n.Errorf("users.err.email")
		}
		st.DryRun = r.PostFormValue("dry_run") == "on"
		if token := strings.TrimSpace(r.PostFormValue("cloudflare_api_token")); token != "" {
			st.CloudflareAPIToken = token
		} else if r.PostFormValue("clear_cloudflare_token") == "on" {
			st.CloudflareAPIToken = ""
		}
	}

	if has("interface") {
		st.FaviconsDisabled = r.PostFormValue("favicons") != "on"
		st.HelpDisabled = r.PostFormValue("help") != "on"
		st.HealthDisabled = r.PostFormValue("health") != "on"
		healthInterval := strings.TrimSpace(r.PostFormValue("health_interval"))
		// The interval field is disabled, and so not posted, while checks are off.
		if _, posted := r.PostForm["health_interval"]; posted {
			st.HealthInterval, _ = strconv.Atoi(healthInterval)
		}
		if _, posted := r.PostForm["primary_color"]; posted {
			st.PrimaryColor = oneOf(r.PostFormValue("primary_color"), "", models.PrimaryColors...)
		}
		if _, posted := r.PostForm["logo_color"]; posted {
			st.LogoColor = oneOf(r.PostFormValue("logo_color"), "", models.LogoColors...)
		}
		if _, posted := r.PostForm["health_style"]; posted {
			st.HealthStyle = oneOf(r.PostFormValue("health_style"), models.HealthStyleBar, models.HealthStyleDots)
		}
		if err == nil && healthInterval != "" && (st.HealthInterval < models.HealthIntervalMin || st.HealthInterval > models.HealthIntervalMax) {
			err = i18n.Errorf("global.err.health_interval", models.HealthIntervalMin, models.HealthIntervalMax)
		}
	}

	for _, f := range []struct {
		name     string
		dst      *int
		lo, hi   int
		errorKey string
	}{
		{"login_max_client", &st.LoginMaxClient, models.LoginMaxMin, models.LoginMaxMax, "global.err.login_max"},
		{"login_max_account", &st.LoginMaxAccount, models.LoginMaxMin, models.LoginMaxMax, "global.err.login_max"},
		{"login_window", &st.LoginWindow, models.LoginWindowMin, models.LoginWindowMax, "global.err.login_window"},
	} {
		if _, posted := r.PostForm[f.name]; !posted || !has("login") {
			continue
		}
		raw := strings.TrimSpace(r.PostFormValue(f.name))
		n, convErr := strconv.Atoi(raw)
		*f.dst = n
		if raw == "" {
			*f.dst = 0
		} else if err == nil && (convErr != nil || n < f.lo || n > f.hi) {
			err = i18n.Errorf(f.errorKey, f.lo, f.hi)
		}
	}
	if _, posted := r.PostForm["login_exempt"]; posted && has("login") {
		exempt, bad := models.NormalizeIPList(r.PostFormValue("login_exempt"))
		st.LoginExempt = exempt
		if bad != "" {
			st.LoginExempt = r.PostFormValue("login_exempt")
			if err == nil {
				err = i18n.Errorf("access.err.ip", strconv.Quote(bad))
			}
		}
	}
	if _, posted := r.PostForm["access_session_hours"]; posted && has("login") {
		st.AccessSessionHours, _ = strconv.Atoi(r.PostFormValue("access_session_hours"))
		st.AccessRemember = r.PostFormValue("access_remember") == "on"
		if err == nil && !models.ValidSessionHours(st.AccessSessionHours) {
			err = i18n.Errorf("global.err.access_session")
		}
	}
	if _, posted := r.PostForm["turnstile_site_key"]; posted && has("login") {
		st.TurnstileEnabled = r.PostFormValue("turnstile_enabled") == "on"
		st.TurnstileSiteKey = strings.TrimSpace(r.PostFormValue("turnstile_site_key"))
		if secret := strings.TrimSpace(r.PostFormValue("turnstile_secret_key")); secret != "" {
			st.TurnstileSecretKey = secret
		} else if r.PostFormValue("clear_turnstile_secret") == "on" {
			st.TurnstileSecretKey = ""
		}
		if err == nil {
			err = s.checkTurnstileKeys(r, current, st)
		}
	}

	var f storageForm
	var storageErr error
	if has("storage") {
		f, storageErr = parseStorageForm(r)
		st.ConfigMode, st.ConfigDir, st.CaddyConfigDir = f.Mode, f.Dir, f.CaddyDir
		st.FileServerRoot = strings.TrimSpace(r.PostFormValue("file_server_root"))
		if storageErr == nil && st.FileServerRoot != "" && (!isAbsAnyOS(st.FileServerRoot) || strings.ContainsAny(st.FileServerRoot, "{}\"\n\r")) {
			storageErr = i18n.Errorf("global.err.file_root")
		}
		if err == nil && storageErr == nil && f.Mode == models.ConfigModeFile {
			storageErr = s.applier.Probe(st.CaddyAdminURL, f.Dir, f.CaddyDir)
		}
	}

	var warning error
	if err == nil && storageErr == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.settings_saved"), func(tx *models.Store) error {
			if err := tx.SaveGlobalSettings(st); err != nil {
				return err
			}
			if !has("storage") {
				return nil
			}
			return tx.SaveStorage(f.Mode, f.Dir, f.CaddyDir)
		})
	}
	if err != nil || storageErr != nil {
		if has("general") && st.CaddyAdminURL == "" {
			st.CaddyAdminURL = r.PostFormValue("caddy_admin_url")
		}
		if section == "" && err == nil {
			view = pageStorage
		}
		d := s.globalData(current)
		d.Settings = st
		d.Settings.CloudflareAPIToken = ""
		d.Settings.TurnstileSecretKey = ""
		d.Settings.MailPassword = ""
		if err != nil {
			d.Error = s.errText(r, err)
		}
		if storageErr != nil {
			d.StorageError = s.errText(r, storageErr)
		}
		s.renderSettings(w, r, http.StatusUnprocessableEntity, view, d)
		return
	}
	s.health.Kick()
	s.flashResult(w, r, s.T(r, "flash.settings_saved"), warning)
	http.Redirect(w, r, view.path, http.StatusSeeOther)
}

func (s *Server) globalExtraSave(w http.ResponseWriter, r *http.Request) {
	current, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	st := current
	st.GlobalExtra = strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("global_extra"), "\r\n", "\n"))
	if strings.Count(st.GlobalExtra, "{") != strings.Count(st.GlobalExtra, "}") {
		err = i18n.Errorf("global.err.extra_braces")
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.global_extra_saved"), func(tx *models.Store) error {
			return tx.SetSetting(models.KeyGlobalExtra, st.GlobalExtra)
		})
	}
	if err != nil {
		d := s.globalData(current)
		d.Settings.GlobalExtra = st.GlobalExtra
		d.ExtraError = s.errText(r, err)
		s.renderSettings(w, r, http.StatusUnprocessableEntity, pageCaddyfile, d)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.global_extra_saved"), warning)
	http.Redirect(w, r, pageCaddyfile.path, http.StatusSeeOther)
}

func (s *Server) globalImport(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	raw := strings.ReplaceAll(r.PostFormValue("caddyfile"), "\r\n", "\n")
	mode := caddy.ImportMode(r.PostFormValue("mode"))
	if mode != caddy.ImportMerge && mode != caddy.ImportReplace {
		mode = caddy.ImportMerge
	}

	renderErr := func(err error) {
		d := s.globalData(st)
		d.ImportText = raw
		d.ImportMode = string(mode)
		d.ImportError = s.errText(r, err)
		s.renderSettings(w, r, http.StatusUnprocessableEntity, pageCaddyfile, d)
	}

	parsed, err := caddy.ParseCaddyfile(raw)
	if err != nil {
		renderErr(err)
		return
	}

	var checkSets []string
	for _, st := range append(parsed.HeaderSets, parsed.Snippets...) {
		checkSets = append(checkSets, st.Name)
	}
	var stats caddy.ImportStats
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.imported", mode), func(tx *models.Store) error {
		var e error
		stats, e = caddy.ApplyImport(tx, parsed, mode)
		return e
	}, checkSets...)
	if err != nil {
		renderErr(err)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.imported", mode, stats.Proxies, stats.Redirects, stats.Headers, stats.Snippets), warning)
	http.Redirect(w, r, pageCaddyfile.path, http.StatusSeeOther)
}

func (s *Server) globalTest(w http.ResponseWriter, r *http.Request) {
	u, err := normalizeAdminURL(r.PostFormValue("url"))
	if err == nil && u == "" {
		err = caddy.ErrNoAdminURL
	}
	st := caddy.Status{Err: err}
	if err == nil {
		st = caddy.Test(u)
	}
	writeJSON(w, connectionTestResult{Reachable: st.Reachable, URL: st.URL, Error: s.errText(r, st.Err)})
}

type storageForm struct {
	Mode, Dir, CaddyDir string
}

func parseStorageForm(r *http.Request) (storageForm, error) {
	f := storageForm{
		Mode:     models.ConfigModeMemory,
		Dir:      strings.TrimSpace(r.PostFormValue("config_dir")),
		CaddyDir: strings.TrimSpace(r.PostFormValue("caddy_config_dir")),
	}
	if r.PostFormValue("config_mode") != models.ConfigModeFile {
		return f, nil
	}
	f.Mode = models.ConfigModeFile
	if f.Dir == "" {
		return f, i18n.Errorf("global.err.config_dir_empty")
	}
	if !filepath.IsAbs(f.Dir) {
		return f, i18n.Errorf("global.err.config_dir_abs")
	}
	if f.CaddyDir != "" && !isAbsAnyOS(f.CaddyDir) {
		return f, i18n.Errorf("global.err.caddy_dir_abs")
	}
	if strings.ContainsAny(f.Dir+f.CaddyDir, "{}\n\"") {
		return f, i18n.Errorf("global.err.dir_chars")
	}
	return f, nil
}

// isAbsAnyOS accepts absolute paths of the OS Caddy runs on, which may differ
// from the one CPM runs on.
func isAbsAnyOS(p string) bool {
	return strings.HasPrefix(p, "/") || filepath.IsAbs(p) ||
		(len(p) > 2 && p[1] == ':' && (p[2] == '/' || p[2] == '\\'))
}

// caddyStatus feeds the Caddy status on the Settings pages; it is fetched after the
// page has loaded because an unreachable Caddy takes seconds to time out.
func (s *Server) caddyStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, struct{ Reachable bool }{s.applier.Status().Reachable})
}

type connectionTestResult struct {
	Reachable bool
	URL       string
	Error     string
}

type storageTestResult struct {
	OK      bool
	Message string
}

func (s *Server) globalStorageTest(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	f, err := parseStorageForm(r)
	if err == nil && f.Mode != models.ConfigModeFile {
		err = i18n.Errorf("global.err.choose_file_mode")
	}
	if err == nil {
		err = s.applier.Probe(st.CaddyAdminURL, f.Dir, f.CaddyDir)
	}
	if err != nil {
		writeJSON(w, storageTestResult{Message: s.errText(r, err)})
		return
	}
	caddyDir := f.CaddyDir
	if caddyDir == "" {
		caddyDir = f.Dir
	}
	writeJSON(w, storageTestResult{OK: true, Message: s.T(r, "global.storage_test_ok", f.Dir, caddyDir)})
}

func (s *Server) historyView(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	e, err := s.store.GetHistory(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	d := historyDetail{HistoryEntry: e}
	if prev, err := s.store.PreviousHistory(id); err == nil {
		d.PrevID = prev.ID
		d.Changes = caddy.CompareConfigs(prev.Caddyfile, e.Caddyfile)
		d.Hunks = caddy.DiffLines(prev.Caddyfile, e.Caddyfile)
	} else {
		d.Changes.Initial = true
	}
	s.page(w, r, http.StatusOK, "history_view", s.T(r, "history.title", id), pageHistory.active, d)
}

func (s *Server) historyRollback(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.applier.Rollback(currentUserID(r), id); err != nil {
		setFlash(w, "danger", s.T(r, "flash.rollback_failed", s.errText(r, err)))
	} else {
		setFlash(w, "success", s.T(r, "flash.rollback_ok", id))
	}
	http.Redirect(w, r, pageHistory.path, http.StatusSeeOther)
}
