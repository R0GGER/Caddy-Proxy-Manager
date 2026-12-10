// Package mail sends plain text mail over SMTP, with or without
// authentication, so both a mail provider and a local relay work.
package mail

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"cpm/internal/models"
)

// Timeout limits the whole conversation with the SMTP server.
var Timeout = 15 * time.Second

// Config is the SMTP server and the sender.
type Config struct {
	Host string
	// Port 0 means the usual port of Security.
	Port int
	// Security is one of models.MailSecurities; empty means STARTTLS.
	Security string
	// Without Username no authentication is sent.
	Username string
	Password string
	From     string
	FromName string
}

// ConfigFrom returns the mail config of the settings.
func ConfigFrom(st models.Settings) Config {
	return Config{
		Host: st.MailHost, Port: st.MailPort, Security: st.MailSecurity,
		Username: st.MailUsername, Password: st.MailPassword,
		From: st.MailFrom, FromName: st.MailFromName,
	}
}

// Sender sends one message; Send is the real one, tests swap in a fake.
type Sender func(cfg Config, to, subject, body string) error

// ErrNotConfigured means no SMTP server or sender address is set.
var ErrNotConfigured = errors.New("mail: no SMTP server or sender address set")

func (c Config) port() int {
	if c.Port > 0 {
		return c.Port
	}
	switch c.Security {
	case models.MailSecurityTLS:
		return 465
	case models.MailSecurityNone:
		return 25
	default:
		return 587
	}
}

// Send delivers a plain text message to one recipient.
func Send(cfg Config, to, subject, body string) error {
	if cfg.Host == "" || cfg.From == "" {
		return ErrNotConfigured
	}
	msg, err := Message(cfg, to, subject, body, time.Now())
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.port()))
	dialer := &net.Dialer{Timeout: Timeout}
	var conn net.Conn
	if cfg.Security == models.MailSecurityTLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: cfg.Host})
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(Timeout))
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if cfg.Security == "" || cfg.Security == models.MailSecurityStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mail: the server does not offer STARTTLS")
		}
		if err := c.StartTLS(&tls.Config{ServerName: cfg.Host}); err != nil {
			return err
		}
	}
	if cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(cfg.From); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// Message builds the headers and the quoted-printable body of a message.
func Message(cfg Config, to, subject, body string, at time.Time) ([]byte, error) {
	for _, v := range []string{to, cfg.From, cfg.FromName, subject} {
		if strings.ContainsAny(v, "\r\n") {
			return nil, errors.New("mail: line break in a header")
		}
	}
	from := (&mail.Address{Name: cfg.FromName, Address: cfg.From}).String()
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := cfg.From[strings.LastIndex(cfg.From, "@")+1:]

	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", (&mail.Address{Address: to}).String())
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", at.Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", hex.EncodeToString(id), domain)
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	if _, err := qp.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
