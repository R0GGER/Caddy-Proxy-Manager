package web

import (
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// certRow is one certificate on the Certificates page: a custom certificate
// (ID > 0) or one from Caddy's storage (IssuerKey and Name set).
type certRow struct {
	ID        int64
	IssuerKey string
	Name      string
	Title     string
	Domains   []string
	Issuer    string
	Source    string
	NotBefore time.Time
	NotAfter  time.Time
	State     string
	// Left is the remaining time as a message key plus its number.
	LeftKey string
	LeftN   int
	// Percent is the part of the lifetime that is left.
	Percent int
	Hosts   []models.HostRef
}

func (c certRow) Custom() bool { return c.ID > 0 }
func (c certRow) InUse() bool  { return len(c.Hosts) > 0 }

// Primary is the first domain of the certificate.
func (c certRow) Primary() string {
	if len(c.Domains) > 0 {
		return c.Domains[0]
	}
	return c.Title
}

// MoreDomains is the number of domains after the first one.
func (c certRow) MoreDomains() int { return max(len(c.Domains)-1, 0) }

// remaining describes the time until (or since) expiry as a message key
// under certs.left. or certs.ago. and the number for it.
func remaining(d time.Duration) (string, int) {
	prefix := "certs.left."
	if d < 0 {
		prefix, d = "certs.ago.", -d
	}
	switch {
	case d < time.Hour:
		return prefix + "lt_hour", 0
	case d < 2*time.Hour:
		return prefix + "hour", 1
	case d < 48*time.Hour:
		return prefix + "hours", int(d.Hours())
	}
	return prefix + "days", int(d.Hours() / 24)
}

// Status is the state shown in the badge and used by the filter.
func (c certRow) Status() string {
	if !c.InUse() && c.State != caddy.CertExpired {
		return "unused"
	}
	return c.State
}

type certListData struct {
	Rows       []certRow
	DataDir    string
	NoStorage  bool
	StorageErr string
	FileMode   bool
	Counts     map[string]int
}

func newCertRow(domains []string, notBefore, notAfter, now time.Time) certRow {
	r := certRow{
		Domains:   domains,
		NotBefore: notBefore,
		NotAfter:  notAfter,
		State:     caddy.CertState(notBefore, notAfter, now),
	}
	r.LeftKey, r.LeftN = remaining(notAfter.Sub(now))
	if life := notAfter.Sub(notBefore); life > 0 {
		r.Percent = int(math.Round(100 * float64(notAfter.Sub(now)) / float64(life)))
		r.Percent = min(max(r.Percent, 0), 100)
	}
	return r
}

// managedHosts lists the enabled HTTPS hosts without a custom certificate, so
// their certificates come from Caddy's storage.
func (s *Server) managedHosts() ([]models.HostRef, error) {
	var out []models.HostRef
	add := func(typ string, id int64, domains, scheme string, enabled bool, l models.HostLinks) {
		if enabled && scheme != "http" && l.CertificateID == 0 {
			out = append(out, models.HostRef{Type: typ, ID: id, Domains: domains, Enabled: enabled})
		}
	}
	proxies, err := s.store.ListProxyHosts()
	if err != nil {
		return nil, err
	}
	for _, h := range proxies {
		add(models.HostProxy, h.ID, h.Domains, h.Scheme, h.Enabled, h.HostLinks)
	}
	redirects, err := s.store.ListRedirectHosts()
	if err != nil {
		return nil, err
	}
	for _, h := range redirects {
		add(models.HostRedirect, h.ID, h.Domains, h.Scheme, h.Enabled, h.HostLinks)
	}
	files, err := s.store.ListFileHosts()
	if err != nil {
		return nil, err
	}
	for _, h := range files {
		add(models.HostFile, h.ID, h.Domains, h.Scheme, h.Enabled, h.HostLinks)
	}
	return out, nil
}

// hostsFor returns the hosts with a domain that is one of names; Caddy
// requests a certificate per site address, so names match exactly.
func hostsFor(hosts []models.HostRef, names []string) []models.HostRef {
	var out []models.HostRef
	for _, h := range hosts {
		for _, d := range models.SplitList(h.Domains) {
			if slices.Contains(names, d) {
				out = append(out, h)
				break
			}
		}
	}
	return out
}

func (s *Server) certListData() (certListData, error) {
	d := certListData{DataDir: s.applier.DataDir(), Counts: map[string]int{}}
	st, err := s.store.GetSettings()
	if err != nil {
		return d, err
	}
	d.FileMode = st.FileMode()
	now := time.Now()

	custom, err := s.store.ListCertificates()
	if err != nil {
		return d, err
	}
	usage, err := s.store.CertificateUsage()
	if err != nil {
		return d, err
	}
	for _, c := range custom {
		row := newCertRow(c.DomainList(), time.Unix(c.NotBefore, 0), time.Unix(c.NotAfter, 0), now)
		row.ID, row.Title, row.Issuer, row.Source = c.ID, c.Name, c.Issuer, "custom"
		row.Hosts = usage[c.ID]
		d.Rows = append(d.Rows, row)
	}

	stored, err := caddy.ScanStorage(d.DataDir)
	switch {
	case errors.Is(err, caddy.ErrNoStorage):
		d.NoStorage = true
	case err != nil:
		d.StorageErr = err.Error()
	}
	hosts, err := s.managedHosts()
	if err != nil {
		return d, err
	}
	for _, c := range stored {
		row := newCertRow(c.Domains, c.NotBefore, c.NotAfter, now)
		row.IssuerKey, row.Name, row.Issuer, row.Source = c.IssuerKey, c.Name, c.IssuerLabel(), "caddy"
		row.Title = c.Name
		if len(c.Domains) > 0 {
			row.Title = c.Domains[0]
		}
		row.Hosts = hostsFor(hosts, c.Domains)
		d.Rows = append(d.Rows, row)
	}
	for _, r := range d.Rows {
		d.Counts[r.Status()]++
	}
	return d, nil
}

func (s *Server) certificatesPage(w http.ResponseWriter, r *http.Request) {
	d, err := s.certListData()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "certificates", s.T(r, "nav.certificates"), "certificates", d)
}

type certFormData struct {
	Cert     models.Certificate
	IsNew    bool
	FileMode bool
	Hosts    []models.HostRef
	Error    string
}

func (s *Server) certificateForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := certFormData{IsNew: id == 0, FileMode: st.FileMode()}
	if id > 0 {
		if d.Cert, err = s.store.GetCertificate(id); err != nil {
			http.NotFound(w, r)
			return
		}
		usage, err := s.store.CertificateUsage()
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		d.Hosts = usage[id]
	}
	s.fragment(w, r, http.StatusOK, "certificate_form", d)
}

func (s *Server) certificateSave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	c := models.Certificate{
		ID:       id,
		Name:     strings.TrimSpace(r.PostFormValue("name")),
		CertPEM:  r.PostFormValue("cert_pem"),
		ChainPEM: r.PostFormValue("chain_pem"),
		KeyPEM:   r.PostFormValue("key_pem"),
	}
	var hosts []models.HostRef
	var err error
	if id > 0 {
		cur, gerr := s.store.GetCertificate(id)
		if gerr != nil {
			http.NotFound(w, r)
			return
		}
		if strings.TrimSpace(c.KeyPEM) == "" {
			c.KeyPEM = cur.KeyPEM
		}
		if usage, uerr := s.store.CertificateUsage(); uerr == nil {
			hosts = usage[id]
		}
	}
	var chainWarning, warning error
	if strings.TrimSpace(c.KeyPEM) == "" {
		err = i18n.Errorf("certs.err.no_key")
	} else {
		chainWarning, err = caddy.PrepareCertificate(&c)
	}
	if err == nil {
		for _, h := range hosts {
			for _, dom := range models.SplitList(h.Domains) {
				if err == nil && !caddy.CoversDomain(c.DomainList(), dom) {
					err = i18n.Errorf("hosts.err.cert_domain", c.Name, strconv.Quote(dom))
				}
			}
		}
	}
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.cert_saved", c.Name), func(tx *models.Store) error {
			return tx.SaveCertificate(&c)
		})
	}
	if err != nil {
		st, _ := s.store.GetSettings()
		c.KeyPEM = ""
		s.fragment(w, r, http.StatusUnprocessableEntity, "certificate_form", certFormData{
			Cert: c, IsNew: id == 0, FileMode: st.FileMode(), Hosts: hosts, Error: s.errText(r, err),
		})
		return
	}
	if warning == nil {
		warning = chainWarning
	}
	s.flashResult(w, r, s.T(r, "flash.cert_saved", c.Name), warning)
	ajaxRedirect(w, "/certificates")
}

func (s *Server) certificateDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	c, err := s.store.GetCertificate(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	usage, err := s.store.CertificateUsage()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if hosts := usage[id]; len(hosts) > 0 {
		setFlash(w, "danger", s.T(r, "certs.err.in_use", c.Name, len(hosts)))
		http.Redirect(w, r, "/certificates", http.StatusSeeOther)
		return
	}
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.cert_deleted", c.Name), func(tx *models.Store) error {
		return tx.DeleteCertificate(id)
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.cert_deleted", c.Name), warning)
	}
	http.Redirect(w, r, "/certificates", http.StatusSeeOther)
}

// storedCert finds the stored certificate named in the form and the hosts that use it.
func (s *Server) storedCert(r *http.Request) (caddy.StoredCert, []models.HostRef, error) {
	c, err := caddy.FindStored(s.applier.DataDir(), r.PostFormValue("issuer"), r.PostFormValue("name"))
	if err != nil {
		return c, nil, err
	}
	hosts, err := s.managedHosts()
	if err != nil {
		return c, nil, err
	}
	return c, hostsFor(hosts, c.Domains), nil
}

// certificateRenew makes Caddy request a new certificate for a stored
// certificate that is in use.
func (s *Server) certificateRenew(w http.ResponseWriter, r *http.Request) {
	c, hosts, err := s.storedCert(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	names := strings.Join(c.Domains, ", ")
	if len(hosts) == 0 {
		setFlash(w, "warning", s.T(r, "certs.err.renew_unused", names))
		http.Redirect(w, r, "/certificates", http.StatusSeeOther)
		return
	}
	err = s.applier.Reissue(currentUserID(r), s.T(r, "note.cert_renewed", names), c.Domains, func() error {
		return caddy.DeleteStored(s.applier.DataDir(), c.IssuerKey, c.Name)
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		setFlash(w, "success", s.T(r, "flash.cert_renewed", names))
	}
	http.Redirect(w, r, "/certificates", http.StatusSeeOther)
}

// certificateStorageDelete removes a certificate from Caddy's storage. When a
// host still uses it, Caddy immediately requests a new one.
func (s *Server) certificateStorageDelete(w http.ResponseWriter, r *http.Request) {
	c, hosts, err := s.storedCert(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	names := strings.Join(c.Domains, ", ")
	remove := func() error { return caddy.DeleteStored(s.applier.DataDir(), c.IssuerKey, c.Name) }
	if len(hosts) > 0 {
		err = s.applier.Reissue(currentUserID(r), s.T(r, "note.cert_deleted", names), c.Domains, remove)
	} else {
		err = remove()
	}
	switch {
	case err != nil:
		setFlash(w, "danger", s.errText(r, err))
	case len(hosts) > 0:
		setFlash(w, "success", s.T(r, "flash.cert_deleted_reissue", names))
	default:
		setFlash(w, "success", s.T(r, "flash.cert_deleted", names))
	}
	http.Redirect(w, r, "/certificates", http.StatusSeeOther)
}
