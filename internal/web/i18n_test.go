package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	assets "cpm/web"
)

var (
	templateKeyRe = regexp.MustCompile(`\b(?:t|th) "([a-z0-9_.]+)"`)
	goKeyRe       = regexp.MustCompile(`"((?:[a-z_]+\.)+[a-z0-9_]+)"`)
	jsKeyRe       = regexp.MustCompile(`\bt\('([a-z0-9_.]+)'`)
)

// TestMessageKeysExist checks that every message key used in templates, Go
// code and app.js exists in the English catalog.
func TestMessageKeysExist(t *testing.T) {
	need := map[string]string{}
	add := func(key, where string) { need[key] = where }

	pages, _ := fs.Glob(assets.FS, "templates/pages/*.html")
	for _, f := range append(pages, "templates/layout.html") {
		b, _ := fs.ReadFile(assets.FS, f)
		for _, m := range templateKeyRe.FindAllStringSubmatch(string(b), -1) {
			add(m[1], f)
		}
	}
	js, _ := fs.ReadFile(assets.FS, "static/app.js")
	for _, m := range jsKeyRe.FindAllStringSubmatch(string(js), -1) {
		add(m[1], "app.js")
	}

	// Go string literals that look like keys of a known namespace.
	namespaces := map[string]bool{}
	for k := range i18n.Messages(i18n.Default, "") {
		namespaces[strings.SplitN(k, ".", 2)[0]] = true
	}
	_ = filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, _ := os.ReadFile(path)
		for _, m := range goKeyRe.FindAllStringSubmatch(string(b), -1) {
			// A trailing "_" marks a prefix completed at runtime, listed below.
			if namespaces[strings.SplitN(m[1], ".", 2)[0]] && !strings.HasSuffix(m[1], "_") {
				add(m[1], path)
			}
		}
		return nil
	})
	// Keys built at runtime.
	for _, kind := range []string{"proxy", "redirect", "plugin"} {
		for _, state := range []string{"enabled", "disabled"} {
			add("flash."+kind+"_"+state, "handlers")
			add("note."+kind+"_"+state, "handlers")
		}
	}
	for _, k := range []setKind{headerKind, snippetKind} {
		add(k.Title, "setKind")
		add(k.Singular, "setKind")
		add(k.Intro, "setKind")
	}
	for _, code := range []string{"404", "503"} {
		add("errorpage."+code+".title", "errorpages.go")
		add("errorpage."+code+".text", "errorpages.go")
	}
	for _, c := range caddy.Categories {
		add("plugins.category."+c, "plugins.go")
	}
	for _, p := range caddy.Plugins {
		add("plugin."+p.Key+".description", "plugins.go")
		add("plugin."+p.Key+".setup", "plugins.go")
		for _, f := range p.Fields {
			add("plugin."+p.Key+".field."+f.Key+".label", "plugins.go")
		}
	}

	if len(need) < 100 {
		t.Fatalf("found only %d keys; is the scan broken?", len(need))
	}
	for k, where := range need {
		if !i18n.Has(k) {
			t.Errorf("%s: key %q missing in en.json", where, k)
		}
	}
}
