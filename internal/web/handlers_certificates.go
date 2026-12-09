package web

import (
	"context"
	"errors"
	"log"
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

// Status is the state shown in the badge and used by the filter: expired
// certificates are expired whether a host uses them or not.
func (c certRow) Status() string {
	if !c.InUse() && c.State != caddy.CertExpired {
		return "unused"
	}
	return c.State
}

// leftover is a valid certificate in Caddy's storage that no host uses.
func (c certRow) leftover() bool { return !c.Custom() && c.Status() == "unused" }

type certListData struct {
	Rows []certRow
	// ShowUnused lists only the unused certificates instead of the rest.
	ShowUnused bool
	// Leftovers is the number of valid unused certificates in Caddy's storage.
	Leftovers  int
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
func (s *Server) managedHosts() ([]models.HostRef, error) { return managedHosts(s.store) }

func managedHosts(store *models.Store) ([]models.HostRef, error) {
	var out []models.HostRef
	add := func(typ string, id int64, domains, scheme string, enabled bool, l models.HostLinks) {
		if enabled && scheme != "http" && l.CertificateID == 0 {
			out = append(out, models.HostRef{Type: typ, ID: id, Domains: domains, Enabled: enabled})
		}
	}
	proxies, err := store.ListProxyHosts()
	if err != nil {
		return nil, err
	}
	for _, h := range proxies {
		add(models.HostProxy, h.ID, h.Domains, h.Scheme, h.Enabled, h.HostLinks)
	}
	redirects, err := store.ListRedirectHosts()
	if err != nil {
		return nil, err
	}
	for _, h := range redirects {
		add(models.HostRedirect, h.ID, h.Domains, h.Scheme, h.Enabled, h.HostLinks)
	}
	files, err := store.ListFileHosts()
	if err != nil {
		return nil, err
	}
	for _, h := range files {
		add(models.HostFile, h.ID, h.Domains, h.Scheme, h.Enabled, h.HostLinks)
	}
	st, err := store.GetSettings()
	if err != nil {
		return nil, err
	}
	if domain := st.DefaultSite.HTTPSDomain(); domain != "" {
		out = append(out, models.HostRef{Type: hostDefaultSite, Domains: domain, Enabled: true})
	}
	return out, nil
}

// hostDefaultSite is the HostRef type of the catch-all domain of the default
// site, whose certificate Caddy also obtains.
const hostDefaultSite = "default"

// storedUsage returns per stored certificate the hosts that use it. A
// certificate is replaced, and so not in use, when each of its domains has
// another certificate that expires later, such as a Let's Encrypt certificate
// after a local one from Dry-run mode.
func storedUsage(stored []caddy.StoredCert, hosts []models.HostRef) [][]models.HostRef {
	latest := map[string]time.Time{}
	for _, c := range stored {
		for _, d := range c.Domains {
			if c.NotAfter.After(latest[d]) {
				latest[d] = c.NotAfter
			}
		}
	}
	out := make([][]models.HostRef, len(stored))
	for i, c := range stored {
		replaced := len(c.Domains) > 0
		for _, d := range c.Domains {
			if !latest[d].After(c.NotAfter) {
				replaced = false
			}
		}
		if !replaced {
			out[i] = hostsFor(hosts, c.Domains)
		}
	}
	return out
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

func (s *Server) certListData(showUnused bool) (certListData, error) {
	d := certListData{DataDir: s.applier.DataDir(), Counts: map[string]int{}, ShowUnused: showUnused}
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
	storedHosts := storedUsage(stored, hosts)
	for i, c := range stored {
		row := newCertRow(c.Domains, c.NotBefore, c.NotAfter, now)
		row.IssuerKey, row.Name, row.Issuer, row.Source = c.IssuerKey, c.Name, c.IssuerLabel(), "caddy"
		row.Title = c.Name
		if len(c.Domains) > 0 {
			row.Title = c.Domains[0]
		}
		row.Hosts = storedHosts[i]
		d.Rows = append(d.Rows, row)
	}
	rows := d.Rows[:0]
	for _, r := range d.Rows {
		d.Counts[r.Status()]++
		if r.leftover() {
			d.Leftovers++
		}
		keep := !r.leftover()
		if showUnused {
			keep = r.Status() == "unused"
		}
		if keep {
			rows = append(rows, r)
		}
	}
	d.Rows = rows
	return d, nil
}

func (s *Server) certificatesPage(w http.ResponseWriter, r *http.Request) {
	d, err := s.certListData(r.URL.Query().Get("show") == "unused")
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
	// Back is the page to return to after saving.
	Back string
}

// certBack limits the return page after a certificate save to known pages.
func certBack(v string) string {
	if v == pageCertificates.path {
		return v
	}
	return "/certificates"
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
	d := certFormData{IsNew: id == 0, FileMode: st.FileMode(), Back: certBack(r.URL.Query().Get("back"))}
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
	back := certBack(r.PostFormValue("back"))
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
			Cert: c, IsNew: id == 0, FileMode: st.FileMode(), Hosts: hosts, Error: s.errText(r, err), Back: back,
		})
		return
	}
	if warning == nil {
		warning = chainWarning
	}
	s.flashResult(w, r, s.T(r, "flash.cert_saved", c.Name), warning)
	ajaxRedirect(w, back)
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
	stored, err := caddy.ScanStorage(s.applier.DataDir())
	if err != nil {
		return c, nil, err
	}
	for i, u := range storedUsage(stored, hosts) {
		if stored[i].IssuerKey == c.IssuerKey && stored[i].Name == c.Name {
			return c, u, nil
		}
	}
	return c, nil, nil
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

// certificateCleanup removes every certificate from Caddy's storage that no
// host uses.
func (s *Server) certificateCleanup(w http.ResponseWriter, r *http.Request) {
	removed, err := cleanupLeftovers(s.store, s.applier.DataDir(), false, time.Now())
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
		http.Redirect(w, r, "/certificates?show=unused", http.StatusSeeOther)
		return
	}
	setFlash(w, "success", s.T(r, "flash.cert_cleanup", removed))
	http.Redirect(w, r, "/certificates", http.StatusSeeOther)
}

// certSelection is what the Certificates page selected for a bulk action:
// "c:<id>" values for custom certificates and "s:<issuer>|<name>" values for
// certificates in Caddy's storage.
type certSelection struct {
	CustomIDs []int64
	Stored    [][2]string
}

func parseCertSelection(values []string) certSelection {
	var sel certSelection
	for _, v := range values {
		switch {
		case strings.HasPrefix(v, "c:"):
			if id, err := strconv.ParseInt(v[2:], 10, 64); err == nil && id > 0 && !slices.Contains(sel.CustomIDs, id) {
				sel.CustomIDs = append(sel.CustomIDs, id)
			}
		case strings.HasPrefix(v, "s:"):
			if issuer, name, ok := strings.Cut(v[2:], "|"); ok && !slices.Contains(sel.Stored, [2]string{issuer, name}) {
				sel.Stored = append(sel.Stored, [2]string{issuer, name})
			}
		}
	}
	return sel
}

// selectedStored splits the selected certificates in Caddy's storage into
// those a host uses and the others; missing ones are left out.
func (s *Server) selectedStored(sel certSelection) (inUse, unused []caddy.StoredCert, err error) {
	if len(sel.Stored) == 0 {
		return nil, nil, nil
	}
	stored, err := caddy.ScanStorage(s.applier.DataDir())
	if errors.Is(err, caddy.ErrNoStorage) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	hosts, err := s.managedHosts()
	if err != nil {
		return nil, nil, err
	}
	for i, u := range storedUsage(stored, hosts) {
		c := stored[i]
		if !slices.Contains(sel.Stored, [2]string{c.IssuerKey, c.Name}) {
			continue
		}
		if len(u) > 0 {
			inUse = append(inUse, c)
		} else {
			unused = append(unused, c)
		}
	}
	return inUse, unused, nil
}

// reissueStored deletes certificates that hosts use from Caddy's storage
// with a single reissue, so Caddy requests new ones for all of them.
func (s *Server) reissueStored(r *http.Request, noteKey string, certs []caddy.StoredCert) error {
	var names []string
	for _, c := range certs {
		names = append(names, c.Domains...)
	}
	return s.applier.Reissue(currentUserID(r), s.T(r, noteKey, strings.Join(names, ", ")), names, func() error {
		var errs []error
		for _, c := range certs {
			errs = append(errs, caddy.DeleteStored(s.applier.DataDir(), c.IssuerKey, c.Name))
		}
		return errors.Join(errs...)
	})
}

// certificateBulk renews or deletes the selected certificates. Those the
// action doesn't apply to are skipped: only certificates in Caddy's storage
// that hosts use can be renewed, and custom certificates in use can't be
// deleted.
func (s *Server) certificateBulk(w http.ResponseWriter, r *http.Request) {
	action := r.PostFormValue("action")
	back := localPath(r.PostFormValue("back"), "/certificates")
	if action != "renew" && action != "delete" {
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	sel := parseCertSelection(r.PostForm["certs"])
	selected := len(sel.CustomIDs) + len(sel.Stored)
	if selected == 0 {
		setFlash(w, "warning", s.T(r, "bulk.err.none_certs"))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	inUse, unused, err := s.selectedStored(sel)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	done := 0
	var warning error
	if action == "renew" {
		if len(inUse) > 0 {
			if err = s.reissueStored(r, "note.cert_renewed", inUse); err == nil {
				done = len(inUse)
			}
		}
	} else {
		usage, uerr := s.store.CertificateUsage()
		if uerr != nil {
			s.serverError(w, r, uerr)
			return
		}
		var custom []models.Certificate
		for _, id := range sel.CustomIDs {
			if c, gerr := s.store.GetCertificate(id); gerr == nil && len(usage[id]) == 0 {
				custom = append(custom, c)
			}
		}
		if len(custom) > 0 {
			var names []string
			for _, c := range custom {
				names = append(names, c.Name)
			}
			warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.cert_deleted", strings.Join(names, ", ")), func(tx *models.Store) error {
				for _, c := range custom {
					if err := tx.DeleteCertificate(c.ID); err != nil {
						return err
					}
				}
				return nil
			})
			if err == nil {
				done += len(custom)
			}
		}
		for _, c := range unused {
			if err != nil {
				break
			}
			if err = caddy.DeleteStored(s.applier.DataDir(), c.IssuerKey, c.Name); err == nil {
				done++
			}
		}
		if err == nil && len(inUse) > 0 {
			if err = s.reissueStored(r, "note.cert_deleted", inUse); err == nil {
				done += len(inUse)
			}
		}
	}
	msg := s.T(r, map[string]string{"renew": "flash.certs_bulk_renewed", "delete": "flash.certs_bulk_deleted"}[action], done)
	if skipped := selected - done; skipped > 0 && err == nil {
		msg += " " + s.T(r, "certs.bulk_skipped", skipped)
	}
	switch {
	case err != nil:
		setFlash(w, "danger", s.errText(r, err))
	case warning != nil:
		setFlash(w, "warning", s.errText(r, warning))
	case done == 0:
		setFlash(w, "warning", msg)
	default:
		setFlash(w, "success", msg)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// cleanupLeftovers deletes the certificates in Caddy's storage that no host
// uses and that have expired (expired true) or are still valid (expired
// false). It returns how many it deleted.
func cleanupLeftovers(store *models.Store, dataDir string, expired bool, now time.Time) (int, error) {
	stored, err := caddy.ScanStorage(dataDir)
	if errors.Is(err, caddy.ErrNoStorage) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	hosts, err := managedHosts(store)
	if err != nil {
		return 0, err
	}
	usage := storedUsage(stored, hosts)
	removed := 0
	var failed error
	for i, c := range stored {
		if len(usage[i]) > 0 || now.Before(c.NotAfter) == expired {
			continue
		}
		if err := caddy.DeleteStored(dataDir, c.IssuerKey, c.Name); err != nil {
			failed = err
			continue
		}
		removed++
	}
	return removed, failed
}

// CertCleanupInterval is how often RunCertCleanup removes expired certificates
// that no host uses from Caddy's storage.
const CertCleanupInterval = 6 * time.Hour

// RunCertCleanup removes expired certificates that no host uses from Caddy's
// storage, shortly after the start and then every CertCleanupInterval, until
// ctx is done.
func RunCertCleanup(ctx context.Context, store *models.Store, applier *caddy.Applier) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		n, err := cleanupLeftovers(store, applier.DataDir(), true, time.Now())
		switch {
		case err != nil:
			log.Printf("certificates: cleanup: %v", err)
		case n > 0:
			log.Printf("certificates: %d expired unused certificates removed from Caddy's storage", n)
		}
		timer.Reset(CertCleanupInterval)
	}
}
