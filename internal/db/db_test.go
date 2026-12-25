package db

import (
	"path/filepath"
	"testing"
)

// Existing installations keep their DNS plugin on all hosts.
func TestMigrateDNSPluginScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cpm.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM schema_migrations WHERE version = 'migrations/021_dns_plugin_scope.sql';
		INSERT INTO plugins (key, enabled, apply_all, settings) VALUES ('transip', 1, 0, '{}'), ('crowdsec', 1, 0, '{}')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for key, want := range map[string]bool{"transip": true, "crowdsec": false} {
		var got bool
		if err := d.QueryRow(`SELECT apply_all FROM plugins WHERE key = ?`, key).Scan(&got); err != nil || got != want {
			t.Errorf("%s: apply_all = %v, want %v (err %v)", key, got, want, err)
		}
	}
}
