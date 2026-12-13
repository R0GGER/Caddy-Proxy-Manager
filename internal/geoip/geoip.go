// Package geoip downloads the free MaxMind GeoLite2 databases.
package geoip

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"time"

	"cpm/internal/i18n"
)

// Editions are the GeoLite2 databases the GeoIP plugin can filter on.
var Editions = []string{"GeoLite2-Country", "GeoLite2-City"}

// URL is the download URL; %s is the edition. A variable so tests can point
// it at a local server.
var URL = "https://download.maxmind.com/geoip/databases/%s/download?suffix=tar.gz"

// UpdateAfter is the age after which a downloaded database is refreshed;
// MaxMind publishes new GeoLite2 data twice a week.
const UpdateAfter = 7 * 24 * time.Hour

const maxDBBytes = 512 << 20

// FileName is the name the database of an edition is stored under.
func FileName(edition string) string { return edition + ".mmdb" }

// Download fetches an edition with the account ID and license key and stores
// the .mmdb from the archive in dst. The file is replaced only after the
// download is complete. It returns the file name.
func Download(ctx context.Context, accountID, licenseKey, edition string, dst *os.Root) (string, error) {
	if accountID == "" || licenseKey == "" {
		return "", i18n.Errorf("geoip.err.credentials")
	}
	if !slices.Contains(Editions, edition) {
		return "", i18n.Errorf("geoip.err.edition", edition)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(URL, edition), nil)
	if err != nil {
		return "", err
	}
	// The download redirects to another host; net/http drops the credentials there.
	req.SetBasicAuth(accountID, licenseKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", i18n.Errorf("geoip.err.download", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return "", i18n.Errorf("geoip.err.auth")
	case resp.StatusCode != http.StatusOK:
		return "", i18n.Errorf("geoip.err.download", resp.Status)
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return "", i18n.Errorf("geoip.err.download", err)
	}
	tr := tar.NewReader(gz)
	name := FileName(edition)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return "", i18n.Errorf("geoip.err.no_database", name)
		}
		if err != nil {
			return "", i18n.Errorf("geoip.err.download", err)
		}
		if hdr.Typeflag != tar.TypeReg || path.Base(hdr.Name) != name {
			continue
		}
		if err := writeFile(dst, name, io.LimitReader(tr, maxDBBytes+1)); err != nil {
			return "", err
		}
		return name, nil
	}
}

func writeFile(dst *os.Root, name string, src io.Reader) error {
	tmp := name + ".download"
	out, err := dst.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, src)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		dst.Remove(tmp)
		return i18n.Errorf("geoip.err.download", err)
	}
	if n > maxDBBytes {
		dst.Remove(tmp)
		return i18n.Errorf("geoip.err.too_large", name)
	}
	return dst.Rename(tmp, name)
}
