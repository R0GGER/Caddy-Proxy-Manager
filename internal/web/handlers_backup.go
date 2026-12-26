package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"cpm/internal/caddy"
	"cpm/internal/export"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// backupWarningsShown is the number of missing secrets, and of skipped
// references, named in the flash.
const backupWarningsShown = 5

func (s *Server) backupExport(w http.ResponseWriter, r *http.Request) {
	caddyfile, _ := s.applier.Preview()
	secrets := r.PostFormValue("include_secrets") == "on"
	b, err := export.Build(s.store, caddyfile, secrets)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	name := "cpm-export-"
	if secrets {
		name += "secrets-"
	}
	name += time.Now().Format("20060102-150405") + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(b)
}

func (s *Server) backupImport(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	mode := caddy.ImportMode(r.PostFormValue("mode"))
	if mode != caddy.ImportMerge && mode != caddy.ImportReplace {
		mode = caddy.ImportMerge
	}
	renderErr := func(err error) {
		d := s.globalData(st)
		d.ImportMode = string(mode)
		d.ImportError = s.errText(r, err)
		s.renderSettings(w, r, http.StatusUnprocessableEntity, pageBackup, d)
	}

	f, _, err := r.FormFile("bundle")
	if err != nil {
		renderErr(i18n.Errorf("backup.err_no_file"))
		return
	}
	defer f.Close()
	b, err := export.Parse(f)
	if err != nil {
		renderErr(err)
		return
	}

	// Nobody gets access to CPM before the administrator has seen the accounts.
	admins, err := export.AdminChanges(s.store, b, currentUserID(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if len(admins) > 0 {
		if confirm := adminConfirm(admins); r.PostFormValue("confirm_admins") != confirm {
			d := s.globalData(st)
			d.ImportMode = string(mode)
			d.AdminChanges, d.AdminConfirm = admins, confirm
			s.renderSettings(w, r, http.StatusUnprocessableEntity, pageBackup, d)
			return
		}
	}

	var stats export.Stats
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.backup_imported", mode), func(tx *models.Store) error {
		var e error
		stats, e = export.Apply(tx, b, mode, currentUserID(r))
		return e
	}, b.SetNames()...)
	if err != nil {
		renderErr(err)
		return
	}
	if warning == nil {
		if st, err := s.store.GetSettings(); err == nil {
			for _, h := range b.FileHosts {
				_ = ensureFolder(st, h.Folder)
			}
		}
	}
	s.health.Kick()

	msg := s.T(r, "flash.backup_imported", mode, stats.ProxyHosts, stats.RedirectHosts, stats.FileHosts,
		stats.HeaderSets, stats.Snippets, stats.Plugins, stats.AccessRules, stats.Users, stats.Groups, stats.Certificates)
	typ := "success"
	add := func(text string) { typ, msg = "warning", msg+" "+text }
	if warning != nil {
		add(s.errText(r, warning))
	}
	if len(stats.MissingSecrets) > 0 {
		add(s.T(r, "backup.secrets_missing", s.backupList(r, stats.MissingSecrets)))
	}
	if warning == nil && len(stats.Warnings) > 0 {
		add(s.T(r, "backup.warn_skipped", s.backupList(r, stats.Warnings)))
	}
	setFlash(w, typ, msg)
	http.Redirect(w, r, pageBackup.path, http.StatusSeeOther)
}

// adminConfirm is a hash of the list, so a confirmation only counts for the
// accounts that were shown.
func adminConfirm(list []export.AdminChange) string {
	raw, _ := json.Marshal(list)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// backupList joins the first messages and counts the rest.
func (s *Server) backupList(r *http.Request, errs []error) string {
	var out []string
	for _, e := range errs[:min(len(errs), backupWarningsShown)] {
		out = append(out, s.errText(r, e))
	}
	if more := len(errs) - backupWarningsShown; more > 0 {
		out = append(out, s.T(r, "backup.warn_more", more))
	}
	return strings.Join(out, "; ")
}
