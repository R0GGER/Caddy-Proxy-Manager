package logs

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	systemLine = `{"level":"error","ts":1795562122.994,"logger":"tls.renew","msg":"could not renew","identifiers":["a.example.com"]}`
	accessLine = `{"level":"info","ts":1795562122.5,"logger":"http.log.access.cpm_proxy_5","msg":"handled request","request":{"remote_ip":"10.0.0.9","client_ip":"1.2.3.4","method":"GET","host":"app.example.com","uri":"/x?y=1","headers":{"User-Agent":["curl/8.0"]}},"duration":0.0123,"size":10,"status":200}`
)

func TestParse(t *testing.T) {
	e, err := Parse([]byte(systemLine))
	if err != nil {
		t.Fatal(err)
	}
	want := `2026-11-24T23:15:22.994Z ERROR   [tls.renew] could not renew {"identifiers":["a.example.com"]}`
	if e.Source != SourceSystem || e.Level != "ERROR" || e.Text != want {
		t.Errorf("system: %+v\nwant text %q", e, want)
	}

	e, err = Parse([]byte(accessLine))
	if err != nil {
		t.Fatal(err)
	}
	want = `2026-11-24T23:15:22.500Z INFO    200 GET app.example.com /x?y=1 12ms 1.2.3.4 "curl/8.0"`
	if e.Source != "proxy_5" || e.Text != want {
		t.Errorf("access: %+v\nwant text %q", e, want)
	}

	for logger, source := range map[string]string{
		"http.log.access.cpm_redirect_3": "redirect_3",
		"http.log.access.cpm_system":     SourceSystem,
		"http.log.access.cpm_../x":       SourceSystem,
		"http.log.access.log0":           SourceSystem,
		"admin.api":                      SourceSystem,
	} {
		if got := sourceOf(logger); got != source {
			t.Errorf("sourceOf(%q) = %q, want %q", logger, got, source)
		}
	}

	if _, err := Parse([]byte("not json")); err == nil {
		t.Error("expected error for non-JSON line")
	}
}

func TestFilter(t *testing.T) {
	e := Entry{Level: "WARN", Text: "Something Happened"}
	for _, tc := range []struct {
		level, q string
		want     bool
	}{
		{"", "", true},
		{"warn", "", true},
		{"ERROR", "", false},
		{"", "happened", true},
		{"WARN", "nope", false},
		{"bogus", "", true},
	} {
		if got := NewFilter(tc.level, tc.q).Match(e); got != tc.want {
			t.Errorf("level=%q q=%q: got %v", tc.level, tc.q, got)
		}
	}
}

func TestStoreRingAndReload(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.ringSize = 3
	for i := 0; i < 5; i++ {
		line := fmt.Sprintf(`{"level":"info","ts":%d,"logger":"admin","msg":"m%d"}`, 1795562122+i, i)
		if err := s.Add([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Add([]byte(accessLine)); err != nil {
		t.Fatal(err)
	}

	got := s.Query(SourceSystem, Filter{}, 0)
	if len(got) != 3 || !strings.HasSuffix(got[0].Text, "m2") || !strings.HasSuffix(got[2].Text, "m4") {
		t.Errorf("ring: %+v", got)
	}
	if got := s.Query(SourceSystem, Filter{}, 2); len(got) != 2 || !strings.HasSuffix(got[1].Text, "m4") {
		t.Errorf("limit: %+v", got)
	}
	if got := s.Query("proxy_5", Filter{}, 10); len(got) != 1 {
		t.Errorf("proxy_5: %+v", got)
	}
	if got := s.Query("proxy_9", Filter{}, 10); len(got) != 0 {
		t.Errorf("unknown source: %+v", got)
	}
	if s.Size(SourceSystem) == 0 {
		t.Error("size is 0")
	}
	s.Close()

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got := s2.Query(SourceSystem, Filter{}, 0); len(got) != 5 {
		t.Errorf("reload: got %d entries", len(got))
	}
	var b strings.Builder
	if err := s2.Export(&b, SourceSystem, NewFilter("", "m3")); err != nil {
		t.Fatal(err)
	}
	if strings.Count(b.String(), "\n") != 1 || !strings.Contains(b.String(), "m3") {
		t.Errorf("export: %q", b.String())
	}
}

func TestStoreKnown(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Known = func(source string) bool {
		kind, id, ok := SourceHost(source)
		return ok && kind == "proxy" && id == 5
	}
	if err := s.Add([]byte(accessLine)); err != nil {
		t.Errorf("existing host refused: %v", err)
	}
	if err := s.Add([]byte(systemLine)); err != nil {
		t.Errorf("system line refused: %v", err)
	}
	if err := s.Add([]byte(strings.Replace(accessLine, "cpm_proxy_5", "cpm_proxy_6", 1))); err == nil {
		t.Error("line of an unknown host accepted")
	}
	if s.Size("proxy_6") != 0 {
		t.Error("unknown host got a log file")
	}
}

func TestStoreRotate(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.maxFile = 200
	for i := 0; i < 10; i++ {
		if err := s.Add([]byte(systemLine)); err != nil {
			t.Fatal(err)
		}
	}
	cur, err := os.Stat(filepath.Join(dir, "system.log"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "system.log.1")); err != nil {
		t.Fatalf("no rotated file: %v", err)
	}
	if cur.Size() > 200 {
		t.Errorf("current file is %d bytes", cur.Size())
	}
}

func TestCollector(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, loopback, _ := net.ParseCIDR("127.0.0.0/8")
	c, err := Listen("127.0.0.1:0", []*net.IPNet{loopback}, s)
	if err != nil {
		t.Fatal(err)
	}
	go c.Serve()
	defer c.Close()

	sub := s.Hub.Subscribe()
	defer s.Hub.Unsubscribe(sub)

	conn, err := net.Dial("tcp", c.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "%s\n%s\n", systemLine, accessLine)
	conn.Close()

	for i := 0; i < 2; i++ {
		select {
		case <-sub:
		case <-time.After(2 * time.Second):
			t.Fatalf("received %d of 2 entries", i)
		}
	}
	if len(s.Query("proxy_5", Filter{}, 0)) != 1 {
		t.Error("access entry not stored")
	}

	// More connections than allowed for one address are closed.
	for range maxConnsPerIP {
		conn, err := net.Dial("tcp", c.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
	}
	over, err := net.Dial("tcp", c.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer over.Close()
	over.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := over.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("connection over the limit stays open: %v", err)
	}

	_, deny, _ := net.ParseCIDR("10.255.255.0/24")
	c2, err := Listen("127.0.0.1:0", []*net.IPNet{deny}, s)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if c2.allowed(&net.TCPAddr{IP: net.ParseIP("127.0.0.1")}) {
		t.Error("sender outside CPM_LOG_ALLOW accepted")
	}

	c3, err := Listen("127.0.0.1:0", nil, s)
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	if c3.allowed(&net.TCPAddr{IP: net.ParseIP("127.0.0.1")}) {
		t.Error("empty allow list accepts a sender")
	}
}
