package health

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cpm/internal/models"
)

type fakeStore struct {
	settings models.Settings
	proxies  []models.ProxyHost
}

func (f *fakeStore) GetSettings() (models.Settings, error)       { return f.settings, nil }
func (f *fakeStore) ListProxyHosts() ([]models.ProxyHost, error) { return f.proxies, nil }

func statusServer(t *testing.T, code int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func hostPort(srv *httptest.Server) string {
	return strings.TrimPrefix(strings.TrimPrefix(srv.URL, "http://"), "https://")
}

func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func TestCheckStatusCodes(t *testing.T) {
	m := New(&fakeStore{})
	for code, want := range map[int]string{
		200: StateUp, 302: StateUp, 401: StateUp, 404: StateUp,
		500: StateDown, 502: StateDown, 503: StateDown,
	} {
		r := m.check(context.Background(), probe{url: statusServer(t, code).URL})
		if r.State != want || r.Code != code {
			t.Fatalf("%d: got %s (code %d), want %s", code, r.State, r.Code, want)
		}
		if r.CheckedAt == 0 {
			t.Fatalf("%d: CheckedAt not set", code)
		}
	}
}

func TestCheckPrefersHead(t *testing.T) {
	var got atomic.Value
	got.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Method)
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(strings.Repeat("x", 8192)))
	}))
	defer srv.Close()

	r := New(&fakeStore{}).check(context.Background(), probe{url: srv.URL})
	if r.State != StateUp || got.Load().(string) != http.MethodHead {
		t.Fatalf("want HEAD/up, got method=%v result=%+v", got.Load(), r)
	}
}

func TestCheckFallsBackToGet(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(strings.Repeat("x", 8192)))
	}))
	defer srv.Close()

	r := New(&fakeStore{}).check(context.Background(), probe{url: srv.URL})
	if r.State != StateUp || r.Code != http.StatusOK {
		t.Fatalf("fallback: %+v", r)
	}
	if len(methods) != 2 || methods[0] != http.MethodHead || methods[1] != http.MethodGet {
		t.Fatalf("methods: %v", methods)
	}
}

func TestCheckUnreachable(t *testing.T) {
	m := New(&fakeStore{})
	r := m.check(context.Background(), probe{url: "http://" + closedPort(t)})
	if r.State != StateDown || r.Error == "" || strings.Contains(r.Error, "http://") {
		t.Fatalf("closed port: %+v", r)
	}
}

func TestCheckTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	m := New(&fakeStore{})
	m.timeout = 100 * time.Millisecond
	r := m.check(context.Background(), probe{url: srv.URL})
	if r.State != StateDown || r.Error != "timeout" {
		t.Fatalf("timeout: %+v", r)
	}
}

func TestCheckDoesNotFollowRedirects(t *testing.T) {
	broken := statusServer(t, 500)
	srv := httptest.NewServer(http.RedirectHandler(broken.URL, http.StatusFound))
	defer srv.Close()

	r := New(&fakeStore{}).check(context.Background(), probe{url: srv.URL})
	if r.State != StateUp || r.Code != http.StatusFound {
		t.Fatalf("redirect: %+v", r)
	}
}

func TestCheckInsecureTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	m := New(&fakeStore{})
	if r := m.check(context.Background(), probe{url: srv.URL}); r.State != StateDown {
		t.Fatalf("self-signed certificate accepted: %+v", r)
	}
	if r := m.check(context.Background(), probe{url: srv.URL, insecure: true}); r.State != StateUp {
		t.Fatalf("insecure check failed: %+v", r)
	}
}

func TestTargetsSkipped(t *testing.T) {
	store := &fakeStore{
		proxies: []models.ProxyHost{
			{ID: 1, Domains: "a.example.com", Scheme: "auto", UpstreamScheme: "https_insecure", Destination: "10.0.0.1:443", Enabled: true},
			{ID: 2, Domains: "b.example.com", Scheme: "http", UpstreamScheme: "http", Destination: "10.0.0.2:80"},
			{ID: 3, Domains: "*.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.3:80", Enabled: true},
		},
	}
	targets, err := New(store).targets(models.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]target{}
	for _, tg := range targets {
		got[tg.key] = tg
	}

	if p := got["proxy:1"]; p.src.url != "https://a.example.com" || p.dst.url != "https://10.0.0.1:443" || !p.dst.insecure || p.src.insecure {
		t.Fatalf("proxy:1: %+v", p)
	}
	if p := got["proxy:2"]; p.src.url != "" || p.dst.url != "" {
		t.Fatalf("disabled host is checked: %+v", p)
	}
	if p := got["proxy:3"]; p.src.url != "" || p.dst.url == "" {
		t.Fatalf("wildcard: %+v", p)
	}
	if len(got) != 3 {
		t.Fatalf("targets: %v", got)
	}

	targets, _ = New(store).targets(models.Settings{DryRun: true})
	for _, tg := range targets {
		if tg.key == "proxy:1" && !tg.src.insecure {
			t.Error("dry run source must skip certificate checks")
		}
	}
}

func TestRunPublishesOnlyChanges(t *testing.T) {
	var code atomic.Int32
	code.Store(200)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(code.Load()))
	}))
	defer upstream.Close()
	source := statusServer(t, 200)

	store := &fakeStore{proxies: []models.ProxyHost{{
		ID: 7, Domains: hostPort(source), Scheme: "http", UpstreamScheme: "http", Destination: hostPort(upstream), Enabled: true,
	}}}
	m := New(store)
	sub := m.Subscribe()
	defer m.Unsubscribe(sub)
	ctx := context.Background()

	next := func() (Event, bool) {
		select {
		case e := <-sub:
			return e, true
		default:
			return Event{}, false
		}
	}

	m.Run(ctx, store.settings)
	e, ok := next()
	if !ok || e.Type != EventUpdate || e.Hosts["proxy:7"].Src.State != StateUp || e.Hosts["proxy:7"].Dst.State != StateUp {
		t.Fatalf("first run: %+v %v", e, ok)
	}

	m.Run(ctx, store.settings)
	if e, ok := next(); ok {
		t.Fatalf("unchanged state published: %+v", e)
	}

	code.Store(502)
	m.Run(ctx, store.settings)
	e, ok = next()
	if !ok || e.Hosts["proxy:7"].Dst.State != StateDown || e.Hosts["proxy:7"].Dst.Code != 502 {
		t.Fatalf("change not published: %+v %v", e, ok)
	}
	if snap := m.Snapshot(); snap["proxy:7"].Dst.State != StateDown {
		t.Fatalf("snapshot: %+v", snap)
	}

	m.Run(ctx, models.Settings{HealthDisabled: true})
	if e, ok := next(); !ok || e.Type != EventReset {
		t.Fatalf("disable: %+v %v", e, ok)
	}
	if len(m.Snapshot()) != 0 {
		t.Fatal("results kept after disabling")
	}
	m.Run(ctx, models.Settings{HealthDisabled: true})
	if e, ok := next(); ok {
		t.Fatalf("second reset published: %+v", e)
	}
}

func TestCloseEndsSubscriptions(t *testing.T) {
	m := New(&fakeStore{})
	sub := m.Subscribe()
	m.Close()
	if _, open := <-sub; open {
		t.Fatal("subscription still open")
	}
	if _, open := <-m.Subscribe(); open {
		t.Fatal("subscribe after close returns open channel")
	}
}

func TestHealthInterval(t *testing.T) {
	for in, want := range map[int]int{0: 30, 5: 30, 10: 10, 120: 120, 3600: 3600, 4000: 30} {
		if got := (models.Settings{HealthInterval: in}).HealthSeconds(); got != want {
			t.Fatalf("HealthSeconds(%d) = %d, want %d", in, got, want)
		}
	}
}
