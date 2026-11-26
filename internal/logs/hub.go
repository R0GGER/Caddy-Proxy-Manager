package logs

import "sync"

// Hub fans new entries out to live viewers. A viewer that cannot keep up
// misses entries instead of stalling the collector.
type Hub struct {
	mu     sync.Mutex
	subs   map[chan Entry]struct{}
	closed bool
}

func NewHub() *Hub { return &Hub{subs: map[chan Entry]struct{}{}} }

// Subscribe returns a channel with new entries. It is closed by Unsubscribe
// or when the hub shuts down.
func (h *Hub) Subscribe() chan Entry {
	ch := make(chan Entry, 256)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(ch)
		return ch
	}
	h.subs[ch] = struct{}{}
	return ch
}

func (h *Hub) Unsubscribe(ch chan Entry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

func (h *Hub) Publish(e Entry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Close ends every subscription, so streaming handlers return on shutdown.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
}
