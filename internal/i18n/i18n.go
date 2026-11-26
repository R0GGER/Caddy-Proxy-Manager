// Package i18n holds the UI translations. Messages are flat key/value pairs
// per language in web/locales/<lang>.json; "{0}", "{1}", ... are replaced by
// the arguments. A key missing in a language falls back to English.
package i18n

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	assets "cpm/web"
)

// Default is the language used when neither the user nor the browser picks
// a supported one, and the fallback for missing keys.
const Default = "en"

type Language struct {
	Code string
	Name string // in the language itself
}

// Languages lists the supported languages in menu order.
var Languages = []Language{
	{"en", "English"},
	{"nl", "Nederlands"},
	{"de", "Deutsch"},
	{"fr", "Français"},
	{"es", "Español"},
	{"it", "Italiano"},
	{"pl", "Polski"},
	{"sv", "Svenska"},
	{"nb", "Norsk bokmål"},
}

var catalogs map[string]map[string]string

func init() {
	c, err := Load(assets.FS)
	if err != nil {
		panic(err)
	}
	catalogs = c
}

// Load reads locales/<lang>.json for every supported language.
func Load(fsys fs.FS) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	for _, l := range Languages {
		f := path.Join("locales", l.Code+".json")
		b, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, err
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out[l.Code] = m
	}
	return out, nil
}

// Supported reports whether lang is one of Languages.
func Supported(lang string) bool {
	_, ok := catalogs[lang]
	return ok
}

// Has reports whether key exists in the English catalog.
func Has(key string) bool {
	_, ok := catalogs[Default][key]
	return ok
}

func lookup(lang, key string) string {
	if m, ok := catalogs[lang][key]; ok {
		return m
	}
	if m, ok := catalogs[Default][key]; ok {
		return m
	}
	return key
}

// T returns the message for key in lang with the arguments filled in.
func T(lang, key string, args ...any) string {
	return fill(lookup(lang, key), lang, args, func(s string) string { return s })
}

// HTML is T for messages that contain markup; the arguments are escaped.
func HTML(lang, key string, args ...any) template.HTML {
	return template.HTML(fill(lookup(lang, key), lang, args, html.EscapeString))
}

func fill(msg, lang string, args []any, escape func(string) string) string {
	if len(args) == 0 {
		return msg
	}
	pairs := make([]string, 0, 2*len(args))
	for i, a := range args {
		pairs = append(pairs, "{"+strconv.Itoa(i)+"}", escape(Arg(lang, a)))
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}

// Arg formats one message argument; translatable errors are translated too.
func Arg(lang string, a any) string {
	switch v := a.(type) {
	case Localizer:
		return v.Localize(lang)
	case error:
		return v.Error()
	default:
		return fmt.Sprint(v)
	}
}

// Messages returns all messages of lang whose key starts with prefix.
func Messages(lang, prefix string) map[string]string {
	out := map[string]string{}
	for k := range catalogs[Default] {
		if strings.HasPrefix(k, prefix) {
			out[k] = lookup(lang, k)
		}
	}
	return out
}

// Match picks the best supported language from an Accept-Language header,
// or "" when none matches.
func Match(acceptLanguage string) string {
	type pref struct {
		lang string
		q    float64
	}
	var prefs []pref
	for _, part := range strings.Split(acceptLanguage, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				q = f
			}
		}
		base, _, _ := strings.Cut(strings.ToLower(tag), "-")
		if base == "no" || base == "nn" {
			base = "nb"
		}
		if q > 0 && Supported(base) {
			prefs = append(prefs, pref{base, q})
		}
	}
	sort.SliceStable(prefs, func(i, j int) bool { return prefs[i].q > prefs[j].q })
	if len(prefs) == 0 {
		return ""
	}
	return prefs[0].lang
}

// Resolve returns the user's preference when supported, else the browser
// language, else Default.
func Resolve(preference, acceptLanguage string) string {
	if Supported(preference) {
		return preference
	}
	if l := Match(acceptLanguage); l != "" {
		return l
	}
	return Default
}

// Localizer is an error or value that can render itself in a language.
type Localizer interface {
	Localize(lang string) string
}

// Error is a translatable error. Error() renders it in English, e.g. for logs.
type Error struct {
	Key  string
	Args []any
}

func Errorf(key string, args ...any) *Error {
	return &Error{Key: key, Args: args}
}

func (e *Error) Error() string               { return T(Default, e.Key, e.Args...) }
func (e *Error) Localize(lang string) string { return T(lang, e.Key, e.Args...) }

// Unwrap exposes error arguments, so errors.Is and errors.As see through.
func (e *Error) Unwrap() []error {
	var errs []error
	for _, a := range e.Args {
		if err, ok := a.(error); ok {
			errs = append(errs, err)
		}
	}
	return errs
}

// Localize renders err in lang when it is translatable, else err.Error().
func Localize(lang string, err error) string {
	if err == nil {
		return ""
	}
	return Arg(lang, err)
}
