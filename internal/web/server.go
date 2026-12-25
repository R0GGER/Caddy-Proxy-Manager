package web

import (
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"cpm/internal/access"
	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/mail"
	"cpm/internal/models"
	assets "cpm/web"
)

type Server struct {
	store    *models.Store
	auth     *auth.Manager
	applier  *caddy.Applier
	logs     *logs.Store
	health   *health.Monitor
	r        *renderer
	favicons *faviconCache
	// bundledCaddy is true when CPM runs Caddy itself (all-in-one image).
	bundledCaddy bool
	access       *access.Manager
	// turnstileOff ignores the Turnstile settings (CPM_TURNSTILE=off).
	turnstileOff bool
	sendMail     mail.Sender
}

func New(store *models.Store, am *auth.Manager, applier *caddy.Applier, logStore *logs.Store, monitor *health.Monitor, bundledCaddy bool, opts ...Option) (http.Handler, error) {
	r, err := newRenderer(assets.FS)
	if err != nil {
		return nil, err
	}
	s := &Server{store: store, auth: am, applier: applier, logs: logStore, health: monitor, r: r, favicons: newFaviconCache(), bundledCaddy: bundledCaddy,
		access: access.NewManager(am.Signer("access")), sendMail: mail.Send}
	for _, o := range opts {
		o(s)
	}

	staticFS, err := fs.Sub(assets.FS, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheControl(http.FileServerFS(staticFS))))

	mux.HandleFunc("GET /setup", s.setupForm)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)

	user := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, am.RequireUser(h)) }
	admin := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, am.RequireAdmin(h)) }

	user("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hosts/proxy", http.StatusSeeOther)
	})
	user("POST /apply", s.reapply)
	user("POST /profile/language", s.profileLanguage)
	user("POST /profile/theme", s.profileTheme)
	user("GET /profile/password", s.profilePasswordForm)
	user("POST /profile/password", s.profilePassword)

	mux.HandleFunc("GET /password/forgot", s.forgotForm)
	mux.HandleFunc("POST /password/forgot", s.forgot)
	mux.HandleFunc("GET /password/reset", s.resetForm)
	mux.HandleFunc("POST /password/reset", s.reset)

	user("GET /hosts", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hosts/proxy", http.StatusSeeOther)
	})
	user("GET /favicon/{domain}", s.favicon)
	user("GET /hosts/health/stream", s.hostHealthStream)
	user("POST /hosts/health/toggle", s.hostHealthToggle)

	for _, kind := range []string{models.HostProxy, models.HostRedirect, models.HostFile} {
		user("POST /hosts/"+kind+"/bulk", s.hostBulk(kind))
		user("GET /hosts/"+kind+"/bulk/links", s.hostBulkLinksForm(kind))
		user("POST /hosts/"+kind+"/bulk/links", s.hostBulkLinks(kind))
		user("POST /hosts/"+kind+"/sort", s.hostSortSave(kind))
		user("POST /hosts/"+kind+"/order", s.hostOrderSave(kind))
		user("GET /hosts/separators/"+kind+"/{id}/form", s.separatorForm(kind))
		user("POST /hosts/separators/"+kind+"/{id}", s.separatorSave(kind))
		user("POST /hosts/separators/"+kind+"/{id}/delete", s.separatorDelete(kind))
	}

	user("GET /hosts/proxy", s.proxyList)
	user("GET /hosts/proxy/{id}/form", s.proxyForm)
	user("POST /hosts/proxy/{id}", s.proxySave)
	user("POST /hosts/proxy/{id}/toggle", s.proxyToggle)
	user("POST /hosts/proxy/{id}/delete", s.proxyDelete)

	user("GET /hosts/redirect", s.redirectList)
	user("GET /hosts/redirect/{id}/form", s.redirectForm)
	user("POST /hosts/redirect/{id}", s.redirectSave)
	user("POST /hosts/redirect/{id}/toggle", s.redirectToggle)
	user("POST /hosts/redirect/{id}/delete", s.redirectDelete)

	user("GET /hosts/file", s.fileList)
	user("GET /hosts/file/{id}/form", s.fileForm)
	user("POST /hosts/file/{id}", s.fileSave)
	user("POST /hosts/file/{id}/toggle", s.fileToggle)
	user("POST /hosts/file/{id}/delete", s.fileDelete)
	user("GET /hosts/file/{id}/files", s.fileBrowser)
	user("GET /hosts/file/{id}/files/download", s.fileDownload)
	user("POST /hosts/file/{id}/files/upload", s.fileUpload)
	user("POST /hosts/file/{id}/files/mkdir", s.fileMkdir)
	user("POST /hosts/file/{id}/files/delete", s.fileRemove)
	user("GET /hosts/file/{id}/files/move", s.fileMoveForm)
	user("POST /hosts/file/{id}/files/bulk", s.fileBulk)

	user("GET /certificates", s.certificatesPage)
	user("GET /certificates/{id}/form", s.certificateForm)
	user("POST /certificates/{id}", s.certificateSave)
	user("POST /certificates/{id}/delete", s.certificateDelete)
	user("POST /certificates/storage/renew", s.certificateRenew)
	user("POST /certificates/storage/delete", s.certificateStorageDelete)
	user("POST /certificates/storage/cleanup", s.certificateCleanup)
	user("POST /certificates/bulk", s.certificateBulk)

	for _, k := range []setKind{headerKind, snippetKind} {
		user("GET "+k.Path, s.setList(k))
		user("GET "+k.Path+"/{id}", s.setEdit(k))
		user("POST "+k.Path+"/{id}", s.setSave(k))
		user("POST "+k.Path+"/{id}/delete", s.setDelete(k))
		user("POST "+k.Path+"/templates/{name}/activate", s.setActivate(k))
	}

	// The Caddy connection, storage, login protection and raw global config
	// give control over Caddy and the data folder, so only administrators
	// change them; users keep the certificate and interface settings.
	user("GET /global", s.settingsHome)
	user("POST /global", s.globalSave)
	user("GET /global/certificates", s.settingsPage(pageCertificates))
	user("GET /global/interface", s.settingsPage(pageInterface))
	admin("GET /global/login", s.settingsPage(pageLogin))
	admin("GET /global/storage", s.settingsPage(pageStorage))
	admin("GET /global/caddyfile", s.settingsPage(pageCaddyfile))
	user("GET /global/history", s.settingsPage(pageHistory))
	admin("POST /global/extra", s.globalExtraSave)
	admin("POST /global/import", s.globalImport)
	admin("POST /global/test", s.globalTest)
	user("GET /status", s.caddyStatus)
	admin("POST /global/storage/test", s.globalStorageTest)

	user("GET /error-pages", s.errorPagesPage)
	user("POST /error-pages", s.errorPagesSave)
	user("POST /error-pages/default-site", s.defaultSiteSave)
	user("GET /error-pages/{code}", s.errorPagePreview)
	user("GET /global/history/{id}", s.historyView)
	user("POST /global/history/{id}/rollback", s.historyRollback)

	user("GET /options/plugins", s.pluginsPage)
	user("POST /options/plugins", s.pluginOptionsSave)
	user("POST /options/plugins/{key}", s.pluginSave)
	user("POST /options/plugins/files/{key}/upload", s.pluginFileUpload)
	user("GET /options/plugins/files/{key}/download", s.pluginFileDownload)
	user("POST /options/plugins/files/{key}/delete", s.pluginFileDelete)
	user("GET /plugins", http.RedirectHandler("/options/plugins", http.StatusMovedPermanently).ServeHTTP)

	user("GET /docs", s.docsPage)
	user("GET /docs/{page}", s.docsPage)
	user("GET /docs/images/{file}", s.docsImage)

	user("GET /logs", s.logsPage)
	user("GET /logs/entries", s.logsEntries)
	user("GET /logs/stream", s.logsStream)
	user("GET /logs/download", s.logsDownload)

	admin("GET /users", s.usersList)
	admin("GET /users/{id}/form", s.userForm)
	admin("POST /users/{id}", s.userSave)
	admin("POST /users/{id}/delete", s.userDelete)
	admin("GET /users/{id}/invite", s.userInviteForm)
	admin("POST /users/{id}/invite", s.userInvite)

	admin("GET /groups", s.groupsList)
	admin("GET /groups/{id}/form", s.groupForm)
	admin("POST /groups/{id}", s.groupSave)
	admin("POST /groups/{id}/delete", s.groupDelete)

	admin("GET /global/mail", s.settingsPage(pageMail))
	admin("POST /global/mail", s.mailSave)
	admin("POST /global/mail/test", s.mailTest)

	admin("GET /global/backup", s.settingsPage(pageBackup))
	admin("GET /global/backup/export", s.backupExport)
	admin("POST /global/backup/import", s.backupImport)

	admin("GET /access-rules", s.accessRulesList)
	admin("GET /access-rules/{id}/form", s.accessRuleForm)
	admin("POST /access-rules/{id}", s.accessRuleSave)
	admin("POST /access-rules/{id}/delete", s.accessRuleDelete)

	root := http.NewServeMux()
	root.Handle(access.Prefix+"/", s.accessRoutes(staticFS))
	root.Handle("/", am.CSRF(securityHeaders(mux)))
	return limitBody(am.LoggedIn, root), nil
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func cacheControl(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		next.ServeHTTP(w, r)
	})
}

// idParam parses the {id} path value; "new" yields 0.
func idParam(r *http.Request) (int64, bool) {
	v := r.PathValue("id")
	if v == "new" {
		return 0, true
	}
	id, err := strconv.ParseInt(v, 10, 64)
	return id, err == nil && id > 0
}

func formIDs(r *http.Request, key string) []int64 {
	var ids []int64
	for _, v := range r.PostForm[key] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func oneOf(v, def string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return def
}

func currentUserID(r *http.Request) int64 {
	if u := auth.UserFrom(r.Context()); u != nil {
		return u.ID
	}
	return 0
}

func isAdmin(r *http.Request) bool {
	u := auth.UserFrom(r.Context())
	return u != nil && u.IsAdmin
}

// localPath only allows redirects to paths on this site. Browsers drop tabs
// and line breaks from a URL and read a backslash as a slash, so "/<tab>/host"
// and "/./\host" would leave the site.
func localPath(p, def string) string {
	path := p
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		path = p[:i]
	}
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(path, `\`) ||
		strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return def
	}
	return p
}
