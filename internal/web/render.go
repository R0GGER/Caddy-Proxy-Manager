package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type Flash struct {
	Type    string // success, warning, danger, info
	Message string
	// Retry keeps the switch of a plugin on after enabling it was refused.
	Retry bool `json:",omitempty"`
}

type PageData struct {
	Title  string
	Active string
	User   *models.User
	CSRF   string
	Flash  *Flash
	Bare   bool
	// ShowHelp shows the Help menu in the navigation.
	ShowHelp bool
	// PrimaryColor is the data-bs-theme-primary value; empty means a color per menu item.
	PrimaryColor string
	// LogoColor is the Tabler color of the logo background, never empty.
	LogoColor string
	// Path is the current request URI, to return to after a language switch.
	Path string
	// CaddyVersion is shown in the footer, only to admins.
	CaddyVersion string
	// PasswordChange shows "Change password" in the user menu.
	PasswordChange bool
	D              any
}

// OptionsActive reports whether the Options dropdown should be highlighted.
func (d *PageData) OptionsActive() bool {
	switch d.Active {
	case "headers", "snippets", "error-pages", "option-plugins":
		return true
	}
	return false
}

// SettingsActive reports whether the Settings dropdown should be highlighted.
func (d *PageData) SettingsActive() bool {
	return strings.HasPrefix(d.Active, "settings-")
}

// PermissionsActive reports whether the Permissions dropdown should be highlighted.
func (d *PageData) PermissionsActive() bool {
	switch d.Active {
	case "users", "groups", "access-rules":
		return true
	}
	return false
}

// HelpActive reports whether the Help dropdown should be highlighted.
func (d *PageData) HelpActive() bool {
	return d.Active == "docs"
}

// renderer holds one parsed template set per language, so the t function
// is bound to the language and works in every template and sub-template.
type renderer struct {
	pages map[string]map[string]*template.Template
}

func newRenderer(fsys fs.FS) (*renderer, error) {
	assetVersion := strconv.FormatInt(time.Now().Unix(), 36)
	r := &renderer{pages: map[string]map[string]*template.Template{}}
	for _, l := range i18n.Languages {
		pages, err := parsePages(fsys, langFuncs(l.Code, assetVersion))
		if err != nil {
			return nil, err
		}
		r.pages[l.Code] = pages
	}
	return r, nil
}

func langFuncs(lang string, assetVersion string) template.FuncMap {
	dateFormat := i18n.T(lang, "fmt.datetime")
	return template.FuncMap{
		"asset": func(p string) string { return "/static/" + p + "?v=" + assetVersion },
		"t":     func(key string, args ...any) string { return i18n.T(lang, key, args...) },
		"th":    func(key string, args ...any) template.HTML { return i18n.HTML(lang, key, args...) },
		// tk translates a key built from parts, e.g. tk "plugin." .Key ".description".
		"tk":             func(parts ...string) string { return i18n.T(lang, strings.Join(parts, "")) },
		"lang":           func() string { return lang },
		"languages":      func() []i18n.Language { return i18n.Languages },
		"year":           func() int { return time.Now().Year() },
		"faviconSrc":     faviconSrc,
		"primaryColors":  func() []string { return models.PrimaryColors },
		"logoColors":     func() []string { return models.LogoColors },
		"badgeColors":    func() []string { return models.BadgeColors },
		"badgeIcons":     func() []string { return badgeIcons },
		"sessionChoices": func() []int { return models.SessionChoices },
		"sessionLabel":   func(h int) string { return i18n.T(lang, "session.hours_"+strconv.Itoa(h)) },
		"jsMessages": func() map[string]string {
			return i18n.Messages(lang, "js.")
		},
		"fmtTime": func(ts int64) string {
			if ts == 0 {
				return "-"
			}
			return time.Unix(ts, 0).Local().Format(dateFormat)
		},
		"fmtMinute": func(t time.Time) string {
			return t.Local().Format(strings.Replace(dateFormat, ":05", "", 1))
		},
		"gravatar": func(v any) string {
			u, ok := templateUser(v)
			if !ok {
				return ""
			}
			sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(u.Email))))
			return "https://gravatar.com/avatar/" + hex.EncodeToString(sum[:]) + "?s=80&d=404"
		},
		"initials": func(v any) string {
			u, ok := templateUser(v)
			if !ok {
				return "?"
			}
			src := u.Name
			if src == "" {
				src = u.Email
			}
			var out []rune
			for _, w := range strings.Fields(src) {
				out = append(out, []rune(strings.ToUpper(w))[0])
				if len(out) == 2 {
					break
				}
			}
			return string(out)
		},
		"split": models.SplitList,
		"lines": func(s string) int { return strings.Count(s, "\n") + 1 },
		"option": func(value, label, hint, current string) map[string]string {
			return map[string]string{"Value": value, "Label": label, "Hint": hint, "Current": current}
		},
		// dict builds a map from key/value pairs to pass several values to a sub-template.
		"dict": func(kv ...any) map[string]any {
			m := make(map[string]any, len(kv)/2)
			for i := 0; i+1 < len(kv); i += 2 {
				if k, ok := kv[i].(string); ok {
					m[k] = kv[i+1]
				}
			}
			return m
		},
	}
}

func templateUser(v any) (models.User, bool) {
	switch t := v.(type) {
	case *models.User:
		if t != nil {
			return *t, true
		}
	case models.User:
		return t, true
	}
	return models.User{}, false
}

func parsePages(fsys fs.FS, funcs template.FuncMap) (map[string]*template.Template, error) {
	base, err := template.New("base").Funcs(funcs).ParseFS(fsys, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	pageFiles, err := fs.Glob(fsys, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	pages := map[string]*template.Template{}
	for _, f := range pageFiles {
		t, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if _, err := t.ParseFS(fsys, f); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		pages[strings.TrimSuffix(path.Base(f), ".html")] = t
	}
	return pages, nil
}

func (r *renderer) execute(w http.ResponseWriter, status int, lang, page, tmpl string, data *PageData) {
	t, ok := r.pages[lang][page]
	if !ok {
		http.Error(w, "template "+page+" missing", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, tmpl, data); err != nil {
		log.Printf("render %s/%s: %v", page, tmpl, err)
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", lang)
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// ---- server helpers ----

// lang is the UI language of the request.
func (s *Server) lang(r *http.Request) string {
	return auth.Language(r)
}

// T translates key into the language of the request.
func (s *Server) T(r *http.Request, key string, args ...any) string {
	return i18n.T(s.lang(r), key, args...)
}

// errText renders err in the language of the request.
func (s *Server) errText(r *http.Request, err error) string {
	return i18n.Localize(s.lang(r), err)
}

func (s *Server) pageData(w http.ResponseWriter, r *http.Request, title, active string, d any) *PageData {
	user := auth.UserFrom(r.Context())
	showHelp, primary, logo, pwChange := true, "", models.LogoColorDefault, user != nil && user.IsAdmin
	if st, err := s.store.GetSettings(); err == nil {
		showHelp, primary = !st.HelpDisabled, st.PrimaryColor
		logo = oneOf(st.LogoColor, models.LogoColorDefault, models.LogoColors...)
		pwChange = user != nil && (user.IsAdmin || st.PasswordChangeAllowed)
	}
	caddyVersion := ""
	if user != nil && user.IsAdmin {
		caddyVersion = s.applier.Version()
	}
	return &PageData{
		Title:          title,
		Active:         active,
		User:           user,
		CSRF:           auth.CSRFToken(r.Context()),
		Flash:          popFlash(w, r),
		ShowHelp:       showHelp,
		PrimaryColor:   primary,
		LogoColor:      logo,
		Path:           r.URL.RequestURI(),
		CaddyVersion:   caddyVersion,
		PasswordChange: pwChange,
		D:              d,
	}
}

func (s *Server) page(w http.ResponseWriter, r *http.Request, status int, name, title, active string, d any) {
	s.r.execute(w, status, s.lang(r), name, "layout", s.pageData(w, r, title, active, d))
}

func (s *Server) barePage(w http.ResponseWriter, r *http.Request, status int, name, title string, d any) {
	pd := s.pageData(w, r, title, "", d)
	pd.Bare = true
	s.r.execute(w, status, s.lang(r), name, "layout", pd)
}

// fragment renders the "fragment" template of a page, used for modal content.
func (s *Server) fragment(w http.ResponseWriter, r *http.Request, status int, name string, d any) {
	s.r.execute(w, status, s.lang(r), name, "fragment", &PageData{
		User: auth.UserFrom(r.Context()),
		CSRF: auth.CSRFToken(r.Context()),
		D:    d,
	})
}

const flashCookie = "cpm_flash"

func setFlash(w http.ResponseWriter, typ, msg string) {
	writeFlash(w, Flash{Type: typ, Message: msg})
}

func writeFlash(w http.ResponseWriter, f Flash) {
	b, _ := json.Marshal(f)
	http.SetCookie(w, &http.Cookie{
		Name: flashCookie, Value: base64.RawURLEncoding.EncodeToString(b),
		Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func popFlash(w http.ResponseWriter, r *http.Request) *Flash {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: "", Path: "/", MaxAge: -1})
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil
	}
	var f Flash
	if json.Unmarshal(raw, &f) != nil || f.Message == "" {
		return nil
	}
	return &f
}

// flashResult sets a success flash, or a warning when the change was saved
// but could not be applied to Caddy.
func (s *Server) flashResult(w http.ResponseWriter, r *http.Request, success string, warning error) {
	if warning != nil {
		setFlash(w, "warning", s.errText(r, warning))
		return
	}
	setFlash(w, "success", success)
}

// ajaxRedirect tells app.js to navigate after a successful modal submit.
func ajaxRedirect(w http.ResponseWriter, url string) {
	w.Header().Set("X-Redirect", url)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("error: %v", err)
	http.Error(w, s.T(r, "error.internal", s.errText(r, err)), http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
