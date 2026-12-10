package web

import (
	"archive/zip"
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/health"
	"cpm/internal/db"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (c *client) upload(path, dir string, extract bool, files map[string][]byte) *http.Response {
	c.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("path", dir)
	if extract {
		mw.WriteField("extract", "on")
	}
	for name, data := range files {
		w, _ := mw.CreateFormFile("files", name)
		w.Write(data)
	}
	mw.Close()
	req, _ := http.NewRequest(http.MethodPost, c.base+path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "fetch")
	req.Header.Set("X-CSRF-Token", c.csrf)
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestFileBrowser(t *testing.T) {
	fc := &fakeCaddy{}
	caddySrv := httptest.NewServer(fc)
	defer caddySrv.Close()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	store.SetSetting(models.KeyCaddyAdminURL, caddySrv.URL)
	logStore, err := logs.Open(filepath.Join(t.TempDir(), "logs"))
	if err != nil {
		t.Fatal(err)
	}
	defer logStore.Close()
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), caddy.NewApplier(store), logStore, health.New(store), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: srv.URL, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
	c.get("/setup", http.StatusOK)
	c.post("/setup", url.Values{"name": {"Admin"}, "email": {"admin@example.com"}, "password": {"changeme1234"}, "password_confirm": {"changeme1234"}}, http.StatusSeeOther)

	// The root does not exist yet: the page explains instead of failing.
	fileRoot := filepath.Join(t.TempDir(), "file_server")
	store.SetSetting(models.KeyFileServerRoot, fileRoot)
	host := models.FileHost{Domains: "files.example.com", Scheme: "auto", Folder: "files.example.com", Browse: true, Enabled: true}
	if err := store.SaveFileHost(&host); err != nil {
		t.Fatal(err)
	}
	if body := c.get("/hosts/file/1/files", http.StatusOK); !strings.Contains(body, "docker cp") {
		t.Fatal("unreachable root not explained")
	}
	os.MkdirAll(fileRoot, 0o755)
	hostDir := filepath.Join(fileRoot, "files.example.com")
	c.get("/hosts/file/1/files", http.StatusOK)

	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(hostDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		return string(b)
	}

	// Plain upload, and a zip that is extracted; "../" in the zip stays inside.
	resp := c.upload("/hosts/file/1/files/upload", ".", true, map[string][]byte{
		"index.html": []byte("<h1>hi</h1>"),
		"site.zip":   makeZip(t, map[string]string{"css/app.css": "body{}", "../escape.txt": "x", "__MACOSX/._x": "junk"}),
	})
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("X-Redirect") != "/hosts/file/1/files" {
		t.Fatalf("upload: %d %q", resp.StatusCode, resp.Header.Get("X-Redirect"))
	}
	if read("index.html") != "<h1>hi</h1>" || read("css/app.css") != "body{}" || read("escape.txt") != "x" {
		t.Fatal("uploaded files missing")
	}
	if _, err := os.Stat(filepath.Join(fileRoot, "escape.txt")); err == nil {
		t.Fatal("zip entry escaped the host folder")
	}
	if _, err := os.Stat(filepath.Join(hostDir, "__MACOSX")); err == nil {
		t.Fatal("macOS metadata extracted")
	}

	// Without extract the zip is stored as is; a path in the file name is dropped.
	c.upload("/hosts/file/1/files/upload", "css", false, map[string][]byte{`..\..\keep.zip`: []byte("zipdata")})
	if read("css/keep.zip") != "zipdata" {
		t.Fatal("zip not stored as a file")
	}

	list := c.get("/hosts/file/1/files", http.StatusOK)
	if !strings.Contains(list, "index.html") || !strings.Contains(list, "css") {
		t.Fatal("listing incomplete")
	}
	c.get("/hosts/file/1/files?path=css", http.StatusOK)

	if body := c.get("/hosts/file/1/files/download?path=index.html", http.StatusOK); body != "<h1>hi</h1>" {
		t.Fatalf("download: %q", body)
	}
	c.get("/hosts/file/1/files/download?path=../../cpm.db", http.StatusNotFound)

	zipBody := c.get("/hosts/file/1/files/download?path=.", http.StatusOK)
	zr, err := zip.NewReader(strings.NewReader(zipBody), int64(len(zipBody)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); !strings.Contains(got, "css/app.css") || !strings.Contains(got, "index.html") {
		t.Fatalf("zip contents: %s", got)
	}

	c.post("/hosts/file/1/files/mkdir", url.Values{"path": {"css"}, "name": {"img"}}, http.StatusSeeOther)
	if info, err := os.Stat(filepath.Join(hostDir, "css", "img")); err != nil || !info.IsDir() {
		t.Fatal("folder not created")
	}
	c.post("/hosts/file/1/files/mkdir", url.Values{"path": {"."}, "name": {"../x"}}, http.StatusSeeOther)
	if _, err := os.Stat(filepath.Join(fileRoot, "x")); err == nil {
		t.Fatal("invalid folder name accepted")
	}

	// Bulk move: into a folder, a folder into itself is refused, a name clash
	// is skipped, and "../" in the destination stays inside the host folder.
	os.WriteFile(filepath.Join(hostDir, "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(hostDir, "css", "a.txt"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(hostDir, "b.txt"), []byte("b"), 0o644)
	form := c.get("/hosts/file/1/files/move?ids=css/img", http.StatusOK)
	if !strings.Contains(form, `<option value=".">`) || strings.Contains(form, `<option value="css`) {
		t.Fatalf("move form folders: %s", form)
	}
	c.post("/hosts/file/1/files/bulk", url.Values{"action": {"move"}, "dest": {"css"}, "paths": {"b.txt", "a.txt", "css"}}, http.StatusSeeOther)
	if read("css/b.txt") != "b" || read("a.txt") != "a" || read("css/a.txt") != "old" {
		t.Fatal("bulk move result wrong")
	}
	c.post("/hosts/file/1/files/bulk", url.Values{"action": {"move"}, "dest": {"../.."}, "paths": {"css/b.txt"}}, http.StatusSeeOther)
	if read("b.txt") != "b" {
		t.Fatal("move to the host folder failed")
	}
	if _, err := os.Stat(filepath.Join(fileRoot, "b.txt")); err == nil {
		t.Fatal("move escaped the host folder")
	}

	// Bulk delete removes files and folders but never the host folder.
	c.post("/hosts/file/1/files/bulk", url.Values{"action": {"delete"}, "paths": {"a.txt", "b.txt", ".", "../"}}, http.StatusSeeOther)
	for _, name := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(hostDir, name)); err == nil {
			t.Fatalf("%s not deleted", name)
		}
	}
	if _, err := os.Stat(hostDir); err != nil {
		t.Fatal("host folder deleted")
	}

	c.post("/hosts/file/1/files/delete", url.Values{"path": {"css"}}, http.StatusSeeOther)
	if _, err := os.Stat(filepath.Join(hostDir, "css")); err == nil {
		t.Fatal("folder not deleted")
	}
	c.post("/hosts/file/1/files/delete", url.Values{"path": {".."}}, http.StatusSeeOther)
	if _, err := os.Stat(hostDir); err != nil {
		t.Fatal("host folder deleted")
	}
}
