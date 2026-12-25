package web

import (
	"errors"
	"io"
	"net/http"
	"time"
)

const (
	// publicBodyMax and publicBodyTime limit what a visitor who is not logged
	// in to CPM can send: only small forms, such as a login.
	publicBodyMax  = 1 << 20
	publicBodyTime = 30 * time.Second
	// bodyIdleTime is how long an upload of an administrator may stall.
	bodyIdleTime = time.Minute
)

// limitBody keeps slow or endless request bodies from tying up connections or
// filling the disk. The size of uploads is limited by their own handlers.
func limitBody(loggedIn func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			body := &timedBody{ReadCloser: r.Body, rc: http.NewResponseController(w)}
			if loggedIn(r) {
				body.idle = bodyIdleTime
				r.Body = body
			} else {
				_ = body.rc.SetReadDeadline(time.Now().Add(publicBodyTime))
				r.Body = http.MaxBytesReader(w, body, publicBodyMax)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// timedBody lifts the read deadline once the body is complete, because the
// server keeps reading to notice that the client left. With idle set every
// read gets a new deadline.
type timedBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	idle time.Duration
}

func (b *timedBody) Read(p []byte) (int, error) {
	if b.idle > 0 {
		_ = b.rc.SetReadDeadline(time.Now().Add(b.idle))
	}
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}
