package logs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	defaultRingSize = 5000
	defaultMaxFile  = 10 << 20
	maxLine         = 1 << 20
)

// Store keeps the most recent entries per source in memory and every raw
// line in a rotating file per source.
type Store struct {
	dir      string
	ringSize int
	maxFile  int64
	Hub      *Hub
	// Known reports whether a source that has no log yet exists; lines of
	// other sources are refused, so a sender cannot fill the disk with made-up
	// hosts. Nil accepts every source. Set it before Add is used.
	Known func(source string) bool

	mu    sync.Mutex
	seq   uint64
	rings map[string]*ring
	files map[string]*logFile
}

type logFile struct {
	f    *os.File
	size int64
}

// Open loads the existing log files in dir, creating the directory if needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{
		dir:      dir,
		ringSize: defaultRingSize,
		maxFile:  defaultMaxFile,
		Hub:      NewHub(),
		rings:    map[string]*ring{},
		files:    map[string]*logFile{},
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.log"))
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		source := strings.TrimSuffix(filepath.Base(p), ".log")
		if !ValidSource(source) {
			continue
		}
		for _, f := range []string{p + ".1", p} {
			_ = readLines(f, func(line []byte) {
				if e, err := Parse(line); err == nil {
					s.seq++
					e.Seq = s.seq
					e.Source = source
					s.ring(source).add(e)
				}
			})
		}
	}
	return s, nil
}

func (s *Store) path(source string) string { return filepath.Join(s.dir, source+".log") }

func (s *Store) ring(source string) *ring {
	r, ok := s.rings[source]
	if !ok {
		r = newRing(s.ringSize)
		s.rings[source] = r
	}
	return r
}

// Add stores one raw JSON line from Caddy and publishes it to live viewers.
func (s *Store) Add(line []byte) error {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	e, err := Parse(line)
	if err != nil {
		return err
	}
	if e.Source != SourceSystem && s.Known != nil {
		s.mu.Lock()
		_, seen := s.rings[e.Source]
		s.mu.Unlock()
		if !seen && !s.Known(e.Source) {
			return fmt.Errorf("unknown source %s", e.Source)
		}
	}
	s.mu.Lock()
	s.seq++
	e.Seq = s.seq
	s.ring(e.Source).add(e)
	err = s.write(e.Source, line)
	s.mu.Unlock()
	s.Hub.Publish(e)
	return err
}

func (s *Store) write(source string, line []byte) error {
	lf := s.files[source]
	if lf != nil && lf.size+int64(len(line))+1 > s.maxFile {
		lf.f.Close()
		delete(s.files, source)
		lf = nil
		p := s.path(source)
		_ = os.Remove(p + ".1")
		if err := os.Rename(p, p+".1"); err != nil {
			return err
		}
	}
	if lf == nil {
		f, err := os.OpenFile(s.path(source), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		lf = &logFile{f: f, size: st.Size()}
		s.files[source] = lf
	}
	buf := make([]byte, 0, len(line)+1)
	n, err := lf.f.Write(append(append(buf, line...), '\n'))
	lf.size += int64(n)
	return err
}

// Query returns the newest `limit` entries of a source that match f, oldest first.
func (s *Store) Query(source string, f Filter, limit int) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rings[source]
	if !ok {
		return []Entry{}
	}
	return r.newest(f, limit)
}

// Size is the number of bytes stored on disk for a source.
func (s *Store) Size(source string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, p := range []string{s.path(source) + ".1", s.path(source)} {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}

// Export writes every stored line of a source that matches f as text.
func (s *Store) Export(w io.Writer, source string, f Filter) error {
	s.mu.Lock()
	if lf := s.files[source]; lf != nil {
		_ = lf.f.Sync()
	}
	s.mu.Unlock()
	bw := bufio.NewWriter(w)
	for _, p := range []string{s.path(source) + ".1", s.path(source)} {
		err := readLines(p, func(line []byte) {
			if e, err := Parse(line); err == nil && f.Match(e) {
				bw.WriteString(e.Text)
				bw.WriteByte('\n')
			}
		})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return bw.Flush()
}

// Close closes the open log files and ends all live subscriptions.
func (s *Store) Close() {
	s.Hub.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, lf := range s.files {
		lf.f.Close()
		delete(s.files, k)
	}
}

func readLines(path string, fn func([]byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		fn(sc.Bytes())
	}
	return sc.Err()
}

type ring struct {
	buf   []Entry
	start int
	n     int
}

func newRing(size int) *ring { return &ring{buf: make([]Entry, size)} }

func (r *ring) add(e Entry) {
	if r.n < len(r.buf) {
		r.buf[(r.start+r.n)%len(r.buf)] = e
		r.n++
		return
	}
	r.buf[r.start] = e
	r.start = (r.start + 1) % len(r.buf)
}

func (r *ring) newest(f Filter, limit int) []Entry {
	out := []Entry{}
	for i := r.n - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		if e := r.buf[(r.start+i)%len(r.buf)]; f.Match(e) {
			out = append(out, e)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
