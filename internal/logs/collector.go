package logs

import (
	"bufio"
	"errors"
	"log"
	"net"
	"sync"
)

// Collector accepts Caddy's `output net` connections and feeds every JSON
// line into a Store.
type Collector struct {
	store *Store
	allow []*net.IPNet
	ln    net.Listener

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

// Listen opens the TCP listener. An empty allow list accepts every sender.
func Listen(addr string, allow []*net.IPNet, store *Store) (*Collector, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return &Collector{store: store, allow: allow, ln: ln, conns: map[net.Conn]struct{}{}}, nil
}

func (c *Collector) Addr() net.Addr { return c.ln.Addr() }

// Serve accepts connections until Close is called.
func (c *Collector) Serve() {
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				log.Printf("logs: accept: %v", err)
			}
			return
		}
		if !c.allowed(conn.RemoteAddr()) {
			log.Printf("logs: verbinding van %s geweigerd (CPM_LOG_ALLOW)", conn.RemoteAddr())
			conn.Close()
			continue
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			conn.Close()
			return
		}
		c.conns[conn] = struct{}{}
		c.wg.Add(1)
		c.mu.Unlock()
		go c.handle(conn)
	}
}

func (c *Collector) allowed(addr net.Addr) bool {
	if len(c.allow) == 0 {
		return true
	}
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
		delete(c.conns, conn)
		c.mu.Unlock()
		conn.Close()
		c.wg.Done()
	}()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	warned := false
	for sc.Scan() {
		if err := c.store.Add(sc.Bytes()); err != nil && !warned {
			log.Printf("logs: regel van %s overgeslagen: %v", conn.RemoteAddr(), err)
			warned = true
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Printf("logs: verbinding %s: %v", conn.RemoteAddr(), err)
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
