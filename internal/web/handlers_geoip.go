package web

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"cpm/internal/caddy"
	"cpm/internal/geoip"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// GeoIPCheckInterval is how often the GeoIP database is checked for an update.
const GeoIPCheckInterval = 6 * time.Hour

// downloadGeoIP downloads the GeoLite2 edition chosen in the plugin settings
// into the plugin folder and returns the file name.
func downloadGeoIP(ctx context.Context, st models.Settings, p models.Plugin) (string, error) {
	def, _ := caddy.PluginByKey("geoip")
	root, err := openPluginRoot(st, def.Key)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return geoip.Download(ctx, def.Value(p, "account_id"), def.Value(p, "license_key"), def.Value(p, "edition"), root)
}

// geoIPDue reports whether the plugin keeps the downloaded database up to
// date and that database is missing or older than geoip.UpdateAfter. A file
// the user picked or a custom path is left alone.
func geoIPDue(st models.Settings, p models.Plugin, now time.Time) bool {
	def, _ := caddy.PluginByKey("geoip")
	if !p.Enabled || def.Value(p, "account_id") == "" || def.Value(p, "license_key") == "" ||
		caddy.PathSource(p, "db_path") != caddy.SourceFolder {
		return false
	}
	name := geoip.FileName(def.Value(p, "edition"))
	if p.Settings["db_path"] != name {
		return false
	}
	info, err := os.Stat(filepath.Join(filepath.FromSlash(st.PluginDir(def.Key)), name))
	return err != nil || now.Sub(info.ModTime()) >= geoip.UpdateAfter
}

// RunGeoIPUpdates refreshes the GeoIP database shortly after the start and
// then every GeoIPCheckInterval when it is due, and makes Caddy reload it.
func RunGeoIPUpdates(ctx context.Context, store *models.Store, applier *caddy.Applier) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := updateGeoIP(ctx, store, applier, time.Now()); err != nil {
			log.Printf("geoip: update: %s", i18n.Localize(i18n.Default, err))
		}
		timer.Reset(GeoIPCheckInterval)
	}
}

func updateGeoIP(ctx context.Context, store *models.Store, applier *caddy.Applier, now time.Time) error {
	plugins, err := store.ListPlugins()
	if err != nil {
		return err
	}
	st, err := store.GetSettings()
	if err != nil {
		return err
	}
	p := plugins["geoip"]
	if !geoIPDue(st, p, now) {
		return nil
	}
	name, err := downloadGeoIP(ctx, st, p)
	if err != nil {
		return err
	}
	log.Printf("geoip: %s updated", name)
	return applier.Reload(0, i18n.T(i18n.Default, "note.geoip_updated"))
}
