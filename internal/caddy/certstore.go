package caddy

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

// CertDir is the folder next to the Caddyfile that holds the custom
// certificates. It is not part of the managed dir, which is replaced on every
// apply, and its files never end up in the config history.
const CertDir = "cpm-certs"

// ExpiringDays is the longest time before the expiry date from which a
// certificate counts as expiring soon.
const ExpiringDays = 30

// Certificate states.
const (
	CertActive   = "active"
	CertExpiring = "expiring"
	CertExpired  = "expired"
)

// CertState returns the state of a certificate valid from notBefore to
// notAfter. Like Caddy's renewal window, a certificate is expiring in the last
// third of its lifetime, but at most ExpiringDays before it expires, so the
// 12-hour certificates of the local CA are not always expiring.
func CertState(notBefore, notAfter, now time.Time) string {
	window := min(notAfter.Sub(notBefore)/3, ExpiringDays*24*time.Hour)
	switch {
	case !now.Before(notAfter):
		return CertExpired
	case notAfter.Sub(now) < window:
		return CertExpiring
	}
	return CertActive
}

// CertFiles returns the certificate and key path of a custom certificate
// below dir.
func CertFiles(dir string, id int64) (cert, key string) {
	base := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(dir), `\`, "/"), "/") + "/" + CertDir + "/" + strconv.FormatInt(id, 10)
	return base + ".crt", base + ".key"
}

func decodeCerts(data string) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	rest := []byte(strings.TrimSpace(data))
	for len(rest) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func encodeCerts(certs []*x509.Certificate) string {
	var b strings.Builder
	for _, c := range certs {
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	return b.String()
}

func certDomains(c *x509.Certificate) []string {
	var out []string
	for _, d := range c.DNSNames {
		out = append(out, strings.ToLower(d))
	}
	for _, ip := range c.IPAddresses {
		out = append(out, ip.String())
	}
	if len(out) == 0 && c.Subject.CommonName != "" {
		out = append(out, strings.ToLower(c.Subject.CommonName))
	}
	return out
}

func issuerName(c *x509.Certificate) string {
	if c.Issuer.CommonName != "" {
		return c.Issuer.CommonName
	}
	if len(c.Issuer.Organization) > 0 {
		return c.Issuer.Organization[0]
	}
	return c.Issuer.String()
}

// PrepareCertificate validates the PEM data of a custom certificate and fills
// in its domains, issuer and validity. Extra certificates pasted in the
// certificate field are moved to the chain. A chain that does not verify
// against the system roots only gives a warning, since private CAs are common.
func PrepareCertificate(c *models.Certificate) (warning, err error) {
	certs, err := decodeCerts(c.CertPEM)
	if err != nil {
		return nil, i18n.Errorf("certs.err.parse_cert", err)
	}
	if len(certs) == 0 {
		return nil, i18n.Errorf("certs.err.no_cert")
	}
	chain, err := decodeCerts(c.ChainPEM)
	if err != nil {
		return nil, i18n.Errorf("certs.err.parse_chain", err)
	}
	if strings.TrimSpace(c.ChainPEM) != "" && len(chain) == 0 {
		return nil, i18n.Errorf("certs.err.parse_chain", "no CERTIFICATE block")
	}
	leaf := certs[0]
	chain = append(certs[1:], chain...)
	c.CertPEM = encodeCerts([]*x509.Certificate{leaf})
	c.ChainPEM = encodeCerts(chain)
	c.KeyPEM = strings.TrimSpace(strings.ReplaceAll(c.KeyPEM, "\r\n", "\n")) + "\n"

	if _, err := tls.X509KeyPair([]byte(c.FullChain()), []byte(c.KeyPEM)); err != nil {
		return nil, i18n.Errorf("certs.err.key_mismatch", err)
	}
	domains := certDomains(leaf)
	if len(domains) == 0 {
		return nil, i18n.Errorf("certs.err.no_domains")
	}
	c.Domains = strings.Join(domains, ", ")
	c.Issuer = issuerName(leaf)
	c.NotBefore = leaf.NotBefore.Unix()
	c.NotAfter = leaf.NotAfter.Unix()
	if strings.TrimSpace(c.Name) == "" {
		c.Name = domains[0]
	}

	pool := x509.NewCertPool()
	for _, ic := range chain {
		pool.AddCert(ic)
	}
	if _, verr := leaf.Verify(x509.VerifyOptions{Intermediates: pool, CurrentTime: time.Now()}); verr != nil {
		warning = i18n.Errorf("certs.warn_chain", verr)
	}
	return warning, nil
}

// CoversDomain reports whether a certificate for the given names is valid
// for domain, including single-label wildcards.
func CoversDomain(names []string, domain string) bool {
	domain = strings.ToLower(domain)
	if h, _, ok := strings.Cut(domain, ":"); ok && !strings.Contains(h, "]") {
		domain = h
	}
	for _, n := range names {
		n = strings.ToLower(n)
		if n == domain {
			return true
		}
		if rest, ok := strings.CutPrefix(n, "*."); ok {
			if i := strings.IndexByte(domain, '.'); i > 0 && domain[i+1:] == rest && !strings.HasPrefix(domain, "*.") {
				return true
			}
		}
	}
	return false
}

// WriteCertFiles writes the custom certificates into dir/cpm-certs and
// removes the files of certificates that no longer exist. changed reports
// whether an existing file got new content.
func WriteCertFiles(dir string, certs []models.Certificate) (changed bool, err error) {
	if strings.TrimSpace(dir) == "" {
		return false, i18n.Errorf("files.no_dir")
	}
	target := filepath.Join(dir, CertDir)
	if len(certs) == 0 {
		if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
	}
	if err := os.MkdirAll(target, dirMode); err != nil {
		return false, i18n.Errorf("files.mkdir", target, err)
	}
	keep := map[string]bool{}
	for _, c := range certs {
		crt, key := CertFiles(dir, c.ID)
		for path, data := range map[string]string{crt: c.FullChain(), key: c.KeyPEM} {
			path = filepath.FromSlash(path)
			keep[filepath.Base(path)] = true
			cur, err := os.ReadFile(path)
			if err == nil && string(cur) == data {
				continue
			}
			changed = changed || err == nil
			if err := writeAtomic(path, []byte(data)); err != nil {
				return changed, err
			}
		}
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return changed, err
	}
	for _, e := range entries {
		if !e.IsDir() && !keep[e.Name()] {
			_ = os.Remove(filepath.Join(target, e.Name()))
		}
	}
	return changed, nil
}

// StoredCert is a certificate that Caddy obtained and keeps in its storage
// (certificates/<issuer>/<name>/<name>.crt).
type StoredCert struct {
	IssuerKey string // directory of the issuer, e.g. acme-v02.api.letsencrypt.org-directory
	Name      string // directory of the certificate, e.g. wildcard_.example.com
	Domains   []string
	Issuer    string
	NotBefore time.Time
	NotAfter  time.Time
}

// IssuerLabel is a readable name for the issuer directory.
func (c StoredCert) IssuerLabel() string {
	k := c.IssuerKey
	switch {
	case k == "local":
		return "Caddy Local CA"
	case strings.Contains(k, "letsencrypt") && strings.Contains(k, "staging"):
		return "Let's Encrypt (staging)"
	case strings.Contains(k, "letsencrypt"):
		return "Let's Encrypt"
	case strings.Contains(k, "zerossl"):
		return "ZeroSSL"
	case strings.Contains(k, "pki.goog"):
		return "Google Trust Services"
	}
	return k
}

// ErrNoStorage means the Caddy data dir with the certificates is not
// reachable from CPM.
var ErrNoStorage = errors.New("caddy certificate storage not found")

// ScanStorage lists the certificates in the Caddy data dir.
func ScanStorage(dataDir string) ([]StoredCert, error) {
	root := filepath.Join(dataDir, "certificates")
	if strings.TrimSpace(dataDir) == "" {
		return nil, ErrNoStorage
	}
	issuers, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		if info, serr := os.Stat(dataDir); serr == nil && info.IsDir() {
			return nil, nil
		}
		return nil, ErrNoStorage
	}
	if err != nil {
		return nil, err
	}
	var out []StoredCert
	for _, iss := range issuers {
		if !iss.IsDir() {
			continue
		}
		names, err := os.ReadDir(filepath.Join(root, iss.Name()))
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if !n.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(root, iss.Name(), n.Name(), n.Name()+".crt"))
			if err != nil {
				continue
			}
			certs, err := decodeCerts(string(data))
			if err != nil || len(certs) == 0 {
				continue
			}
			leaf := certs[0]
			out = append(out, StoredCert{
				IssuerKey: iss.Name(),
				Name:      n.Name(),
				Domains:   certDomains(leaf),
				Issuer:    issuerName(leaf),
				NotBefore: leaf.NotBefore,
				NotAfter:  leaf.NotAfter,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].IssuerKey < out[j].IssuerKey
	})
	return out, nil
}

// FindStored returns the stored certificate with the given issuer and name.
func FindStored(dataDir, issuerKey, name string) (StoredCert, error) {
	certs, err := ScanStorage(dataDir)
	if err != nil {
		return StoredCert{}, err
	}
	for _, c := range certs {
		if c.IssuerKey == issuerKey && c.Name == name {
			return c, nil
		}
	}
	return StoredCert{}, models.ErrNotFound
}

func validStorageName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

// DeleteStored removes a certificate, its key and metadata from the storage.
func DeleteStored(dataDir, issuerKey, name string) error {
	if !validStorageName(issuerKey) || !validStorageName(name) {
		return models.ErrNotFound
	}
	dir := filepath.Join(dataDir, "certificates", issuerKey, name)
	if _, err := os.Stat(dir); err != nil {
		return models.ErrNotFound
	}
	if err := os.RemoveAll(dir); err != nil {
		return i18n.Errorf("certs.err.delete_files", dir, err)
	}
	return nil
}

// DefaultDataDir is the Caddy data dir when CPM_CADDY_DATA_DIR is not set:
// Caddy uses $XDG_DATA_HOME/caddy (the official image sets XDG_DATA_HOME=/data).
func DefaultDataDir() string {
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "caddy")
	}
	return "/data/caddy"
}
