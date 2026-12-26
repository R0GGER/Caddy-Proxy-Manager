package config

import (
	"net"
	"testing"
)

func TestParseAllow(t *testing.T) {
	private := []string{"127.0.0.1", "::1", "10.1.2.3", "172.17.0.1", "192.168.1.10", "fd00::1"}
	public := []string{"8.8.8.8", "100.64.0.1", "172.32.0.1", "2001:db8::1"}
	for _, tc := range []struct {
		name, raw   string
		allow, deny []string
	}{
		{"empty", "", private, public},
		{"only commas", " , ,", private, public},
		{"keyword and address", "Private_Ranges, 203.0.113.5", append([]string{"203.0.113.5"}, private...), append([]string{"203.0.113.6"}, public...)},
		{"own list", "203.0.113.0/24,2001:db8::1", []string{"203.0.113.9", "2001:db8::1"}, append([]string{"2001:db8::2"}, private...)},
		{"everyone", "0.0.0.0/0,::/0", append([]string{"8.8.8.8", "2001:db8::1"}, private...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nets, err := parseAllow(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			for _, ip := range tc.allow {
				if !contains(nets, ip) {
					t.Errorf("%s refused", ip)
				}
			}
			for _, ip := range tc.deny {
				if contains(nets, ip) {
					t.Errorf("%s accepted", ip)
				}
			}
		})
	}
	for _, raw := range []string{"caddy", "300.1.1.1", "10.0.0.0/33", "private_ranges,nonsense"} {
		if _, err := parseAllow(raw); err == nil {
			t.Errorf("%q: no error", raw)
		}
	}
}

func contains(nets []*net.IPNet, ip string) bool {
	for _, n := range nets {
		if n.Contains(net.ParseIP(ip)) {
			return true
		}
	}
	return false
}
