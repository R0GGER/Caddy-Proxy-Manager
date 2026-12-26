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

	root := http.NewServeMux()
	root.Handle(access.Prefix+"/", s.accessRoutes(staticFS))
	root.Handle("/", am.CSRF(securityHeaders(s.routes(staticFS).mux)))
	return limitBody(am.LoggedIn, root), nil
}

// route is a registered pattern; public routes work without a session.
type route struct {
	pattern string
	public  bool
}

// router registers every route as either public or admin and remembers which,
// because http.ServeMux cannot list its patterns. Register routes only through
// these methods, so that the route tests see them.
type router struct {
	mux    *http.ServeMux
	guard  func(http.Handler) http.Handler
	routes []route
}

// public registers a route that is open to everyone.
func (rt *router) public(pattern string, h http.HandlerFunc) {
	rt.routes = append(rt.routes, route{pattern, true})
	rt.mux.Handle(pattern, h)
}

// admin registers a route that only administrators can open.
func (rt *router) admin(pattern string, h http.HandlerFunc) {
	rt.routes = append(rt.routes, route{pattern, false})
	rt.mux.Handle(pattern, rt.guard(h))
}

// routes registers the pages of CPM itself; accessRoutes has the login pages
// for protected hosts.
func (s *Server) routes(staticFS fs.FS) *router {
	rt := &router{mux: http.NewServeMux(), guard: s.auth.RequireAdmin}
	public, admin := rt.public, rt.admin

	public("GET /static/", http.StripPrefix("/static/", cacheControl(http.FileServerFS(staticFS))).ServeHTTP)

	public("GET /setup", s.setupForm)
	public("POST /setup", s.setup)
	public("GET /login", s.loginForm)
	public("POST /login", s.login)
	public("POST /logout", s.logout)

	admin("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hosts/proxy", http.StatusSeeOther)
	})
	admin("POST /apply", s.reapply)
	admin("POST /profile/language", s.profileLanguage)
	admin("POST /profile/theme", s.profileTheme)
	admin("GET /profile/password", s.profilePasswordForm)
	admin("POST /profile/password", s.profilePassword)
	admin("POST /profile/revoke-sessions", s.profileRevokeSessions)

	public("GET /password/forgot", s.forgotForm)
	public("POST /password/forgot", s.forgot)
	public("GET /password/reset", s.resetForm)
	public("POST /password/reset", s.reset)

	admin("GET /hosts", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hosts/proxy", http.StatusSeeOther)
	})
	admin("GET /favicon/{domain}", s.favicon)
	admin("GET /hosts/health/stream", s.hostHealthStream)
	admin("POST /hosts/health/toggle", s.hostHealthToggle)

	for _, kind := range []string{models.HostProxy, models.HostRedirect, models.HostFile} {
		admin("POST /hosts/"+kind+"/bulk", s.hostBulk(kind))
		admin("GET /hosts/"+kind+"/bulk/links", s.hostBulkLinksForm(kind))
		admin("POST /hosts/"+kind+"/bulk/links", s.hostBulkLinks(kind))
		admin("POST /hosts/"+kind+"/sort", s.hostSortSave(kind))
		admin("POST /hosts/"+kind+"/order", s.hostOrderSave(kind))
		admin("GET /hosts/separators/"+kind+"/{id}/form", s.separatorForm(kind))
		admin("POST /hosts/separators/"+kind+"/{id}", s.separatorSave(kind))
		admin("POST /hosts/separators/"+kind+"/{id}/delete", s.separatorDelete(kind))
	}

	admin("GET /hosts/proxy", s.proxyList)
	admin("GET /hosts/proxy/{id}/form", s.proxyForm)
	admin("POST /hosts/proxy/{id}", s.proxySave)
	admin("POST /hosts/proxy/{id}/toggle", s.proxyToggle)
	admin("POST /hosts/proxy/{id}/delete", s.proxyDelete)

	admin("GET /hosts/redirect", s.redirectList)
	admin("GET /hosts/redirect/{id}/form", s.redirectForm)
	admin("POST /hosts/redirect/{id}", s.redirectSave)
	admin("POST /hosts/redirect/{id}/toggle", s.redirectToggle)
	admin("POST /hosts/redirect/{id}/delete", s.redirectDelete)

	admin("GET /hosts/file", s.fileList)
	admin("GET /hosts/file/{id}/form", s.fileForm)
	admin("POST /hosts/file/{id}", s.fileSave)
	admin("POST /hosts/file/{id}/toggle", s.fileToggle)
	admin("POST /hosts/file/{id}/delete", s.fileDelete)
	admin("GET /hosts/file/{id}/files", s.fileBrowser)
	admin("GET /hosts/file/{id}/files/download", s.fileDownload)
	admin("POST /hosts/file/{id}/files/upload", s.fileUpload)
	admin("POST /hosts/file/{id}/files/mkdir", s.fileMkdir)
	admin("POST /hosts/file/{id}/files/delete", s.fileRemove)
	admin("GET /hosts/file/{id}/files/move", s.fileMoveForm)
	admin("POST /hosts/file/{id}/files/bulk", s.fileBulk)

	admin("GET /certificates", s.certificatesPage)
	admin("GET /certificates/{id}/form", s.certificateForm)
	admin("POST /certificates/{id}", s.certificateSave)
	admin("POST /certificates/{id}/delete", s.certificateDelete)
	admin("POST /certificates/storage/renew", s.certificateRenew)
	admin("POST /certificates/storage/delete", s.certificateStorageDelete)
	admin("POST /certificates/storage/cleanup", s.certificateCleanup)
	admin("POST /certificates/bulk", s.certificateBulk)

	for _, k := range []setKind{headerKind, snippetKind} {
		admin("GET "+k.Path, s.setList(k))
		admin("GET "+k.Path+"/{id}", s.setEdit(k))
		admin("POST "+k.Path+"/{id}", s.setSave(k))
		admin("POST "+k.Path+"/{id}/delete", s.setDelete(k))
		admin("POST "+k.Path+"/templates/{name}/activate", s.setActivate(k))
	}

	admin("GET /global", s.settingsPage(pageGlobal))
	admin("POST /global", s.globalSave)
	admin("GET /global/certificates", s.settingsPage(pageCertificates))
	admin("GET /global/interface", s.settingsPage(pageInterface))
	admin("GET /global/login", s.settingsPage(pageLogin))
	admin("GET /global/storage", s.settingsPage(pageStorage))
	admin("GET /global/caddyfile", s.settingsPage(pageCaddyfile))
	admin("GET /global/history", s.settingsPage(pageHistory))
	admin("POST /global/extra", s.globalExtraSave)
	admin("POST /global/import", s.globalImport)
	admin("POST /global/test", s.globalTest)
	admin("GET /status", s.caddyStatus)
	admin("POST /global/storage/test", s.globalStorageTest)

	admin("GET /error-pages", s.errorPagesPage)
	admin("POST /error-pages", s.errorPagesSave)
	admin("POST /error-pages/default-site", s.defaultSiteSave)
	admin("GET /error-pages/{code}", s.errorPagePreview)
	admin("GET /global/history/{id}", s.historyView)
	admin("POST /global/history/{id}/rollback", s.historyRollback)

	admin("GET /options/plugins", s.pluginsPage)
	admin("POST /options/plugins", s.pluginOptionsSave)
	admin("POST /options/plugins/{key}", s.pluginSave)
	admin("POST /options/plugins/files/{key}/upload", s.pluginFileUpload)
	admin("GET /options/plugins/files/{key}/download", s.pluginFileDownload)
	admin("POST /options/plugins/files/{key}/delete", s.pluginFileDelete)
	admin("GET /plugins", http.RedirectHandler("/options/plugins", http.StatusMovedPermanently).ServeHTTP)

	admin("GET /docs", s.docsPage)
	admin("GET /docs/{page}", s.docsPage)
	admin("GET /docs/images/{file}", s.docsImage)

	admin("GET /logs", s.logsPage)
	admin("GET /logs/entries", s.logsEntries)
	admin("GET /logs/stream", s.logsStream)
	admin("GET /logs/download", s.logsDownload)

	admin("GET /users", s.usersList)
	admin("GET /users/{id}/form", s.userForm)
	admin("POST /users/{id}", s.userSave)
	admin("POST /users/{id}/delete", s.userDelete)
	admin("GET /users/{id}/invite", s.userInviteForm)
	admin("POST /users/{id}/invite", s.userInvite)
	admin("POST /users/{id}/revoke-sessions", s.userRevokeSessions)

	admin("GET /groups", s.groupsList)
	admin("GET /groups/{id}/form", s.groupForm)
	admin("POST /groups/{id}", s.groupSave)
	admin("POST /groups/{id}/delete", s.groupDelete)

	admin("GET /global/mail", s.settingsPage(pageMail))
	admin("POST /global/mail", s.mailSave)
	admin("POST /global/mail/test", s.mailTest)

	admin("GET /global/backup", s.settingsPage(pageBackup))
	admin("POST /global/backup/export", s.backupExport)
	admin("POST /global/backup/import", s.backupImport)

	admin("GET /access-rules", s.accessRulesList)
	admin("GET /access-rules/{id}/form", s.accessRuleForm)
	admin("POST /access-rules/{id}", s.accessRuleSave)
	admin("POST /access-rules/{id}/delete", s.accessRuleDelete)

	return rt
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
