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

const historyVisible = 5

type globalData struct {
	Settings    models.Settings
	HasToken    bool
	Preview     string
	PreviewErr  string
	History     []models.HistoryEntry
	HistoryShow int
	HistoryMore int
	Status      caddy.Status
	Error       string
	ImportText  string
	ImportMode  string
	ImportError string
	// Files is the generated file set in file mode.
	Files        []caddy.File
	StorageError string
}

func (s *Server) globalData(r *http.Request, st models.Settings) globalData {
	d := globalData{Settings: st, HasToken: st.CloudflareAPIToken != ""}
	d.Settings.CloudflareAPIToken = ""
	var err error
	if d.Preview, err = s.applier.Preview(); err != nil {
		d.PreviewErr = s.errText(r, err)
	} else {
		d.Files, _ = s.applier.Files()
	}
	d.History, _ = s.store.ListHistory(50)
	d.HistoryShow = historyVisible
	if n := len(d.History) - historyVisible; n > 0 {
		d.HistoryMore = n
	}
	d.Status = s.applier.Status()
	return d
}

func (s *Server) globalPage(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "global", s.T(r, "nav.settings"), "global", s.globalData(r, st))
}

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
	st := current
	st.AdminListen = strings.TrimSpace(r.PostFormValue("admin_listen"))
	st.ACMEEmail = strings.TrimSpace(r.PostFormValue("acme_email"))
	st.DryRun = r.PostFormValue("dry_run") == "on"
	st.FaviconsDisabled = r.PostFormValue("favicons") != "on"
	st.FileServerRoot = strings.TrimSpace(r.PostFormValue("file_server_root"))
	st.GlobalExtra = strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("global_extra"), "\r\n", "\n"))
	if token := strings.TrimSpace(r.PostFormValue("cloudflare_api_token")); token != "" {
		st.CloudflareAPIToken = token
	} else if r.PostFormValue("clear_cloudflare_token") == "on" {
		st.CloudflareAPIToken = ""
	}

	st.LogAddress = strings.TrimSpace(r.PostFormValue("log_address"))
	st.LogLevel = oneOf(r.PostFormValue("log_level"), "INFO", "DEBUG", "INFO", "WARN", "ERROR")

	st.CaddyAdminURL, err = normalizeAdminURL(r.PostFormValue("caddy_admin_url"))
	if err == nil && st.LogAddress != "" {
		if host, port, e := net.SplitHostPort(st.LogAddress); e != nil || host == "" || port == "" || strings.ContainsAny(st.LogAddress, " \t{}") {
			err = i18n.Errorf("global.err.log_address")
		}
	}
	if err == nil && st.FileServerRoot != "" && (!isAbsAnyOS(st.FileServerRoot) || strings.ContainsAny(st.FileServerRoot, "{}\"\n\r")) {
		err = i18n.Errorf("global.err.file_root")
	}
	if err == nil && strings.ContainsAny(st.AdminListen, " \t{}") {
		err = i18n.Errorf("global.err.admin_listen")
	}
	if err == nil && strings.Count(st.GlobalExtra, "{") != strings.Count(st.GlobalExtra, "}") {
		err = i18n.Errorf("global.err.extra_braces")
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.settings_saved"), func(tx *models.Store) error {
			return tx.SaveGlobalSettings(st)
		})
	}
	if err != nil {
		if st.CaddyAdminURL == "" {
			st.CaddyAdminURL = r.PostFormValue("caddy_admin_url")
		}
		d := s.globalData(r, current)
		d.Settings = st
		d.Settings.CloudflareAPIToken = ""
		d.Error = s.errText(r, err)
		s.page(w, r, http.StatusUnprocessableEntity, "global", s.T(r, "nav.settings"), "global", d)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.settings_saved"), warning)
	http.Redirect(w, r, "/global", http.StatusSeeOther)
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
		d := s.globalData(r, st)
		d.ImportText = raw
		d.ImportMode = string(mode)
		d.ImportError = s.errText(r, err)
		s.page(w, r, http.StatusUnprocessableEntity, "global", s.T(r, "nav.settings"), "global", d)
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
	http.Redirect(w, r, "/global", http.StatusSeeOther)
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

func (s *Server) globalStorageSave(w http.ResponseWriter, r *http.Request) {
	current, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	f, err := parseStorageForm(r)
	if err == nil && f.Mode == models.ConfigModeFile {
		err = s.applier.Probe(current.CaddyAdminURL, f.Dir, f.CaddyDir)
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.storage_changed"), func(tx *models.Store) error {
			return tx.SaveStorage(f.Mode, f.Dir, f.CaddyDir)
		})
	}
	if err != nil {
		d := s.globalData(r, current)
		d.Settings.ConfigMode, d.Settings.ConfigDir, d.Settings.CaddyConfigDir = f.Mode, f.Dir, f.CaddyDir
		d.StorageError = s.errText(r, err)
		s.page(w, r, http.StatusUnprocessableEntity, "global", s.T(r, "nav.settings"), "global", d)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.storage_saved"), warning)
	http.Redirect(w, r, "/global", http.StatusSeeOther)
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
	s.page(w, r, http.StatusOK, "history_view", s.T(r, "history.title", id), "global", e)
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
	http.Redirect(w, r, "/global", http.StatusSeeOther)
}
