package caddy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cpm/internal/models"
)

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func (c testCert) keyPEM(t *testing.T) string {
	der, err := x509.MarshalPKCS8PrivateKey(c.key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// issue creates a certificate signed by parent, or a self-signed CA when parent is nil.
func issue(t *testing.T, parent *testCert, cn string, names []string, notAfter time.Time) testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     names,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
	}
	signer, signerKey := tmpl, key
	if parent == nil {
		tmpl.IsCA, tmpl.BasicConstraintsValid = true, true
		tmpl.KeyUsage = x509.KeyUsageCertSign
	} else {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return testCert{cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

func TestPrepareCertificate(t *testing.T) {
	ca := issue(t, nil, "Test CA", nil, time.Now().Add(48*time.Hour))
	leaf := issue(t, &ca, "app.example.com", []string{"App.Example.com", "*.example.com"}, time.Now().Add(24*time.Hour))

	c := models.Certificate{CertPEM: leaf.pem + ca.pem, KeyPEM: leaf.keyPEM(t)}
	warning, err := PrepareCertificate(&c)
	if err != nil {
		t.Fatal(err)
	}
	if warning == nil {
		t.Error("untrusted chain gave no warning")
	}
	if c.Domains != "app.example.com, *.example.com" || c.Name != "app.example.com" || c.Issuer != "Test CA" {
		t.Errorf("fields: %+v", c)
	}
	if strings.Count(c.CertPEM, "BEGIN CERTIFICATE") != 1 || strings.Count(c.ChainPEM, "BEGIN CERTIFICATE") != 1 {
		t.Errorf("chain not split off:\ncert %s\nchain %s", c.CertPEM, c.ChainPEM)
	}
	if strings.Count(c.FullChain(), "BEGIN CERTIFICATE") != 2 {
		t.Error("full chain incomplete")
	}

	other := issue(t, &ca, "other", []string{"other.example.com"}, time.Now().Add(time.Hour))
	bad := models.Certificate{CertPEM: leaf.pem, KeyPEM: other.keyPEM(t)}
	if _, err := PrepareCertificate(&bad); err == nil {
		t.Error("mismatched key accepted")
	}
	if _, err := PrepareCertificate(&models.Certificate{CertPEM: "nope", KeyPEM: leaf.keyPEM(t)}); err == nil {
		t.Error("garbage accepted")
	}
}

func TestCoversDomain(t *testing.T) {
	names := []string{"example.com", "*.example.com"}
	for d, want := range map[string]bool{
		"example.com":          true,
		"WWW.example.com":      true,
		"a.b.example.com":      false,
		"other.com":            false,
		"app.example.com:8443": true,
		"*.example.com":        true,
	} {
		if got := CoversDomain(names, d); got != want {
			t.Errorf("CoversDomain(%q) = %v", d, got)
		}
	}
}

func TestCertState(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	for _, tc := range []struct {
		lifetime, left time.Duration
		want           string
	}{
		{90 * day, -time.Hour, CertExpired},
		{90 * day, 20 * day, CertExpiring},
		{90 * day, 60 * day, CertActive},
		{365 * day, 60 * day, CertActive},
		{12 * time.Hour, 6 * time.Hour, CertActive},
		{12 * time.Hour, 2 * time.Hour, CertExpiring},
	} {
		after := now.Add(tc.left)
		if got := CertState(after.Add(-tc.lifetime), after, now); got != tc.want {
			t.Errorf("lifetime %v, %v left: %s, want %s", tc.lifetime, tc.left, got, tc.want)
		}
	}
}

func TestScanAndDeleteStorage(t *testing.T) {
	if _, err := ScanStorage(filepath.Join(t.TempDir(), "missing")); err != ErrNoStorage {
		t.Fatalf("missing dir: %v", err)
	}
	dir := t.TempDir()
	ca := issue(t, nil, "Caddy Local Authority", nil, time.Now().Add(48*time.Hour))
	leaf := issue(t, &ca, "", []string{"app.example.com"}, time.Now().Add(12*time.Hour))
	certDir := filepath.Join(dir, "certificates", "local", "app.example.com")
	if err := os.MkdirAll(certDir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(certDir, "app.example.com.crt"), []byte(leaf.pem), 0o644)
	os.WriteFile(filepath.Join(certDir, "app.example.com.key"), []byte(leaf.keyPEM(t)), 0o600)

	certs, err := ScanStorage(dir)
	if err != nil || len(certs) != 1 {
		t.Fatalf("scan: %v %+v", err, certs)
	}
	c := certs[0]
	if c.IssuerKey != "local" || c.Name != "app.example.com" || c.Domains[0] != "app.example.com" || c.IssuerLabel() != "Caddy Local CA" {
		t.Errorf("stored cert: %+v", c)
	}
	if err := DeleteStored(dir, "local", "../local"); err == nil {
		t.Error("path traversal accepted")
	}
	if err := DeleteStored(dir, "local", "app.example.com"); err != nil {
		t.Fatal(err)
	}
	if certs, _ := ScanStorage(dir); len(certs) != 0 {
		t.Errorf("not deleted: %+v", certs)
	}
}

func TestWriteCertFiles(t *testing.T) {
	dir := t.TempDir()
	c := models.Certificate{ID: 3, CertPEM: "LEAF", ChainPEM: "CHAIN", KeyPEM: "KEY\n"}
	if changed, err := WriteCertFiles(dir, []models.Certificate{c}); err != nil || changed {
		t.Fatalf("first write: %v %v", changed, err)
	}
	crt, key := CertFiles(dir, 3)
	if b, _ := os.ReadFile(crt); string(b) != "LEAF\nCHAIN\n" {
		t.Errorf("crt: %q", b)
	}
	if b, _ := os.ReadFile(key); string(b) != "KEY\n" {
		t.Errorf("key: %q", b)
	}
	if changed, _ := WriteCertFiles(dir, []models.Certificate{c}); changed {
		t.Error("unchanged write reported a change")
	}
	c.CertPEM = "NEW"
	if changed, _ := WriteCertFiles(dir, []models.Certificate{c}); !changed {
		t.Error("new content not reported")
	}
	if _, err := WriteCertFiles(dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(crt); !os.IsNotExist(err) {
		t.Error("stale certificate not removed")
	}
}

func TestGenerateCustomCertificate(t *testing.T) {
	in := baseInput()
	in.Settings.ConfigMode, in.Settings.ConfigDir = models.ConfigModeFile, "/etc/caddy"
	in.Certificates = []models.Certificate{{ID: 7, Name: "corp", Domains: "*.corp.lan"}}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "app.corp.lan", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true,
			HostLinks: models.HostLinks{CertificateID: 7}},
		{ID: 2, Domains: "plain.corp.lan", Scheme: "http", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: true,
			HostLinks: models.HostLinks{CertificateID: 7}},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "app.corp.lan {\n") || !strings.Contains(got, "\ttls /etc/caddy/cpm-certs/7.crt /etc/caddy/cpm-certs/7.key\n") {
		t.Errorf("tls line missing:\n%s", got)
	}
	if strings.Count(got, "\ttls ") != 1 {
		t.Errorf("http-only host got a tls line:\n%s", got)
	}

	in.Settings.ConfigMode = models.ConfigModeMemory
	if _, err := Generate(in); err == nil {
		t.Error("custom certificate accepted in memory mode")
	}
}

func TestGenerateReissue(t *testing.T) {
	in := baseInput()
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "a.example.com, b.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true},
		{ID: 2, Domains: "c.example.com", Scheme: "https", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: true},
	}
	in.ReissueNames = map[string]bool{"b.example.com": true}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "http://a.example.com, http://b.example.com {") {
		t.Errorf("reissued site not plain HTTP:\n%s", got)
	}
	if !strings.Contains(got, "https://c.example.com {") {
		t.Errorf("other site changed:\n%s", got)
	}
}
