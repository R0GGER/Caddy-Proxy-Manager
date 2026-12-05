package models

import "strings"

// Certificate is a certificate uploaded by the user, used instead of ACME for
// the hosts that select it.
type Certificate struct {
	ID       int64
	Name     string
	CertPEM  string
	ChainPEM string // intermediate CA certificates, may be empty
	KeyPEM   string
	// Domains, Issuer and the validity are read from CertPEM when saving.
	Domains   string
	Issuer    string
	NotBefore int64
	NotAfter  int64
	CreatedAt int64
	UpdatedAt int64
}

func (c Certificate) DomainList() []string { return SplitList(c.Domains) }

// FullChain is the leaf certificate followed by the intermediates, the format
// Caddy expects in the certificate file of `tls <cert> <key>`.
func (c Certificate) FullChain() string {
	out := strings.TrimSpace(c.CertPEM) + "\n"
	if chain := strings.TrimSpace(c.ChainPEM); chain != "" {
		out += chain + "\n"
	}
	return out
}

// HostRef names a host that uses a certificate.
type HostRef struct {
	Type    string
	ID      int64
	Domains string
	Enabled bool
}

// Domain is the first domain of the host.
func (h HostRef) Domain() string {
	if d := SplitList(h.Domains); len(d) > 0 {
		return d[0]
	}
	return ""
}

// URL is the HTTPS address of the host, or "" when its first domain is a
// wildcard and so has no address of its own.
func (h HostRef) URL() string {
	d := h.Domain()
	if d == "" || strings.HasPrefix(d, "*") {
		return ""
	}
	return "https://" + d
}

const certCols = `id, name, cert_pem, chain_pem, key_pem, domains, issuer, not_before, not_after, created_at, updated_at`

func scanCertificate(row interface{ Scan(...any) error }) (Certificate, error) {
	var c Certificate
	err := row.Scan(&c.ID, &c.Name, &c.CertPEM, &c.ChainPEM, &c.KeyPEM, &c.Domains, &c.Issuer, &c.NotBefore, &c.NotAfter, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func (s *Store) ListCertificates() ([]Certificate, error) {
	rows, err := s.q.Query(`SELECT ` + certCols + ` FROM custom_certificates ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Certificate
	for rows.Next() {
		c, err := scanCertificate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCertificate(id int64) (Certificate, error) {
	c, err := scanCertificate(s.q.QueryRow(`SELECT `+certCols+` FROM custom_certificates WHERE id = ?`, id))
	return c, notFound(err)
}

func (s *Store) SaveCertificate(c *Certificate) error {
	c.UpdatedAt = now()
	if c.ID == 0 {
		c.CreatedAt = c.UpdatedAt
		res, err := s.q.Exec(`INSERT INTO custom_certificates (name, cert_pem, chain_pem, key_pem, domains, issuer, not_before, not_after, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.Name, c.CertPEM, c.ChainPEM, c.KeyPEM, c.Domains, c.Issuer, c.NotBefore, c.NotAfter, c.CreatedAt, c.UpdatedAt)
		if err != nil {
			return err
		}
		c.ID, err = res.LastInsertId()
		return err
	}
	_, err := s.q.Exec(`UPDATE custom_certificates SET name = ?, cert_pem = ?, chain_pem = ?, key_pem = ?, domains = ?, issuer = ?, not_before = ?, not_after = ?, updated_at = ? WHERE id = ?`,
		c.Name, c.CertPEM, c.ChainPEM, c.KeyPEM, c.Domains, c.Issuer, c.NotBefore, c.NotAfter, c.UpdatedAt, c.ID)
	return err
}

func (s *Store) DeleteCertificate(id int64) error {
	_, err := s.q.Exec(`DELETE FROM custom_certificates WHERE id = ?`, id)
	return err
}

// CertificateUsage returns the hosts that use each custom certificate.
func (s *Store) CertificateUsage() (map[int64][]HostRef, error) {
	rows, err := s.q.Query(`
		SELECT hc.certificate_id, hc.host_type, hc.host_id, COALESCE(p.domains, r.domains, f.domains, ''), COALESCE(p.enabled, r.enabled, f.enabled, 0)
		FROM host_certificates hc
		LEFT JOIN proxy_hosts p ON hc.host_type = 'proxy' AND p.id = hc.host_id
		LEFT JOIN redirect_hosts r ON hc.host_type = 'redirect' AND r.id = hc.host_id
		LEFT JOIN file_hosts f ON hc.host_type = 'file' AND f.id = hc.host_id
		ORDER BY hc.host_type, hc.host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]HostRef{}
	for rows.Next() {
		var certID int64
		var h HostRef
		if err := rows.Scan(&certID, &h.Type, &h.ID, &h.Domains, &h.Enabled); err != nil {
			return nil, err
		}
		out[certID] = append(out[certID], h)
	}
	return out, rows.Err()
}
