package logs

import (
	"bufio"
	"errors"
	"log"
	"net"
	"sync"
	"time"
)

// Limits on open connections. Caddy keeps one or a few open for a long time and
// may be silent on them, so idle connections are not closed.
const (
	maxConns       = 256
	maxConnsPerIP  = 32
	acceptRetryGap = 100 * time.Millisecond
)

// Collector accepts Caddy's `output net` connections and feeds every JSON
// line into a Store.
type Collector struct {
	store *Store
	allow []*net.IPNet
	ln    net.Listener

	mu     sync.Mutex
	conns  map[net.Conn]string // remote IP
	perIP  map[string]int
	closed bool
	wg     sync.WaitGroup
}

// Listen opens the TCP listener. Only senders in allow are accepted, so an
// empty list accepts nobody.
func Listen(addr string, allow []*net.IPNet, store *Store) (*Collector, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return &Collector{store: store, allow: allow, ln: ln, conns: map[net.Conn]string{}, perIP: map[string]int{}}, nil
}

func (c *Collector) Addr() net.Addr { return c.ln.Addr() }

// Serve accepts connections until Close is called.
func (c *Collector) Serve() {
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Such as too many open files; that passes.
			log.Printf("logs: accept: %v", err)
			time.Sleep(acceptRetryGap)
			continue
		}
		if !c.allowed(conn.RemoteAddr()) {
			log.Printf("logs: connection from %s refused; add the address to CPM_LOG_ALLOW if this is your Caddy", conn.RemoteAddr())
			conn.Close()
			continue
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			conn.Close()
			return
		}
		ip := remoteIP(conn)
		if len(c.conns) >= maxConns || c.perIP[ip] >= maxConnsPerIP {
			c.mu.Unlock()
			conn.Close()
			continue
		}
		c.conns[conn] = ip
		c.perIP[ip]++
		c.wg.Add(1)
		c.mu.Unlock()
		go c.handle(conn)
	}
}

func remoteIP(conn net.Conn) string {
	host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
	if err != nil {
		return conn.RemoteAddr().String()
	}
	return host
}

func (c *Collector) allowed(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return false
	}
	for _, n := range c.allow {
		if n.Contains(tcp.IP) {
			return true
		}
	}
	return false
}

func (c *Collector) handle(conn net.Conn) {
	defer func() {
		c.mu.Lock()
		ip := c.conns[conn]
		delete(c.conns, conn)
		if c.perIP[ip]--; c.perIP[ip] <= 0 {
			delete(c.perIP, ip)
		}
		c.mu.Unlock()
		conn.Close()
		c.wg.Done()
	}()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	warned := false
	for sc.Scan() {
		if err := c.store.Add(sc.Bytes()); err != nil && !warned {
			log.Printf("logs: line from %s skipped: %v", conn.RemoteAddr(), err)
			warned = true
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Printf("logs: connection %s: %v", conn.RemoteAddr(), err)
	}
}

// Close stops accepting, closes open connections and waits for them to finish.
func (c *Collector) Close() error {
	err := c.ln.Close()
	c.mu.Lock()
	c.closed = true
	for conn := range c.conns {
		conn.Close()
	}
	c.mu.Unlock()
	c.wg.Wait()
	return err
}
