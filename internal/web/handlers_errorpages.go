package web

import (
	"net/http"
	"strconv"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type errorPagesData struct {
	Page404      string
	Page503      string
	Lang         string
	Error        string
	Default      models.DefaultSite
	DefaultError string
}

func newErrorPagesData(st models.Settings) errorPagesData {
	lang := caddy.ErrorPageLanguage(st.ErrorPageLang)
	return errorPagesData{
		Page404: caddy.ErrorPageHTML(404, st.ErrorPage404, lang),
		Page503: caddy.ErrorPageHTML(503, st.ErrorPage503, lang),
		Lang:    lang,
		Default: st.DefaultSite,
	}
}

func (s *Server) errorPagesPage(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "error_pages", s.T(r, "nav.error_pages"), "error-pages", newErrorPagesData(st))
}

func (s *Server) defaultSiteSave(w http.ResponseWriter, r *http.Request) {
	current, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := models.DefaultSite{
		Mode: oneOf(r.PostFormValue("mode"), models.DefaultSiteCaddy,
			models.DefaultSite404, models.DefaultSiteAbort, models.DefaultSiteRedirect, models.DefaultSiteHTML),
		Redirect: strings.TrimSpace(r.PostFormValue("redirect")),
		HTML:     strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("html"), "\r\n", "\n")),
		HTTPS:    r.PostFormValue("https") == "on",
		Domain:   strings.ToLower(strings.TrimSpace(r.PostFormValue("domain"))),
	}
	if d.HTTPS && d.Mode != models.DefaultSiteCaddy {
		switch {
		case d.Domain == "":
			err = i18n.Errorf("errorpages.err.domain_required")
		case !domainRe.MatchString(d.Domain) || strings.ContainsAny(d.Domain, "*:"):
			err = i18n.Errorf("errorpages.err.domain_invalid", strconv.Quote(d.Domain))
		}
	}
	switch {
	case err != nil:
	case d.Mode == models.DefaultSiteRedirect:
		err = caddy.ValidateRedirectURL(d.Redirect)
	case d.Mode == models.DefaultSiteHTML:
		if d.HTML == "" {
			err = i18n.Errorf("errorpages.err.html_empty")
		} else {
			err = caddy.ValidateErrorPage(404, d.HTML)
		}
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.default_site_saved"), func(tx *models.Store) error {
			return tx.SaveDefaultSite(d)
		})
	}
	if err != nil {
		data := newErrorPagesData(current)
		data.Default = d
		data.DefaultError = s.errText(r, err)
		s.page(w, r, http.StatusUnprocessableEntity, "error_pages", s.T(r, "nav.error_pages"), "error-pages", data)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.default_site_saved"), warning)
	http.Redirect(w, r, "/error-pages", http.StatusSeeOther)
}

// errorPageValue normalizes a posted error page; the built-in page (in any
// language) and an empty field are both stored as "" so later default updates
// and language changes still apply.
func errorPageValue(r *http.Request, code int) string {
	key := "error_page_" + strconv.Itoa(code)
	if r.PostFormValue(key+"_reset") == "on" {
		return ""
	}
	v := strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(key), "\r\n", "\n"))
	if caddy.IsDefaultErrorPage(code, v) {
		return ""
	}
	return v
}

func (s *Server) errorPagesSave(w http.ResponseWriter, r *http.Request) {
	page404 := errorPageValue(r, 404)
	page503 := errorPageValue(r, 503)
	lang := r.PostFormValue("error_page_lang")
	if !i18n.Supported(lang) {
		lang = s.lang(r)
	}
	err := caddy.ValidateErrorPage(404, page404)
	if err == nil {
		err = caddy.ValidateErrorPage(503, page503)
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.error_pages_saved"), func(tx *models.Store) error {
			return tx.SaveErrorPages(page404, page503, lang)
		})
	}
	if err != nil {
		current, _ := s.store.GetSettings()
		data := newErrorPagesData(current)
		data.Page404 = caddy.ErrorPageHTML(404, page404, lang)
		data.Page503 = caddy.ErrorPageHTML(503, page503, lang)
		data.Lang = lang
		data.Error = s.errText(r, err)
		s.page(w, r, http.StatusUnprocessableEntity, "error_pages", s.T(r, "nav.error_pages"), "error-pages", data)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.error_pages_saved"), warning)
	http.Redirect(w, r, "/error-pages", http.StatusSeeOther)
}

func (s *Server) errorPagePreview(w http.ResponseWriter, r *http.Request) {
	code, err := strconv.Atoi(r.PathValue("code"))
	if err != nil || (code != 404 && code != 503) {
		http.NotFound(w, r)
		return
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	custom := st.ErrorPage404
	if code == 503 {
		custom = st.ErrorPage503
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// User-supplied HTML must not run scripts on the manager's origin.
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data: https:; font-src data: https:")
	w.Write([]byte(caddy.ErrorPageHTML(code, custom, st.ErrorPageLang)))
}
