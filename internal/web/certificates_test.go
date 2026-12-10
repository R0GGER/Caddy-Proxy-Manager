package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cpm/internal/auth"
	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/health"
	"cpm/internal/logs"
	"cpm/internal/models"
)

func selfSigned(t *testing.T, names ...string) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}))
}

func TestCertificates(t *testing.T) {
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
	confDir := t.TempDir()
	if err := store.SaveStorage(models.ConfigModeFile, confDir, ""); err != nil {
		t.Fatal(err)
	}

	// A certificate Caddy obtained for a host.
	dataDir := t.TempDir()
	storedDir := filepath.Join(dataDir, "certificates", "local", "app.example.com")
	os.MkdirAll(storedDir, 0o755)
	storedPEM, _ := selfSigned(t, "app.example.com")
	os.WriteFile(filepath.Join(storedDir, "app.example.com.crt"), []byte(storedPEM), 0o644)
	// One Caddy obtained on demand for a name no host uses.
	leftoverDir := filepath.Join(dataDir, "certificates", "local", "scanner.invalid")
	os.MkdirAll(leftoverDir, 0o755)
	leftoverPEM, _ := selfSigned(t, "scanner.invalid")
	os.WriteFile(filepath.Join(leftoverDir, "scanner.invalid.crt"), []byte(leftoverPEM), 0o644)

	logStore, err := logs.Open(filepath.Join(t.TempDir(), "logs"))
	if err != nil {
		t.Fatal(err)
	}
	defer logStore.Close()
	applier := caddy.NewApplier(store)
	applier.SetDataDir(dataDir)
	h, err := New(store, auth.NewManager([]byte("test-secret-test-secret-test-secret"), store), applier, logStore, health.New(store), false)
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

	c.post("/hosts/proxy/new", url.Values{"domains": {"app.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.1:80"}, "enabled": {"on"}}, http.StatusNoContent)
	page := c.get("/certificates", http.StatusOK)
	if !strings.Contains(page, "app.example.com") || !strings.Contains(page, "/certificates/storage/renew") {
		t.Fatalf("stored certificate not listed as in use:\n%s", page)
	}
	if strings.Contains(page, "scanner.invalid") {
		t.Fatal("unused stored certificate listed with the others")
	}
	if page := c.get("/certificates?show=unused", http.StatusOK); !strings.Contains(page, "scanner.invalid") || strings.Contains(page, ">app.example.com<") {
		t.Fatalf("unused view wrong:\n%s", page)
	}
	if n, err := cleanupLeftovers(store, dataDir, true, time.Now()); n != 0 || err != nil {
		t.Fatalf("periodic cleanup removed a valid certificate: %d %v", n, err)
	}
	if n, err := cleanupLeftovers(store, dataDir, true, time.Now().Add(30*24*time.Hour)); n != 1 || err != nil {
		t.Fatalf("periodic cleanup of an expired leftover: %d %v", n, err)
	}
	os.MkdirAll(leftoverDir, 0o755)
	os.WriteFile(filepath.Join(leftoverDir, "scanner.invalid.crt"), []byte(leftoverPEM), 0o644)
	c.post("/certificates/storage/cleanup", url.Values{}, http.StatusSeeOther)
	if _, err := os.Stat(leftoverDir); !os.IsNotExist(err) {
		t.Fatal("unused certificate not cleaned up")
	}
	if _, err := os.Stat(storedDir); err != nil {
		t.Fatal("certificate in use removed by cleanup")
	}
	c.get("/certificates/new/form", http.StatusOK)

	// Upload a custom certificate and use it on a host.
	certPEM, keyPEM := selfSigned(t, "*.corp.lan")
	// Uploaded from Settings > Certificates, the save returns there.
	if body := c.get("/certificates/new/form?back=/global/certificates", http.StatusOK); !strings.Contains(body, `name="back" value="/global/certificates"`) {
		t.Fatal("return page missing in the upload form")
	}
	resp := c.post("/certificates/new", url.Values{"name": {"corp"}, "cert_pem": {certPEM}, "key_pem": {keyPEM}, "back": {"/global/certificates"}}, http.StatusNoContent)
	if got := resp.Header.Get("X-Redirect"); got != "/global/certificates" {
		t.Fatalf("redirect after upload from settings: %q", got)
	}
	certs, _ := store.ListCertificates()
	if len(certs) != 1 || certs[0].Domains != "*.corp.lan" {
		t.Fatalf("certificate not saved: %+v", certs)
	}
	if body := c.get("/global/certificates", http.StatusOK); !strings.Contains(body, "<code>*.corp.lan</code>") {
		t.Fatal("uploaded certificate missing on Settings > Certificates")
	}
	if got := c.post("/certificates/1", url.Values{"name": {"corp"}, "cert_pem": {certPEM}, "back": {"https://evil.example"}}, http.StatusNoContent).Header.Get("X-Redirect"); got != "/certificates" {
		t.Fatalf("unknown return page accepted: %q", got)
	}
	id := certs[0].ID
	c.get("/certificates/1/form", http.StatusOK)
	c.post("/hosts/proxy/new", url.Values{"domains": {"wiki.corp.lan"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.2:80"}, "enabled": {"on"}, "certificate_id": {"1"}}, http.StatusNoContent)
	crt, key := caddy.CertFiles(confDir, id)
	if b, err := os.ReadFile(key); err != nil || string(b) != certs[0].KeyPEM {
		t.Fatalf("key file not written: %v", err)
	}
	site, _ := os.ReadFile(filepath.Join(confDir, "cpm", "sites", "proxy-0002-wiki.corp.lan.caddy"))
	if !strings.Contains(string(site), "tls "+crt+" "+key) {
		t.Fatalf("tls line missing:\n%s", site)
	}

	// A host whose domain the certificate does not cover is rejected.
	c.post("/hosts/proxy/new", url.Values{"domains": {"other.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.3:80"}, "enabled": {"on"}, "certificate_id": {"1"}}, http.StatusUnprocessableEntity)

	// A certificate in use cannot be deleted.
	c.post("/certificates/1/delete", url.Values{}, http.StatusSeeOther)
	if certs, _ := store.ListCertificates(); len(certs) != 1 {
		t.Fatal("certificate in use was deleted")
	}

	// Renewing a stored certificate removes it from the storage and reloads.
	c.post("/certificates/storage/renew", url.Values{"issuer": {"local"}, "name": {"app.example.com"}}, http.StatusSeeOther)
	if _, err := os.Stat(storedDir); !os.IsNotExist(err) {
		t.Fatal("stored certificate not removed on renew")
	}
	if !strings.Contains(fc.loaded, caddy.ManagedMarker) {
		t.Fatalf("normal config not loaded after renew:\n%s", fc.loaded)
	}

	// After switching the host back to automatic, the certificate can be deleted.
	c.post("/hosts/proxy/2", url.Values{"domains": {"wiki.corp.lan"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.2:80"}, "enabled": {"on"}, "certificate_id": {"0"}}, http.StatusNoContent)
	c.post("/certificates/1/delete", url.Values{}, http.StatusSeeOther)
	if certs, _ := store.ListCertificates(); len(certs) != 0 {
		t.Fatal("unused certificate not deleted")
	}
	if _, err := os.Stat(filepath.FromSlash(crt)); !os.IsNotExist(err) {
		t.Fatal("certificate file not removed")
	}
}

func TestRemaining(t *testing.T) {
	for _, tc := range []struct {
		d   time.Duration
		key string
		n   int
	}{
		{30 * time.Minute, "certs.left.lt_hour", 0},
		{90 * time.Minute, "certs.left.hour", 1},
		{10 * time.Hour, "certs.left.hours", 10},
		{50 * time.Hour, "certs.left.days", 2},
		{-5 * time.Minute, "certs.ago.lt_hour", 0},
		{-30 * time.Hour, "certs.ago.hours", 30},
		{-100 * 24 * time.Hour, "certs.ago.days", 100},
	} {
		if key, n := remaining(tc.d); key != tc.key || n != tc.n {
			t.Errorf("remaining(%v) = %s %d, want %s %d", tc.d, key, n, tc.key, tc.n)
		}
	}
}

func TestStoredUsageReplaced(t *testing.T) {
	now := time.Now()
	hosts := []models.HostRef{{Type: models.HostProxy, ID: 1, Domains: "wiki.example.com", Enabled: true}}
	stored := []caddy.StoredCert{
		{IssuerKey: "local", Name: "wiki.example.com", Domains: []string{"wiki.example.com"}, NotAfter: now.Add(-6 * 24 * time.Hour)},
		{IssuerKey: "acme-v02.api.letsencrypt.org-directory", Name: "wiki.example.com", Domains: []string{"wiki.example.com"}, NotAfter: now.Add(60 * 24 * time.Hour)},
		{IssuerKey: "local", Name: "old.example.com", Domains: []string{"old.example.com"}, NotAfter: now.Add(-time.Hour)},
	}
	got := storedUsage(stored, hosts)
	if len(got[0]) != 0 {
		t.Error("replaced local certificate counted as in use")
	}
	if len(got[1]) != 1 {
		t.Error("current certificate not in use")
	}
	if len(got[2]) != 0 {
		t.Error("certificate without host in use")
	}
}

func TestManagedHostsDefaultSite(t *testing.T) {
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)
	if err := store.SaveDefaultSite(models.DefaultSite{Mode: models.DefaultSite404, HTTPS: true, Domain: "404.example.com"}); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "certificates", "local", "404.example.com")
	os.MkdirAll(dir, 0o755)
	pemText, _ := selfSigned(t, "404.example.com")
	os.WriteFile(filepath.Join(dir, "404.example.com.crt"), []byte(pemText), 0o644)

	hosts, err := managedHosts(store)
	if err != nil || len(hosts) != 1 || hosts[0].Type != hostDefaultSite {
		t.Fatalf("default site not managed: %+v %v", hosts, err)
	}
	if n, err := cleanupLeftovers(store, dataDir, false, time.Now()); n != 0 || err != nil {
		t.Fatalf("certificate of the default site cleaned up: %d %v", n, err)
	}
}

func TestCertRowStatus(t *testing.T) {
	inUse := []models.HostRef{{Type: models.HostProxy, ID: 1, Domains: "a.example.com"}}
	for _, tc := range []struct {
		row      certRow
		status   string
		leftover bool
	}{
		{certRow{State: caddy.CertExpired}, "expired", false},
		{certRow{State: caddy.CertActive}, "unused", true},
		{certRow{State: caddy.CertActive, ID: 1}, "unused", false},
		{certRow{State: caddy.CertExpiring, Hosts: inUse}, "expiring", false},
	} {
		if got := tc.row.Status(); got != tc.status || tc.row.leftover() != tc.leftover {
			t.Errorf("%+v: status %s leftover %v, want %s %v", tc.row, got, tc.row.leftover(), tc.status, tc.leftover)
		}
	}
}
