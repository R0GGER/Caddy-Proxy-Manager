package mail

import (
	"bufio"
	"encoding/base64"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cpm/internal/models"
)

// fakeSMTP is a minimal SMTP server without TLS that records one session.
type fakeSMTP struct {
	ln       net.Listener
	mu       sync.Mutex
	commands []string
	auth     string
	data     string
	// needAuth rejects MAIL FROM before a successful AUTH.
	needAuth bool
}

func startFake(t *testing.T, needAuth bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, needAuth: needAuth}
	go f.serve()
	t.Cleanup(func() { ln.Close() })
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve() {
	conn, err := f.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	reply := func(s string) { conn.Write([]byte(s + "\r\n")) }
	reply("220 fake ESMTP")
	authed := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		f.mu.Lock()
		f.commands = append(f.commands, line)
		f.mu.Unlock()
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch cmd {
		case "EHLO", "HELO":
			reply("250-fake")
			reply("250 AUTH PLAIN")
		case "AUTH":
			f.mu.Lock()
			parts := strings.Fields(line)
			if len(parts) == 3 {
				b, _ := base64.StdEncoding.DecodeString(parts[2])
				f.auth = string(b)
			}
			f.mu.Unlock()
			authed = true
			reply("235 ok")
		case "MAIL":
			if f.needAuth && !authed {
				reply("530 authentication required")
				continue
			}
			reply("250 ok")
		case "RCPT":
			reply("250 ok")
		case "DATA":
			reply("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.data = b.String()
			f.mu.Unlock()
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("502 unknown")
		}
	}
}

func TestSendRelayWithoutAuth(t *testing.T) {
	f := startFake(t, false)
	cfg := Config{Host: "127.0.0.1", Port: f.port(), Security: models.MailSecurityNone, From: "cpm@example.com", FromName: "CPM"}
	if err := Send(cfg, "bob@example.com", "Welkom – CPM", "Hallo Bob,\nregel twee"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.commands {
		if strings.HasPrefix(strings.ToUpper(c), "AUTH") {
			t.Fatalf("AUTH sent without a username: %q", c)
		}
	}
	if !strings.Contains(f.data, "To: <bob@example.com>") || !strings.Contains(f.data, `From: "CPM" <cpm@example.com>`) ||
		!strings.Contains(f.data, "Subject: =?utf-8?q?") || !strings.Contains(f.data, "Hallo Bob,\r\nregel twee") {
		t.Fatalf("message:\n%s", f.data)
	}
}

func TestSendWithAuth(t *testing.T) {
	f := startFake(t, true)
	cfg := Config{Host: "127.0.0.1", Port: f.port(), Security: models.MailSecurityNone, Username: "user", Password: "secret", From: "cpm@example.com"}
	if err := Send(cfg, "bob@example.com", "Test", "body"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.auth != "\x00user\x00secret" {
		t.Fatalf("auth: %q", f.auth)
	}
}

func TestSendRequiresStartTLS(t *testing.T) {
	f := startFake(t, false)
	cfg := Config{Host: "127.0.0.1", Port: f.port(), From: "cpm@example.com"}
	if err := Send(cfg, "bob@example.com", "Test", "body"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("want STARTTLS error, got %v", err)
	}
}

func TestSendNotConfigured(t *testing.T) {
	if err := Send(Config{}, "bob@example.com", "x", "y"); err != ErrNotConfigured {
		t.Fatalf("got %v", err)
	}
}

func TestMessageRejectsHeaderInjection(t *testing.T) {
	if _, err := Message(Config{From: "a@b.nl"}, "x@y.nl", "hi\r\nBcc: z@y.nl", "", time.Now()); err == nil {
		t.Fatal("line break in subject accepted")
	}
}

func TestDefaultPorts(t *testing.T) {
	for sec, want := range map[string]int{"": 587, models.MailSecurityStartTLS: 587, models.MailSecurityTLS: 465, models.MailSecurityNone: 25} {
		if got := (Config{Security: sec}).port(); got != want {
			t.Errorf("%q: port %d, want %d", sec, got, want)
		}
	}
	if got := (Config{Port: 2525}).port(); got != 2525 {
		t.Errorf("explicit port: %s", strconv.Itoa(got))
	}
}
