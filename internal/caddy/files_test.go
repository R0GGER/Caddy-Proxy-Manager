package caddy

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"cpm/internal/models"
)

func hostsInput() Input {
	in := baseInput()
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "app.example.com, www.app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "192.168.1.213:3003", Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{1}, SnippetIDs: []int64{1}}},
		{ID: 4, Domains: "disabled.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.7:80", Enabled: false},
		{ID: 12, Domains: "*.wild.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.8:80", Enabled: true},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 1, Domains: "old.example.com", Scheme: "auto", ForwardScheme: "https", Target: "new.example.com", StatusCode: 301, Enabled: true},
	}
	in.FileHosts = []models.FileHost{
		{ID: 1, Domains: "files.example.com", Scheme: "auto", Folder: "files.example.com", Browse: true, Enabled: true},
		{ID: 2, Domains: "gallery.example.com", Scheme: "auto", Folder: "gallery", Browse: true, Enabled: true,
			FileHostOptions: models.FileHostOptions{Hide: ".git *.env", IndexFiles: "index.html", RevealSymlinks: true,
				SortBy: "time", SortOrder: "desc", FileLimit: 5000, Layout: "grid", PageLimit: 100}},
	}
	in.Settings.DefaultSite = models.DefaultSite{Mode: "404", HTTPS: true, Domain: "404.example.com"}
	return in
}

func TestGenerateFiles(t *testing.T) {
	if *update {
		os.MkdirAll(filepath.Join("testdata", "files"), 0o755)
	}
	files, err := GenerateFiles(hostsInput(), `/etc/caddy/`)
	if err != nil {
		t.Fatal(err)
	}
	if files[0].Path != MainFile || !strings.HasPrefix(files[0].Content, ManagedMarker+"\n{\n\tadmin 0.0.0.0:2019\n") {
		t.Fatalf("main file: %+v", files[0])
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
		golden(t, filepath.Join("files", strings.ReplaceAll(f.Path, "/", "__")), f.Content)
	}
	want := []string{
		"Caddyfile",
		"cpm/cpm.caddy",
		"cpm/headers/sec_headers.caddy",
		"cpm/headers/cors.caddy",
		"cpm/snippets/compression.caddy",
		"cpm/snippets/logging.caddy",
		"cpm/sites/proxy-0001-app.example.com.caddy",
		"cpm/sites/proxy-0004-disabled.example.com.caddy",
		"cpm/sites/proxy-0012-wildcard.wild.example.com.caddy",
		"cpm/sites/redirect-0001-old.example.com.caddy",
		"cpm/sites/file-0001-files.example.com.caddy",
		"cpm/sites/file-0002-gallery.example.com.caddy",
		"cpm/sites/zz-default.caddy",
	}
	if strings.Join(paths, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths:\n%s", strings.Join(paths, "\n"))
	}

	// Every block of the flat Caddyfile ends up in exactly one file.
	flat, _ := Generate(hostsInput())
	var joined strings.Builder
	for _, f := range files[1:] {
		joined.WriteString(f.Content)
	}
	if got, want := strings.Count(joined.String(), "{\n"), strings.Count(flat, "{\n")-1; got != want {
		t.Errorf("blocks in files = %d, flat = %d", got, want)
	}

	files, _ = GenerateFiles(hostsInput(), `C:\Program Files\Caddy`)
	if !strings.Contains(files[0].Content, `import "C:/Program Files/Caddy/cpm/sites/*.caddy"`) {
		t.Errorf("windows path not quoted:\n%s", files[0].Content)
	}
}

func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func TestWriteFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, MainFile), []byte("{\n\tadmin 0.0.0.0:2019\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := hostsInput()
	files, _ := GenerateFiles(in, dir)
	if err := WriteFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	tree := listTree(t, dir)
	backups, _ := filepath.Glob(filepath.Join(dir, MainFile+".cpm-backup-*"))
	if len(backups) != 1 {
		t.Fatalf("expected one backup of the foreign Caddyfile, got %v", tree)
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil || string(b) != f.Content {
			t.Fatalf("%s: %v %q", f.Path, err, b)
		}
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(filepath.Join(dir, "cpm/sites/proxy-0001-app.example.com.caddy"))
		if info.Mode().Perm() != fileMode {
			t.Errorf("mode = %v", info.Mode().Perm())
		}
	}

	// Second write: the removed host disappears, no new backup, no leftovers.
	in.ProxyHosts = in.ProxyHosts[:1]
	files, _ = GenerateFiles(in, dir)
	if err := WriteFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	tree = listTree(t, dir)
	for _, p := range tree {
		if strings.Contains(p, "proxy-0012") || strings.Contains(p, "cpm.new") || strings.Contains(p, "cpm.old") {
			t.Errorf("leftover %s", p)
		}
	}
	if backups, _ := filepath.Glob(filepath.Join(dir, MainFile+".cpm-backup-*")); len(backups) != 1 {
		t.Errorf("managed Caddyfile was backed up again: %v", backups)
	}

	if err := WriteFiles(dir, []File{{Path: MainFile}, {Path: "cpm/../../etc/passwd"}}); err == nil {
		t.Error("expected invalid path error")
	}
	if err := WriteFiles(dir, []File{{Path: "cpm/sites/a.caddy"}}); err == nil {
		t.Error("expected missing main file error")
	}
	if err := WriteFiles("", files); err == nil {
		t.Error("expected missing dir error")
	}
}

// A Caddyfile with the Dutch marker of older versions is CPM's own: it is
// replaced without a backup and gets the current marker.
func TestWriteFilesLegacyMarker(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, MainFile)
	old := "# Beheerd door Caddy Proxy Manager - wijzigingen worden overschreven\n{\n\tadmin 0.0.0.0:2019\n}\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := GenerateFiles(hostsInput(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if backups, _ := filepath.Glob(path + ".cpm-backup-*"); len(backups) != 0 {
		t.Errorf("Caddyfile with the legacy marker was backed up: %v", backups)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(b), ManagedMarker+"\n") {
		t.Errorf("current marker not written: %v %q", err, b)
	}
}

func TestSnapshot(t *testing.T) {
	dir := t.TempDir()
	put := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	content := func() string {
		var b strings.Builder
		for _, p := range listTree(t, dir) {
			c, _ := os.ReadFile(filepath.Join(dir, p))
			b.WriteString(p + "=" + string(c) + "\n")
		}
		return b.String()
	}
	put(MainFile, "main")
	put(ManagedDir+"/sites/a.caddy", "a")
	put(CertDir+"/1.key", "key")
	put("own.caddy", "own")
	before := content()
	s, err := takeSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	put(MainFile, "main2")
	put(ManagedDir+"/sites/b.caddy", "b")
	put(CertDir+"/2.key", "key2")
	os.Remove(filepath.Join(dir, CertDir, "1.key"))
	os.RemoveAll(filepath.Join(dir, ManagedDir, "sites", "a.caddy"))
	if err := s.restore(); err != nil {
		t.Fatal(err)
	}
	if got := content(); got != before {
		t.Errorf("restored:\n%swant:\n%s", got, before)
	}

	// A first install has nothing to go back to.
	dir = t.TempDir()
	if s, err = takeSnapshot(dir); err != nil {
		t.Fatal(err)
	}
	put(MainFile, "new")
	if err := s.restore(); err != nil || content() != "" {
		t.Errorf("first install: %v %q", err, content())
	}
}

func TestProbeFiles(t *testing.T) {
	dir := t.TempDir()
	fc := &fakeCaddy{caddyDir: "/etc/caddy", localDir: dir}
	srv := httptest.NewServer(fc)
	defer srv.Close()

	if err := ProbeFiles(dir, "/etc/caddy", NewClient(srv.URL)); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ManagedDir, probe)); !errors.Is(err, os.ErrNotExist) {
		t.Error("probe file left behind")
	}
	err := ProbeFiles(dir, "/srv/elders", NewClient(srv.URL))
	if err == nil || !strings.Contains(err.Error(), "Caddy cannot read /srv/elders/cpm/.probe.caddy") {
		t.Fatalf("expected path error, got %v", err)
	}
}

func TestApplierFileMode(t *testing.T) {
	dir := t.TempDir()
	fc := &fakeCaddy{reject: "crowdsec", caddyDir: "/etc/caddy", localDir: dir}
	srv := httptest.NewServer(fc)
	defer srv.Close()

	store := newTestStore(t)
	store.SetSetting(models.KeyCaddyAdminURL, srv.URL)
	if err := store.SaveStorage(models.ConfigModeFile, dir, "/etc/caddy"); err != nil {
		t.Fatal(err)
	}
	a := NewApplier(store)

	host := models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	if warn, err := a.Mutate(1, "add", func(tx *models.Store) error { return tx.SaveProxyHost(&host) }); err != nil || warn != nil {
		t.Fatalf("mutate: %v %v", warn, err)
	}
	hostFile := filepath.Join(dir, "cpm/sites/proxy-0001-app.example.com.caddy")
	if b, err := os.ReadFile(hostFile); err != nil || !strings.Contains(string(b), "reverse_proxy 10.0.0.1:80") {
		t.Fatalf("host file: %v %q", err, b)
	}
	if !strings.HasPrefix(fc.loaded, ManagedMarker) || !strings.Contains(fc.loaded, "import /etc/caddy/cpm/sites/*.caddy") {
		t.Fatalf("main file not loaded:\n%s", fc.loaded)
	}
	hist, _ := store.ListHistoryPage(10, 0)
	first, _ := store.GetHistory(hist[0].ID)
	if len(first.Files) == 0 || !strings.Contains(first.Caddyfile, "reverse_proxy 10.0.0.1:80") {
		t.Fatalf("history: %+v", first)
	}

	snapshot := func() string {
		var b strings.Builder
		for _, p := range listTree(t, dir) {
			c, _ := os.ReadFile(filepath.Join(dir, p))
			b.WriteString(p + "\n" + string(c))
		}
		return b.String()
	}
	before := snapshot()

	// Rejected by Caddy: nothing changes on disk.
	_, err := a.Mutate(1, "bad", func(tx *models.Store) error {
		return tx.SavePlugin(models.Plugin{Key: "crowdsec", Enabled: true, Settings: map[string]string{"api_key": "k"}})
	})
	var rejected *RejectedError
	if !errors.As(err, &rejected) {
		t.Fatalf("expected rejection, got %v", err)
	}
	if snapshot() != before {
		t.Fatal("rejected change was written to disk")
	}

	// Refused while loading: saved with a warning, the files are put back.
	fc.rejectLoad = "invalid token"
	extra := models.ProxyHost{Domains: "extra.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.3:80", Enabled: true}
	if warn, err := a.Mutate(1, "refused", func(tx *models.Store) error { return tx.SaveProxyHost(&extra) }); err != nil || warn == nil {
		t.Fatalf("expected warning, got %v %v", warn, err)
	}
	if got := snapshot(); got != before {
		t.Fatalf("files after a refused load:\n%s", got)
	}
	fc.rejectLoad = ""
	if _, err := a.Mutate(1, "undo", func(tx *models.Store) error { return tx.DeleteProxyHost(extra.ID) }); err != nil {
		t.Fatal(err)
	}

	// Delete the host, then roll back to the first version.
	if _, err := a.Mutate(1, "delete", func(tx *models.Store) error { return tx.DeleteProxyHost(host.ID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hostFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file of deleted host still exists")
	}
	if err := a.Rollback(1, first.ID); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if snapshot() != before {
		t.Fatal("rollback did not restore the files")
	}

	// Wrong path as Caddy sees it: the named import of cpm.caddy makes the
	// load fail instead of silently matching no sites.
	store.SaveStorage(models.ConfigModeFile, dir, "/elders")
	if err := a.Apply(1, "wrong path"); err == nil || !strings.Contains(err.Error(), "path as Caddy sees it") {
		t.Fatalf("expected path hint, got %v", err)
	}
	store.SaveStorage(models.ConfigModeFile, dir, "/etc/caddy")

	// Unreachable Caddy: saved in the database, files untouched.
	before = snapshot()
	srv.Close()
	host2 := models.ProxyHost{Domains: "b.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: true}
	if warn, err := a.Mutate(1, "offline", func(tx *models.Store) error { return tx.SaveProxyHost(&host2) }); err != nil || warn == nil {
		t.Fatalf("expected warning, got %v %v", warn, err)
	}
	if snapshot() != before {
		t.Fatal("unvalidated change was written to disk")
	}
}
