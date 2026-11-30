// Package health periodically checks whether the source and destination of
// the proxy hosts respond, and streams state changes to viewers.
package health

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"cpm/internal/models"
)

const (
	StateUp      = "up"
	StateDown    = "down"
	StateUnknown = "unknown"
)

// Event types sent to subscribers.
const (
	// EventSnapshot holds all hosts; hosts it lacks are unknown.
	EventSnapshot = "snapshot"
	// EventUpdate holds only the hosts whose state changed.
	EventUpdate = "update"
	// EventReset means monitoring was switched off.
	EventReset = "reset"
)

const (
	defaultTimeout = 5 * time.Second
	maxParallel    = 8
)

type Result struct {
	State     string `json:"state"`
	Code      int    `json:"code,omitempty"`
	LatencyMs int64  `json:"ms,omitempty"`
	Error     string `json:"error,omitempty"`
	CheckedAt int64  `json:"checked,omitempty"`
}

// Pair is the result of the source and the destination of one host.
type Pair struct {
	Src Result `json:"src"`
	Dst Result `json:"dst"`
}

type Event struct {
	Type  string          `json:"type"`
	Hosts map[string]Pair `json:"hosts,omitempty"`
}

// Key identifies a host in snapshots and events, e.g. "proxy:3".
func Key(hostType string, id int64) string {
	return hostType + ":" + strconv.FormatInt(id, 10)
}

// Store is the part of models.Store the monitor reads.
type Store interface {
	GetSettings() (models.Settings, error)
	ListProxyHosts() ([]models.ProxyHost, error)
}

type Monitor struct {
	store    Store
	timeout  time.Duration
	secure   *http.Client
	insecure *http.Client
	kick     chan struct{}

	mu      sync.Mutex
	results map[string]Pair
	subs    map[chan Event]struct{}
	closed  bool
}

func New(store Store) *Monitor {
	return &Monitor{
		store:    store,
		timeout:  defaultTimeout,
		secure:   newClient(false),
		insecure: newClient(true),
		kick:     make(chan struct{}, 1),
		results:  map[string]Pair{},
		subs:     map[chan Event]struct{}{},
	}
}

func newClient(insecure bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:       (&net.Dialer{Timeout: defaultTimeout}).DialContext,
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: insecure},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Start checks all hosts every interval from the settings until ctx ends.
func (m *Monitor) Start(ctx context.Context) {
	for {
		interval := models.Settings{}.HealthEvery()
		if st, err := m.store.GetSettings(); err == nil {
			interval = st.HealthEvery()
			m.Run(ctx, st)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case <-time.After(interval):
		}
	}
}

// Kick starts a new round right away, e.g. after a host or the settings changed.
func (m *Monitor) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Run checks every host once and publishes the hosts whose state changed.
func (m *Monitor) Run(ctx context.Context, st models.Settings) {
	if st.HealthDisabled {
		m.mu.Lock()
		had := len(m.results) > 0
		m.results = map[string]Pair{}
		m.mu.Unlock()
		if had {
			m.publish(Event{Type: EventReset})
		}
		return
	}
	targets, err := m.targets(st)
	if err != nil {
		return
	}

	next := make(map[string]Pair, len(targets))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxParallel)
	for _, tg := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p := Pair{Src: m.check(ctx, tg.src), Dst: m.check(ctx, tg.dst)}
			mu.Lock()
			next[tg.key] = p
			mu.Unlock()
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}

	changed := map[string]Pair{}
	m.mu.Lock()
	for k, p := range next {
		old, ok := m.results[k]
		if !ok || old.Src.State != p.Src.State || old.Dst.State != p.Dst.State {
			changed[k] = p
		}
	}
	m.results = next
	m.mu.Unlock()
	if len(changed) > 0 {
		m.publish(Event{Type: EventUpdate, Hosts: changed})
	}
}

// Snapshot returns the latest result of every checked host.
func (m *Monitor) Snapshot() map[string]Pair {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]Pair, len(m.results))
	for k, p := range m.results {
		out[k] = p
	}
	return out
}

// Subscribe returns a channel with state changes. It is closed by
// Unsubscribe or when the monitor shuts down.
func (m *Monitor) Subscribe() chan Event {
	ch := make(chan Event, 16)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		close(ch)
		return ch
	}
	m.subs[ch] = struct{}{}
	return ch
}

func (m *Monitor) Unsubscribe(ch chan Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.subs[ch]; ok {
		delete(m.subs, ch)
		close(ch)
	}
}

// Close ends every subscription, so streaming handlers return on shutdown.
func (m *Monitor) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for ch := range m.subs {
		delete(m.subs, ch)
		close(ch)
	}
}

// publish skips a subscriber that cannot keep up instead of stalling the monitor.
func (m *Monitor) publish(e Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// probe is one URL to check; an empty url means the side is not checked.
type probe struct {
	url      string
	insecure bool
}

type target struct {
	key      string
	src, dst probe
}

func (m *Monitor) targets(st models.Settings) ([]target, error) {
	proxies, err := m.store.ListProxyHosts()
	if err != nil {
		return nil, err
	}
	var out []target
	for _, h := range proxies {
		tg := target{key: Key(models.HostProxy, h.ID)}
		if h.Enabled {
			tg.src = sourceProbe(h.Scheme, h.DomainList(), st.DryRun)
			if checkable(h.Destination) {
				tg.dst = probe{url: h.DestinationURL(), insecure: h.UpstreamScheme == "https_insecure"}
			}
		}
		out = append(out, tg)
	}
	return out, nil
}

// sourceProbe checks the first domain the way the host list links to it.
// Certificates of the local CA used for dry runs are not trusted by CPM.
func sourceProbe(scheme string, domains []string, dryRun bool) probe {
	if len(domains) == 0 || strings.HasPrefix(domains[0], "*") || !checkable(domains[0]) {
		return probe{}
	}
	if scheme == "http" {
		return probe{url: "http://" + domains[0]}
	}
	return probe{url: "https://" + domains[0], insecure: dryRun}
}

// checkable rejects empty values and values with Caddy placeholders.
func checkable(v string) bool {
	return v != "" && !strings.ContainsAny(v, "{}")
}

func (m *Monitor) check(ctx context.Context, p probe) Result {
	if p.url == "" {
		return Result{State: StateUnknown}
	}
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	client := m.secure
	if p.insecure {
		client = m.insecure
	}
	start := time.Now()
	// Prefer HEAD so reverse proxies (Caddy) are not left with an incomplete
	// response body when the checker closes early. Fall back to GET when the
	// upstream rejects HEAD; drain the body fully so the proxy can finish.
	resp, err := m.do(ctx, client, http.MethodHead, p.url)
	if err == nil && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		resp, err = m.do(ctx, client, http.MethodGet, p.url)
	}
	r := Result{LatencyMs: time.Since(start).Milliseconds(), CheckedAt: time.Now().Unix()}
	if err != nil {
		r.State, r.Error = StateDown, errText(err)
		return r
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	r.Code = resp.StatusCode
	if resp.StatusCode < 500 {
		r.State = StateUp
	} else {
		r.State = StateDown
	}
	return r
}

func (m *Monitor) do(ctx context.Context, client *http.Client, method, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CPM-HealthCheck/1.0")
	return client.Do(req)
}

// errText drops the method and URL that net/http puts in front of errors.
func errText(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "timeout"
		}
		err = ue.Err
	}
	return err.Error()
}
