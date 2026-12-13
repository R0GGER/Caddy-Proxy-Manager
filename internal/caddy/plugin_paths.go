package caddy

import (
	"maps"
	"path"
	"path/filepath"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

// PathFile marks a path field whose value is a file picked from the plugin folder.
const PathFile = "file"

// Sources of a path field, stored as <key>_source.
const (
	SourceFolder = "folder"
	SourceCustom = "custom"
)

// UsesFiles reports whether the plugin has a path field and so gets a folder
// for uploaded files.
func (d PluginDef) UsesFiles() bool {
	for _, f := range d.Fields {
		if f.Path != "" {
			return true
		}
	}
	return false
}

// PathSource returns where a path field points to. A field with a stored
// value but no source predates the plugin folder and stays custom.
func PathSource(p models.Plugin, key string) string {
	switch s := p.Settings[key+"_source"]; s {
	case SourceFolder, SourceCustom:
		return s
	}
	if strings.TrimSpace(p.Settings[key]) != "" {
		return SourceCustom
	}
	return SourceFolder
}

// FolderPath returns the path a field resolves to in folder mode; file is the
// picked file name for PathFile fields.
func FolderPath(f PluginField, dir, file string) string {
	switch f.Path {
	case PathFile:
		if file == "" {
			return ""
		}
		return dir + "/" + file
	case ".":
		return dir
	}
	return dir + "/" + f.Path
}

// resolvePluginPaths rewrites path fields in folder mode to absolute paths
// inside the plugin folder, so the plugin functions only see final paths.
// The plugins are copied; the input map is left untouched.
func resolvePluginPaths(plugins map[string]models.Plugin, s models.Settings) (map[string]models.Plugin, error) {
	out := maps.Clone(plugins)
	for _, def := range Plugins {
		p, ok := out[def.Key]
		if !ok || !def.UsesFiles() {
			continue
		}
		settings := maps.Clone(p.Settings)
		if settings == nil {
			settings = map[string]string{}
		}
		dir := s.PluginDir(def.Key)
		for _, f := range def.Fields {
			if f.Path == "" || PathSource(p, f.Key) != SourceFolder {
				continue
			}
			v := FolderPath(f, dir, path.Base(strings.TrimSpace(settings[f.Key])))
			if f.Path == PathFile && strings.TrimSpace(settings[f.Key]) == "" {
				v = ""
				if p.Enabled && f.Default != "" {
					return nil, i18n.Errorf("generator.plugin_error", def.Name, i18n.Errorf("plugin.err.no_file"))
				}
			}
			// Caddy rejects an Include glob without matches, so an empty
			// folder adds nothing.
			if strings.Contains(f.Path, "*") {
				if m, _ := filepath.Glob(filepath.FromSlash(v)); len(m) == 0 {
					v = ""
				}
			}
			settings[f.Key] = v
		}
		p.Settings = settings
		out[def.Key] = p
	}
	return out, nil
}
