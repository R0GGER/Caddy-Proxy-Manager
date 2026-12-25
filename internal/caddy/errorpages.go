package caddy

import (
	"embed"
	"html/template"
	"net/url"
	"strconv"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

// Reserved snippet names rendered by the generator for the error pages.
const (
	ErrorSnippet404    = "cpm_error_404"
	DisabledSnippet    = "cpm_disabled"
	DefaultSiteSnippet = "cpm_default_site"
	ReservedPrefix     = "cpm_"
	heredocMarker      = "CPM_HTML"
	MaxErrorPageSize   = 256 << 10
)

//go:embed errorpages/*.html
var errorPageFS embed.FS

// defaultPages holds the built-in pages per status code and language.
var defaultPages = renderDefaultPages()

func renderDefaultPages() map[int]map[string]string {
	out := map[int]map[string]string{}
	for _, code := range []int{404, 503} {
		c := strconv.Itoa(code)
		t := template.Must(template.ParseFS(errorPageFS, "errorpages/"+c+".html"))
		out[code] = map[string]string{}
		for _, l := range i18n.Languages {
			var b strings.Builder
			if err := t.Execute(&b, map[string]string{
				"Lang":  l.Code,
				"Title": i18n.T(l.Code, "errorpage."+c+".title"),
				"Text":  i18n.T(l.Code, "errorpage."+c+".text"),
			}); err != nil {
				panic(err)
			}
			// A Windows checkout can embed the pages with CRLF line endings.
			out[code][l.Code] = strings.ReplaceAll(b.String(), "\r\n", "\n")
		}
	}
	return out
}

// ErrorPageLanguage returns lang when supported, otherwise the default language.
func ErrorPageLanguage(lang string) string {
	if i18n.Supported(lang) {
		return lang
	}
	return i18n.Default
}

// DefaultErrorPage returns the built-in HTML for 404 or 503 in lang.
func DefaultErrorPage(code int, lang string) string {
	if code != 404 {
		code = 503
	}
	return defaultPages[code][ErrorPageLanguage(lang)]
}

// IsDefaultErrorPage reports whether html is the built-in page in any language.
func IsDefaultErrorPage(code int, html string) bool {
	html = strings.TrimSpace(strings.ReplaceAll(html, "\r\n", "\n"))
	for _, l := range i18n.Languages {
		if html == strings.TrimSpace(DefaultErrorPage(code, l.Code)) {
			return true
		}
	}
	return false
}

// ErrorPageHTML returns custom when set, otherwise the built-in page in lang.
func ErrorPageHTML(code int, custom, lang string) string {
	if strings.TrimSpace(custom) != "" {
		return custom
	}
	return DefaultErrorPage(code, lang)
}

// ValidateErrorPage checks that custom HTML can be embedded in a heredoc.
func ValidateErrorPage(code int, html string) error {
	if len(html) > MaxErrorPageSize {
		return i18n.Errorf("errorpages.too_large", code, MaxErrorPageSize>>10)
	}
	if strings.Contains(html, heredocMarker) {
		return i18n.Errorf("errorpages.marker", code, heredocMarker)
	}
	return nil
}

func errorPageSnippet(code int, custom, lang string, extraHeaders []string) (string, error) {
	return htmlResponse(ErrorPageHTML(code, custom, lang), code, extraHeaders)
}

// defaultSiteBody renders the catch-all response for unknown hosts, or nil
// when Caddy's own behaviour is kept.
func defaultSiteBody(d models.DefaultSite) ([]string, error) {
	switch d.Mode {
	case models.DefaultSite404:
		return []string{"import " + ErrorSnippet404}, nil
	case models.DefaultSiteAbort:
		return []string{"abort"}, nil
	case models.DefaultSiteRedirect:
		if err := ValidateRedirectURL(d.Redirect); err != nil {
			return nil, err
		}
		return []string{"redir " + quoteArg(strings.TrimSpace(d.Redirect)) + " 302"}, nil
	case models.DefaultSiteHTML:
		if strings.TrimSpace(d.HTML) == "" {
			return nil, i18n.Errorf("errorpages.default_html_empty")
		}
		body, err := htmlResponse(d.HTML, 404, nil)
		if err != nil {
			return nil, err
		}
		return []string{body}, nil
	}
	return nil, nil
}

// ValidateRedirectURL checks the redirect target for unknown hosts.
func ValidateRedirectURL(raw string) error {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(raw, " \t\n{}\"") {
		return i18n.Errorf("errorpages.default_redirect_invalid")
	}
	return nil
}

func htmlResponse(html string, code int, extraHeaders []string) (string, error) {
	html = strings.TrimSpace(strings.ReplaceAll(html, "\r\n", "\n"))
	if err := ValidateErrorPage(code, html); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, h := range extraHeaders {
		b.WriteString(h + "\n")
	}
	b.WriteString("header Content-Type \"text/html; charset=utf-8\"\n")
	b.WriteString("header Cache-Control \"no-store\"\n")
	b.WriteString("respond <<" + heredocMarker + "\n")
	b.WriteString(indent(html))
	b.WriteString("\t" + heredocMarker + " " + strconv.Itoa(code))
	return b.String(), nil
}
