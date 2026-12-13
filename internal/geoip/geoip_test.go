package geoip

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestDownload(t *testing.T) {
	body := archive(t, map[string]string{
		"GeoLite2-Country_20261211/COPYRIGHT.txt":          "c",
		"GeoLite2-Country_20261211/GeoLite2-Country.mmdb": "mmdb-data",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		if user != "123" || pass != "key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.URL.Path, "/GeoLite2-Country/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	URL = srv.URL + "/geoip/databases/%s/download?suffix=tar.gz"

	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	name, err := Download(context.Background(), "123", "key", "GeoLite2-Country", root)
	if err != nil || name != "GeoLite2-Country.mmdb" {
		t.Fatalf("download: %q %v", name, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != "mmdb-data" {
		t.Fatalf("database: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, name+".download")); err == nil {
		t.Error("temporary file left behind")
	}

	if _, err := Download(context.Background(), "123", "wrong", "GeoLite2-Country", root); err == nil {
		t.Error("expected error for a wrong license key")
	}
	if _, err := Download(context.Background(), "", "", "GeoLite2-Country", root); err == nil {
		t.Error("expected error without credentials")
	}
	if _, err := Download(context.Background(), "123", "key", "GeoLite2-ASN", root); err == nil {
		t.Error("ASN accepted")
	}
	// City is a valid edition, but this server has no such archive.
	if _, err := Download(context.Background(), "123", "key", "GeoLite2-City", root); err == nil {
		t.Error("expected error for a failed download")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != "mmdb-data" {
		t.Error("failed download replaced the database")
	}
}
