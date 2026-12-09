package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"cpm/internal/caddy"
	"cpm/internal/export"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// backupWarningsShown is the number of skipped references named in the flash.
const backupWarningsShown = 5

func (s *Server) backupExport(w http.ResponseWriter, r *http.Request) {
	caddyfile, _ := s.applier.Preview()
	b, err := export.Build(s.store, caddyfile)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	name := "cpm-export-" + time.Now().Format("20060102-150405") + ".json"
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
	switch {
	case warning != nil:
		setFlash(w, "warning", msg+" "+s.errText(r, warning))
	case len(stats.Warnings) > 0:
		var skipped []string
		for _, e := range stats.Warnings[:min(len(stats.Warnings), backupWarningsShown)] {
			skipped = append(skipped, s.errText(r, e))
		}
		if more := len(stats.Warnings) - backupWarningsShown; more > 0 {
			skipped = append(skipped, s.T(r, "backup.warn_more", more))
		}
		setFlash(w, "warning", msg+" "+s.T(r, "backup.warn_skipped", strings.Join(skipped, "; ")))
	default:
		setFlash(w, "success", msg)
	}
	http.Redirect(w, r, pageBackup.path, http.StatusSeeOther)
}
