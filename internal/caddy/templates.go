package caddy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"cpm/internal/caddy/templates"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

const (
	templateVersionFile = ".version"
	// templateKeyPrefix selects the messages the visitor pages use.
	templateKeyPrefix = "tpl."
	assetFileMode     = 0o644
	assetDirMode      = 0o755
)

type templateFile struct {
	path string
	data []byte
}

var (
	templateOnce    sync.Once
	templateFiles   []templateFile
	templateVersion string
)

// TemplateVersion is a hash of the embedded template files and translations.
func TemplateVersion() string {
	loadTemplates()
	return templateVersion
}

// loadTemplates collects the files below <root>/.cpm-assets: the embedded
// assets with the version filled in, and one i18n/<lang>.json per language.
func loadTemplates() {
	templateOnce.Do(func() {
		var files []templateFile
		err := fs.WalkDir(templates.FS, "assets", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := templates.FS.ReadFile(p)
			if err != nil {
				return err
			}
			files = append(files, templateFile{strings.TrimPrefix(p, "assets/"), b})
			return nil
		})
		if err != nil {
			panic(err)
		}
		for _, l := range i18n.Languages {
			msgs := map[string]string{}
			for k, v := range i18n.Messages(l.Code, templateKeyPrefix) {
				msgs[strings.TrimPrefix(k, templateKeyPrefix)] = v
			}
			b, err := json.Marshal(msgs)
			if err != nil {
				panic(err)
			}
			files = append(files, templateFile{"i18n/" + l.Code + ".json", b})
		}

		h := sha256.New()
		for _, f := range files {
			h.Write([]byte(f.path))
			h.Write([]byte{0})
			h.Write(f.data)
			h.Write([]byte{0})
		}
		templateVersion = hex.EncodeToString(h.Sum(nil))[:12]
		for i, f := range files {
			if strings.HasSuffix(f.path, ".html") {
				files[i].data = []byte(strings.ReplaceAll(string(f.data), templates.VersionPlaceholder, templateVersion))
			}
		}
		templateFiles = files
	})
}

// usesTemplates reports whether a generated Caddyfile serves the templates.
func usesTemplates(s models.Settings, caddyfile string) bool {
	return strings.Contains(caddyfile, s.TemplateAssetsPath())
}

// WriteTemplateAssets writes the templates to <root>/.cpm-assets unless the
// version there is already current. The folder is built next to the old one
// and swapped in, so Caddy never serves a mix of two versions.
func WriteTemplateAssets(root string) error {
	loadTemplates()
	rootDir := filepath.FromSlash(root + "/")
	if info, err := os.Stat(rootDir); err != nil || !info.IsDir() {
		return i18n.Errorf("files.templates_unreachable", root+"/")
	}
	target := filepath.Join(rootDir, models.TemplateAssetsDir)
	if b, err := os.ReadFile(filepath.Join(target, templateVersionFile)); err == nil && strings.TrimSpace(string(b)) == templateVersion {
		return nil
	}

	staging := target + ".new"
	old := target + ".old"
	if err := os.RemoveAll(staging); err != nil {
		return i18n.Errorf("files.templates_write", target, err)
	}
	for _, f := range append(templateFiles, templateFile{templateVersionFile, []byte(templateVersion + "\n")}) {
		p := filepath.Join(staging, filepath.FromSlash(path.Clean(f.path)))
		if err := os.MkdirAll(filepath.Dir(p), assetDirMode); err != nil {
			return i18n.Errorf("files.templates_write", target, err)
		}
		if err := os.WriteFile(p, f.data, assetFileMode); err != nil {
			return i18n.Errorf("files.templates_write", target, err)
		}
	}
	if err := os.RemoveAll(old); err != nil {
		return i18n.Errorf("files.templates_write", target, err)
	}
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, old); err != nil {
			return i18n.Errorf("files.templates_write", target, err)
		}
	}
	if err := os.Rename(staging, target); err != nil {
		_ = os.Rename(old, target)
		return i18n.Errorf("files.templates_write", target, err)
	}
	_ = os.RemoveAll(old)
	return nil
}
