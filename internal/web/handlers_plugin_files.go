package web

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type pluginFilesCard struct {
	Def     caddy.PluginDef
	Enabled bool
	Dir     string
	Files   []fileEntry
}

// pluginFileList lists the regular files in a plugin folder, sorted by name.
// A missing folder has no files.
func pluginFileList(st models.Settings, key string) []fileEntry {
	entries, err := os.ReadDir(filepath.FromSlash(st.PluginDir(key)))
	if err != nil {
		return nil
	}
	var out []fileEntry
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, fileEntry{Name: e.Name(), Bytes: info.Size(), Size: formatSize(info.Size()), ModTime: info.ModTime().Unix()})
	}
	slices.SortFunc(out, func(a, b fileEntry) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

func fileRootReachable(st models.Settings) bool {
	info, err := os.Stat(filepath.FromSlash(st.FileRoot() + "/"))
	return err == nil && info.IsDir()
}

// pluginFilesParam returns the plugin of the request when it uses files;
// other plugins have no folder. Disabled plugins are accepted, so the files
// can be in place before the plugin is switched on.
func (s *Server) pluginFilesParam(w http.ResponseWriter, r *http.Request) (caddy.PluginDef, bool) {
	def, ok := caddy.PluginByKey(r.PathValue("key"))
	if !ok || !def.UsesFiles() {
		http.NotFound(w, r)
		return def, false
	}
	return def, true
}

// openPluginDir opens the folder of a plugin as an os.Root and creates it on
// first use.
func (s *Server) openPluginDir(key string) (*os.Root, error) {
	st, err := s.store.GetSettings()
	if err != nil {
		return nil, err
	}
	return openPluginRoot(st, key)
}

func openPluginRoot(st models.Settings, key string) (*os.Root, error) {
	dir := st.PluginDir(key)
	if !fileRootReachable(st) {
		return nil, i18n.Errorf("files.unreachable", dir, errUnreachable)
	}
	if err := ensureFolder(st, models.PluginAssetsDir+"/"+key); err != nil {
		return nil, err
	}
	return os.OpenRoot(filepath.FromSlash(dir))
}

// savePluginUpload stores the file posted in field in the plugin folder and
// returns its name; "" when no file was posted.
func (s *Server) savePluginUpload(r *http.Request, key, field string) (string, error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File[field]) == 0 {
		return "", nil
	}
	fh := r.MultipartForm.File[field][0]
	name := path.Base(strings.ReplaceAll(fh.Filename, `\`, "/"))
	if !validName(name) {
		return "", i18n.Errorf("files.err.name", name)
	}
	root, err := s.openPluginDir(key)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := fh.Open()
	if err != nil {
		return "", i18n.Errorf("files.err.failed", name, err)
	}
	defer f.Close()
	if err := writeRootFile(root, name, f); err != nil {
		return "", i18n.Errorf("files.err.failed", name, err)
	}
	return name, nil
}

func pluginFilesURL(key string) string {
	return "/options/plugins?tab=upload#plugin-files-" + key
}

func (s *Server) pluginFileUpload(w http.ResponseWriter, r *http.Request) {
	def, ok := s.pluginFilesParam(w, r)
	if !ok {
		return
	}
	back := pluginFilesURL(def.Key)
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			setFlash(w, "danger", s.T(r, "files.err.too_large", formatSize(maxUploadBytes)))
		} else {
			setFlash(w, "danger", s.T(r, "files.err.failed", s.T(r, "files.upload"), err))
		}
		filesDone(w, r, back)
		return
	}
	defer r.MultipartForm.RemoveAll()
	fail := func(err error) {
		setFlash(w, "danger", s.errText(r, err))
		filesDone(w, r, back)
	}
	uploads := r.MultipartForm.File["files"]
	if len(uploads) == 0 {
		fail(i18n.Errorf("files.err.no_files"))
		return
	}
	root, err := s.openPluginDir(def.Key)
	if err != nil {
		fail(err)
		return
	}
	defer root.Close()
	saved := 0
	for _, fh := range uploads {
		name := path.Base(strings.ReplaceAll(fh.Filename, `\`, "/"))
		if !validName(name) {
			fail(i18n.Errorf("files.err.name", name))
			return
		}
		f, err := fh.Open()
		if err != nil {
			fail(i18n.Errorf("files.err.failed", name, err))
			return
		}
		err = writeRootFile(root, name, f)
		f.Close()
		if err != nil {
			fail(i18n.Errorf("files.err.failed", name, err))
			return
		}
		saved++
	}
	setFlash(w, "success", s.T(r, "flash.plugin_files_uploaded", saved, def.Name))
	filesDone(w, r, back)
}

func (s *Server) pluginFileDownload(w http.ResponseWriter, r *http.Request) {
	def, ok := s.pluginFilesParam(w, r)
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	if !validName(name) {
		http.NotFound(w, r)
		return
	}
	root, err := s.openPluginDir(def.Key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	attachment(w, name)
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func (s *Server) pluginFileDelete(w http.ResponseWriter, r *http.Request) {
	def, ok := s.pluginFilesParam(w, r)
	if !ok {
		return
	}
	name := r.PostFormValue("name")
	err := func() error {
		if !validName(name) {
			return i18n.Errorf("files.err.name", name)
		}
		root, err := s.openPluginDir(def.Key)
		if err != nil {
			return err
		}
		defer root.Close()
		if err := root.Remove(name); errors.Is(err, fs.ErrNotExist) {
			return i18n.Errorf("files.err.not_found", name)
		} else if err != nil {
			return i18n.Errorf("files.err.failed", name, err)
		}
		return nil
	}()
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		setFlash(w, "success", s.T(r, "flash.files_deleted", name))
	}
	http.Redirect(w, r, pluginFilesURL(def.Key), http.StatusSeeOther)
}
