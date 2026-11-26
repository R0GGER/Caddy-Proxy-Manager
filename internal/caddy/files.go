package caddy

import (
	"errors"
	"fmt"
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

func backupForeign(dir string) error {
	path := filepath.Join(dir, MainFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return i18n.Errorf("files.read", path, err)
	}
	if strings.HasPrefix(string(data), ManagedMarker) {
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
