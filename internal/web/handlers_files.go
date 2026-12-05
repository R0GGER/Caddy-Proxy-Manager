package web

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

const (
	maxUploadBytes  = 2 << 30
	maxExtractBytes = 4 << 30
	maxExtractFiles = 100000
)

var errUnreachable = errors.New("file server root unreachable")

type fileEntry struct {
	Name, Path string
	Dir        bool
	Size       string
	Bytes      int64
	ModTime    int64
}

type crumb struct {
	Name, Path string
	Last       bool
}

type fileBrowserData struct {
	Host        models.FileHost
	HostDir     string
	Dir         string
	Crumbs      []crumb
	Entries     []fileEntry
	Unreachable bool
	MaxUpload   string
}

// openHostDir opens the folder of a file host as an os.Root, so no path
// below it can escape the folder, not even through symlinks.
func (s *Server) openHostDir(h models.FileHost) (*os.Root, string, error) {
	st, err := s.store.GetSettings()
	if err != nil {
		return nil, "", err
	}
	dir := st.FilePath(h.Folder)
	if info, err := os.Stat(filepath.FromSlash(st.FileRoot() + "/")); err != nil || !info.IsDir() {
		return nil, dir, i18n.Errorf("files.unreachable", dir, errUnreachable)
	}
	if err := ensureFolder(st, h.Folder); err != nil {
		return nil, dir, err
	}
	root, err := os.OpenRoot(filepath.FromSlash(dir))
	return root, dir, err
}

// cleanRel turns a path from the browser into a path relative to the host
// folder; "." is the folder itself. Leading "../" segments are dropped.
func cleanRel(p string) string {
	c := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, `\`, "/")), "/")
	if c == "" {
		return "."
	}
	return c
}

func validName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 || strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func formatSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func browserURL(id int64, dir string) string {
	u := fmt.Sprintf("/hosts/file/%d/files", id)
	if dir != "." && dir != "" {
		u += "?path=" + url.QueryEscape(dir)
	}
	return u
}

// filesDone sends the browser back to the file list; uploads come from
// XMLHttpRequest and follow the X-Redirect header instead.
func filesDone(w http.ResponseWriter, r *http.Request, to string) {
	if r.Header.Get("X-Requested-With") != "" {
		ajaxRedirect(w, to)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) fileHostParam(w http.ResponseWriter, r *http.Request) (models.FileHost, bool) {
	id, ok := idParam(r)
	if !ok || id == 0 {
		http.NotFound(w, r)
		return models.FileHost{}, false
	}
	h, err := s.store.GetFileHost(id)
	if err != nil {
		http.NotFound(w, r)
		return h, false
	}
	return h, true
}

func (s *Server) fileBrowser(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	d := fileBrowserData{Host: h, Dir: cleanRel(r.URL.Query().Get("path")), MaxUpload: formatSize(maxUploadBytes)}
	title := s.T(r, "files.title", h.Domains)
	root, dir, err := s.openHostDir(h)
	d.HostDir = dir
	if errors.Is(err, errUnreachable) {
		d.Unreachable = true
		s.page(w, r, http.StatusOK, "file_browser", title, "file", d)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer root.Close()

	entries, err := fs.ReadDir(root.FS(), d.Dir)
	if err != nil {
		setFlash(w, "danger", s.T(r, "files.err.not_found", d.Dir))
		http.Redirect(w, r, browserURL(h.ID, "."), http.StatusSeeOther)
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		fe := fileEntry{Name: e.Name(), Path: path.Join(d.Dir, e.Name()), Dir: e.IsDir(), ModTime: info.ModTime().Unix()}
		if !fe.Dir {
			fe.Bytes = info.Size()
			fe.Size = formatSize(fe.Bytes)
		}
		d.Entries = append(d.Entries, fe)
	}
	slices.SortFunc(d.Entries, func(a, b fileEntry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	d.Crumbs = []crumb{{Name: path.Base(h.Folder), Path: "."}}
	if d.Dir != "." {
		acc := ""
		for _, seg := range strings.Split(d.Dir, "/") {
			acc = path.Join(acc, seg)
			d.Crumbs = append(d.Crumbs, crumb{Name: seg, Path: acc})
		}
	}
	d.Crumbs[len(d.Crumbs)-1].Last = true
	s.page(w, r, http.StatusOK, "file_browser", title, "file", d)
}

func attachment(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
}

func (s *Server) fileDownload(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	root, _, err := s.openHostDir(h)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	rel := cleanRel(r.URL.Query().Get("path"))
	info, err := root.Stat(filepath.FromSlash(rel))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info.IsDir() {
		name := path.Base(rel)
		if rel == "." {
			name = path.Base(h.Folder)
		}
		attachment(w, name+".zip")
		w.Header().Set("Content-Type", "application/zip")
		if err := zipDir(w, root.FS(), rel); err != nil {
			log.Printf("files: zip %s/%s: %v", h.Folder, rel, err)
		}
		return
	}
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	attachment(w, path.Base(rel))
	http.ServeContent(w, r, path.Base(rel), info.ModTime(), f)
}

// zipDir streams the regular files and directories below dir as a zip.
func zipDir(w io.Writer, fsys fs.FS, dir string) error {
	zw := zip.NewWriter(w)
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		name := p
		if dir != "." {
			name = strings.TrimPrefix(p, dir+"/")
		}
		if d.IsDir() {
			_, err := zw.Create(name + "/")
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name, hdr.Method = name, zip.Deflate
		out, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := fsys.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(out, f)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	return err
}

func writeRootFile(root *os.Root, name string, src io.Reader) error {
	out, err := root.OpenFile(filepath.FromSlash(name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// extractZip unpacks a zip into dir and returns the number of files written.
// Symlinks and macOS metadata are skipped.
func extractZip(root *os.Root, dir, name string, f multipart.File, size int64) (int, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return 0, i18n.Errorf("files.err.zip", name, err)
	}
	if len(zr.File) > maxExtractFiles {
		return 0, i18n.Errorf("files.err.zip_too_large", name, formatSize(maxExtractBytes))
	}
	var budget int64 = maxExtractBytes
	n := 0
	for _, zf := range zr.File {
		rel := cleanRel(zf.Name)
		if rel == "." || zf.Mode()&fs.ModeSymlink != 0 || rel == "__MACOSX" || strings.HasPrefix(rel, "__MACOSX/") {
			continue
		}
		target := filepath.FromSlash(path.Join(dir, rel))
		if zf.FileInfo().IsDir() {
			if err := root.MkdirAll(target, 0o755); err != nil {
				return n, i18n.Errorf("files.err.failed", rel, err)
			}
			continue
		}
		if err := root.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return n, i18n.Errorf("files.err.failed", rel, err)
		}
		rc, err := zf.Open()
		if err != nil {
			return n, i18n.Errorf("files.err.zip", name, err)
		}
		lr := &io.LimitedReader{R: rc, N: budget + 1}
		err = writeRootFile(root, path.Join(dir, rel), lr)
		rc.Close()
		if err != nil {
			return n, i18n.Errorf("files.err.failed", rel, err)
		}
		if budget = lr.N - 1; budget < 0 {
			root.Remove(target)
			return n, i18n.Errorf("files.err.zip_too_large", name, formatSize(maxExtractBytes))
		}
		n++
	}
	return n, nil
}

func (s *Server) fileUpload(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			setFlash(w, "danger", s.T(r, "files.err.too_large", formatSize(maxUploadBytes)))
		} else {
			setFlash(w, "danger", s.T(r, "files.err.failed", s.T(r, "files.upload"), err))
		}
		filesDone(w, r, browserURL(h.ID, "."))
		return
	}
	defer r.MultipartForm.RemoveAll()
	dir := cleanRel(r.FormValue("path"))
	back := browserURL(h.ID, dir)
	fail := func(err error) {
		setFlash(w, "danger", s.errText(r, err))
		filesDone(w, r, back)
	}

	root, _, err := s.openHostDir(h)
	if err != nil {
		fail(err)
		return
	}
	defer root.Close()
	if info, err := root.Stat(filepath.FromSlash(dir)); err != nil || !info.IsDir() {
		fail(i18n.Errorf("files.err.not_found", dir))
		return
	}
	uploads := r.MultipartForm.File["files"]
	if len(uploads) == 0 {
		fail(i18n.Errorf("files.err.no_files"))
		return
	}
	extract := r.FormValue("extract") == "on"
	saved, extracted := 0, 0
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
		if extract && strings.EqualFold(path.Ext(name), ".zip") {
			var n int
			n, err = extractZip(root, dir, name, f, fh.Size)
			extracted += n
		} else if err = writeRootFile(root, path.Join(dir, name), f); err != nil {
			err = i18n.Errorf("files.err.failed", name, err)
		} else {
			saved++
		}
		f.Close()
		if err != nil {
			fail(err)
			return
		}
	}
	setFlash(w, "success", s.T(r, "flash.files_uploaded", saved, extracted))
	filesDone(w, r, back)
}

func (s *Server) fileMkdir(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	dir := cleanRel(r.PostFormValue("path"))
	name := strings.TrimSpace(r.PostFormValue("name"))
	err := func() error {
		if !validName(name) {
			return i18n.Errorf("files.err.name", name)
		}
		root, _, err := s.openHostDir(h)
		if err != nil {
			return err
		}
		defer root.Close()
		if err := root.Mkdir(filepath.FromSlash(path.Join(dir, name)), 0o755); errors.Is(err, fs.ErrExist) {
			return i18n.Errorf("files.err.exists", name)
		} else if err != nil {
			return i18n.Errorf("files.err.failed", name, err)
		}
		return nil
	}()
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		setFlash(w, "success", s.T(r, "flash.files_folder_created", name))
	}
	filesDone(w, r, browserURL(h.ID, dir))
}

func (s *Server) fileRemove(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	rel := cleanRel(r.PostFormValue("path"))
	err := func() error {
		if rel == "." {
			return i18n.Errorf("files.err.delete_root")
		}
		root, _, err := s.openHostDir(h)
		if err != nil {
			return err
		}
		defer root.Close()
		if _, err := root.Lstat(filepath.FromSlash(rel)); err != nil {
			return i18n.Errorf("files.err.not_found", rel)
		}
		if err := root.RemoveAll(filepath.FromSlash(rel)); err != nil {
			return i18n.Errorf("files.err.failed", rel, err)
		}
		return nil
	}()
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		setFlash(w, "success", s.T(r, "flash.files_deleted", path.Base(rel)))
	}
	filesDone(w, r, browserURL(h.ID, path.Dir(rel)))
}

// bulkPaths cleans the selected paths; the host folder itself and
// duplicates are dropped.
func bulkPaths(raw []string) []string {
	var out []string
	for _, p := range raw {
		if rel := cleanRel(p); rel != "." && !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}

// displayPath shows a path relative to the host folder as "/sub/dir".
func displayPath(rel string) string {
	if rel == "." {
		return "/"
	}
	return "/" + rel
}

// within reports whether p is dir or lies below it.
func within(p, dir string) bool {
	return p == dir || dir == "." || strings.HasPrefix(p, dir+"/")
}

type fileMoveData struct {
	HostID  int64
	Dir     string
	Paths   []string
	Folders []string
}

// fileMoveForm lists the folders the selection can be moved to: every
// folder of the host except the current one and the selected folders.
func (s *Server) fileMoveForm(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	d := fileMoveData{HostID: h.ID, Paths: bulkPaths(r.URL.Query()["ids"])}
	if len(d.Paths) == 0 {
		http.Error(w, s.T(r, "files.err.none"), http.StatusBadRequest)
		return
	}
	d.Dir = path.Dir(d.Paths[0])
	root, _, err := s.openHostDir(h)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer root.Close()
	const maxFolders = 5000
	err = fs.WalkDir(root.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if slices.Contains(d.Paths, p) {
			return fs.SkipDir
		}
		if p != d.Dir {
			d.Folders = append(d.Folders, p)
		}
		if len(d.Folders) >= maxFolders {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	slices.SortFunc(d.Folders, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	s.fragment(w, r, http.StatusOK, "file_move_form", d)
}

// fileBulk deletes or moves the selected files and folders. Items that fail
// are reported and the rest is still processed.
func (s *Server) fileBulk(w http.ResponseWriter, r *http.Request) {
	h, ok := s.fileHostParam(w, r)
	if !ok {
		return
	}
	action := r.PostFormValue("action")
	if action != "delete" && action != "move" {
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	dir := cleanRel(r.PostFormValue("path"))
	back := browserURL(h.ID, dir)
	paths := bulkPaths(r.PostForm["paths"])
	if len(paths) == 0 {
		setFlash(w, "warning", s.T(r, "files.err.none"))
		filesDone(w, r, back)
		return
	}
	root, _, err := s.openHostDir(h)
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
		filesDone(w, r, back)
		return
	}
	defer root.Close()

	dest := cleanRel(r.PostFormValue("dest"))
	if action == "move" {
		if info, err := root.Stat(filepath.FromSlash(dest)); err != nil || !info.IsDir() {
			setFlash(w, "danger", s.errText(r, i18n.Errorf("files.err.not_found", dest)))
			filesDone(w, r, back)
			return
		}
	}
	done := 0
	var errs []string
	for _, rel := range paths {
		err := func() error {
			if _, err := root.Lstat(filepath.FromSlash(rel)); err != nil {
				return i18n.Errorf("files.err.not_found", rel)
			}
			if action == "delete" {
				if err := root.RemoveAll(filepath.FromSlash(rel)); err != nil {
					return i18n.Errorf("files.err.failed", rel, err)
				}
				return nil
			}
			if within(dest, rel) {
				return i18n.Errorf("files.err.move_into", path.Base(rel))
			}
			target := path.Join(dest, path.Base(rel))
			if target == rel {
				return nil
			}
			if _, err := root.Lstat(filepath.FromSlash(target)); err == nil {
				return i18n.Errorf("files.err.exists", target)
			}
			if err := root.Rename(filepath.FromSlash(rel), filepath.FromSlash(target)); err != nil {
				return i18n.Errorf("files.err.failed", rel, err)
			}
			return nil
		}()
		if err != nil {
			errs = append(errs, s.errText(r, err))
		} else {
			done++
		}
	}

	var msg string
	if action == "delete" {
		msg = s.T(r, "flash.files_bulk_deleted", done)
	} else {
		msg = s.T(r, "flash.files_bulk_moved", done, displayPath(dest))
	}
	switch {
	case len(errs) == 0:
		setFlash(w, "success", msg)
	case done == 0:
		setFlash(w, "danger", strings.Join(errs, " "))
	default:
		setFlash(w, "warning", msg+" "+strings.Join(errs, " "))
	}
	filesDone(w, r, back)
}