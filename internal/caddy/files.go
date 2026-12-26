package caddy

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cpm/internal/i18n"
)

const (
	fileMode = 0o640
	dirMode  = 0o750
	probe    = ".probe.caddy"
)

// WriteFiles writes the output of GenerateFiles into dir. The managed
// subdirectory is built next to the old one and swapped in, so files of
// removed hosts disappear and Caddy never sees a half written set. A main
// Caddyfile that was not written by CPM is backed up once before it is
// replaced.
func WriteFiles(dir string, files []File) error {
	if strings.TrimSpace(dir) == "" {
		return i18n.Errorf("files.no_dir")
	}
	var main *File
	for i, f := range files {
		if f.Path == MainFile {
			main = &files[i]
			continue
		}
		if !strings.HasPrefix(f.Path, ManagedDir+"/") || strings.Contains(f.Path, "..") {
			return i18n.Errorf("files.invalid_path", f.Path)
		}
	}
	if main == nil {
		return i18n.Errorf("files.no_main")
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return i18n.Errorf("files.mkdir", dir, err)
	}
	if err := backupForeign(dir); err != nil {
		return err
	}

	managed := filepath.Join(dir, ManagedDir)
	staging := managed + ".new"
	old := managed + ".old"
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	for _, sub := range []string{dirHeaders, dirSnippets, dirSites} {
		if err := os.MkdirAll(filepath.Join(staging, sub), dirMode); err != nil {
			return i18n.Errorf("files.write_in", dir, err)
		}
	}
	for _, f := range files {
		if f.Path == MainFile {
			continue
		}
		path := filepath.Join(staging, filepath.FromSlash(strings.TrimPrefix(f.Path, ManagedDir+"/")))
		if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(f.Content), fileMode); err != nil {
			return i18n.Errorf("files.write", f.Path, err)
		}
	}

	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if _, err := os.Stat(managed); err == nil {
		if err := os.Rename(managed, old); err != nil {
			return i18n.Errorf("files.replace_dir", managed, err)
		}
	}
	if err := os.Rename(staging, managed); err != nil {
		_ = os.Rename(old, managed)
		return i18n.Errorf("files.replace_dir", managed, err)
	}
	_ = os.RemoveAll(old)

	return writeAtomic(filepath.Join(dir, MainFile), []byte(main.Content))
}

// EnsureBootstrap writes a minimal Caddyfile at path when it does not exist,
// so Caddy can start on an empty bind mount and CPM reaches its Admin API.
// An existing file is left alone.
func EnsureBootstrap(path, adminListen string) error {
	if _, err := os.Stat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return i18n.Errorf("files.mkdir", filepath.Dir(path), err)
	}
	content := "{\n}\n"
	if v := strings.TrimSpace(adminListen); v != "" {
		content = "{\n\tadmin " + v + "\n}\n"
	}
	return writeAtomic(path, []byte(content))
}

// snapshot holds the content of the files that CPM manages in a config dir, by
// path relative to that dir.
type snapshot struct {
	dir   string
	files map[string][]byte
}

// managedPaths are the entries of a config dir that CPM writes.
var managedPaths = []string{ManagedDir, CertDir, MainFile}

func takeSnapshot(dir string) (snapshot, error) {
	s := snapshot{dir: dir, files: map[string][]byte{}}
	if strings.TrimSpace(dir) == "" {
		return s, i18n.Errorf("files.no_dir")
	}
	err := s.walk(func(rel, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return i18n.Errorf("files.read", path, err)
		}
		s.files[rel] = data
		return nil
	})
	return s, err
}

// walk calls fn for every file below the managed paths that exists.
func (s snapshot) walk(fn func(rel, path string) error) error {
	for _, name := range managedPaths {
		err := filepath.WalkDir(filepath.Join(s.dir, name), func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(s.dir, path)
			if err != nil {
				return err
			}
			return fn(rel, path)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// restore puts the files back as they were and removes the ones added since.
// The main Caddyfile goes last, after everything it refers to.
func (s snapshot) restore() error {
	var errs []error
	write := func(rel string, data []byte) {
		path := filepath.Join(s.dir, rel)
		if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
			return
		}
		if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
			errs = append(errs, err)
			return
		}
		if err := writeAtomic(path, data); err != nil {
			errs = append(errs, err)
		}
	}
	for rel, data := range s.files {
		if rel != MainFile {
			write(rel, data)
		}
	}
	if data, ok := s.files[MainFile]; ok {
		write(MainFile, data)
	}
	errs = append(errs, s.walk(func(rel, path string) error {
		if _, ok := s.files[rel]; ok {
			return nil
		}
		return os.Remove(path)
	}))
	return errors.Join(errs...)
}

func writeAtomic(path string, data []byte) error {
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	if err := os.WriteFile(tmp, data, fileMode); err != nil {
		return i18n.Errorf("files.write", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return i18n.Errorf("files.write", path, err)
	}
	return nil
}

// isManaged reports whether a main Caddyfile was written by CPM.
func isManaged(content string) bool {
	return strings.HasPrefix(content, ManagedMarker) ||
		strings.HasPrefix(content, legacyManagedMarker)
}

func backupForeign(dir string) error {
	path := filepath.Join(dir, MainFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return i18n.Errorf("files.read", path, err)
	}
	if isManaged(string(data)) {
		return nil
	}
	backup := fmt.Sprintf("%s.cpm-backup-%s", path, time.Now().Format("20060102-150405"))
	if err := os.WriteFile(backup, data, fileMode); err != nil {
		return i18n.Errorf("files.backup", path, err)
	}
	return nil
}

// ProbeFiles checks that CPM can write into dir and that Caddy reads the same
// files at caddyDir: it writes a probe snippet and lets Caddy adapt a
// Caddyfile that imports it.
func ProbeFiles(dir, caddyDir string, client *Client) error {
	if strings.TrimSpace(dir) == "" {
		return i18n.Errorf("files.no_dir")
	}
	managed := filepath.Join(dir, ManagedDir)
	if err := os.MkdirAll(managed, dirMode); err != nil {
		return i18n.Errorf("files.probe_write", dir, err)
	}
	path := filepath.Join(managed, probe)
	if err := os.WriteFile(path, []byte("(cpm_probe) {\n\trespond \"ok\"\n}\n"), fileMode); err != nil {
		return i18n.Errorf("files.probe_write", managed, err)
	}
	defer os.Remove(path)

	if caddyDir == "" {
		caddyDir = dir
	}
	caddyPath := strings.TrimRight(strings.ReplaceAll(caddyDir, `\`, "/"), "/") + "/" + ManagedDir + "/" + probe
	if _, err := client.Adapt("import " + quoteArg(caddyPath) + "\n"); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			return i18n.Errorf("files.probe_read", caddyPath, apiErr.Message)
		}
		return err
	}
	return nil
}
