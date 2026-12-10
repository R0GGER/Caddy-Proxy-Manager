package caddy

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cpm/internal/caddy/templates"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

func TestWriteTemplateAssets(t *testing.T) {
	root := t.TempDir()
	if err := WriteTemplateAssets(root); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, models.TemplateAssetsDir)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	version := TemplateVersion()
	if strings.TrimSpace(read(".version")) != version {
		t.Fatal("version file not written")
	}
	for _, tpl := range models.FileTemplates {
		page := read(tpl + ".html")
		if strings.Contains(page, templates.VersionPlaceholder) || !strings.Contains(page, "/.cpm/common.js?v="+version) {
			t.Errorf("%s.html: version not filled in", tpl)
		}
		read(tpl + ".js")
	}
	read("vendor/exifr/lite.umd.js")
	var nl map[string]string
	if err := json.Unmarshal([]byte(read("i18n/nl.json")), &nl); err != nil || nl["gallery.slideshow"] != i18n.T("nl", "tpl.gallery.slideshow") {
		t.Fatalf("i18n/nl.json: %v %v", nl["gallery.slideshow"], err)
	}

	// An unchanged version leaves the files alone; a different one rewrites them.
	marker := filepath.Join(dir, "gallery.js")
	if err := os.WriteFile(marker, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplateAssets(root); err != nil || read("gallery.js") != "changed" {
		t.Fatalf("rewritten although the version is the same: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplateAssets(root); err != nil || read("gallery.js") == "changed" {
		t.Fatalf("not rewritten after a version change: %v", err)
	}
	if _, err := os.Stat(dir + ".new"); !os.IsNotExist(err) {
		t.Error("staging folder left behind")
	}

	if err := WriteTemplateAssets(filepath.Join(root, "missing")); err == nil {
		t.Error("a missing root must fail")
	}
}

func TestUsesTemplates(t *testing.T) {
	st := models.Settings{}
	in := Input{Settings: st, FileHosts: []models.FileHost{{ID: 1, Domains: "f.example.com", Scheme: "auto", Folder: "f", Enabled: true}}}
	flat, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if usesTemplates(st, flat) {
		t.Error("no listing, but templates detected")
	}
	// Caddy's own listing uses listing.html from the assets too.
	in.FileHosts[0].Browse = true
	if flat, _ = Generate(in); !usesTemplates(st, flat) {
		t.Error("listing template not detected")
	}
	in.FileHosts[0].Template = "wiki"
	if flat, _ = Generate(in); !usesTemplates(st, flat) {
		t.Error("template not detected")
	}
}

// TestTemplateMessageKeys checks that every t("...") key of the template
// scripts exists as tpl.<key> in en.json.
func TestTemplateMessageKeys(t *testing.T) {
	keyRe := regexp.MustCompile(`\bt\("([a-z0-9_.]+)"`)
	files, _ := fs.Glob(templates.FS, "assets/*.js")
	if len(files) < 3 {
		t.Fatalf("found only %d scripts", len(files))
	}
	n := 0
	for _, f := range files {
		b, _ := fs.ReadFile(templates.FS, f)
		for _, m := range keyRe.FindAllStringSubmatch(string(b), -1) {
			n++
			if !i18n.Has(templateKeyPrefix + m[1]) {
				t.Errorf("%s: key %q missing in en.json", f, templateKeyPrefix+m[1])
			}
		}
	}
	if n < 25 {
		t.Fatalf("found only %d keys; is the scan broken?", n)
	}
}
