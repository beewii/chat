package smtp

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	netsmtp "net/smtp"
	"net/url"
	"strings"
	"time"

	"golang.org/x/text/message"

	"github.com/beewii/chat/internal/core/accessmail/domain"
	"github.com/beewii/chat/internal/core/accessmail/port/driven"
)

type Config struct {
	Address, From, Username, Password, BaseURL string
	// BrandName names the product in the sender and the message.
	BrandName string
	// Printer formats the subject and body in the deployment's default
	// language. It is required: New panics without it.
	Printer  *message.Printer
	StartTLS bool
	Timeout  time.Duration
}
type Sender struct{ config Config }

var _ driven.Sender = (*Sender)(nil)

func New(config Config) *Sender {
	if config.Printer == nil {
		panic("smtp: Config.Printer is required")
	}
	if config.Timeout <= 0 {
		config.Timeout = 15 * time.Second
	}
	return &Sender{config: config}
}

func (s *Sender) SendAccess(ctx context.Context, message domain.Message) error {
	for _, field := range []string{s.config.From, s.config.BrandName, message.ID, message.Recipient, message.TenantName} {
		if strings.ContainsAny(field, "\r\n") {
			return errors.New("invalid SMTP message fields")
		}
	}
	body, err := s.compose(message)
	if err != nil {
		return err
	}
	dialer := net.Dialer{Timeout: s.config.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", s.config.Address)
	if err != nil {
		return fmt.Errorf("connect SMTP: %w", err)
	}
	defer conn.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(s.config.Timeout))
	host, _, err := net.SplitHostPort(s.config.Address)
	if err != nil {
		return fmt.Errorf("parse SMTP address: %w", err)
	}
	client, err := netsmtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("open SMTP client: %w", err)
	}
	defer client.Close()
	if s.config.StartTLS {
		if err := client.StartTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}); err != nil {
			return fmt.Errorf("start SMTP TLS: %w", err)
		}
	}
	if s.config.Username != "" {
		if err := client.Auth(netsmtp.PlainAuth("", s.config.Username, s.config.Password, host)); err != nil {
			return fmt.Errorf("authenticate SMTP: %w", err)
		}
	}
	if err := client.Mail(s.config.From); err != nil {
		return fmt.Errorf("set SMTP sender: %w", err)
	}
	if err := client.Rcpt(message.Recipient); err != nil {
		return fmt.Errorf("set SMTP recipient: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("open SMTP body: %w", err)
	}
	bw := bufio.NewWriter(w)
	if _, err := bw.WriteString(body); err != nil {
		_ = w.Close()
		return fmt.Errorf("write SMTP body: %w", err)
	}
	if err := bw.Flush(); err != nil {
		_ = w.Close()
		return fmt.Errorf("flush SMTP body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("close SMTP body: %w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("quit SMTP: %w", err)
	}
	return nil
}

// compose writes the access message in the printer's language. Headers that may carry
// non-ASCII text (sender name, subject) are RFC 2047 encoded and the body is
// quoted-printable, so no SMTP server has to accept 8-bit data.
func (s *Sender) compose(message domain.Message) (string, error) {
	base, _ := url.Parse(s.config.BaseURL)
	link := strings.TrimSuffix(s.config.BaseURL, "/") + "/sign-in"
	messageIDHost := base.Hostname()
	if messageIDHost == "" {
		messageIDHost = "localhost"
	}
	from := foldEncodedWords((&mail.Address{Name: s.config.BrandName, Address: s.config.From}).String())
	subject := foldEncodedWords(mime.QEncoding.Encode("utf-8", s.config.Printer.Sprintf("email.access.subject", message.TenantName, s.config.BrandName)))
	text := s.config.Printer.Sprintf("email.access.greeting") + "\r\n\r\n" + s.config.Printer.Sprintf("email.access.body", message.TenantName, s.config.BrandName) + "\r\n" + link + "\r\n"
	var body strings.Builder
	fmt.Fprintf(&body, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", from, message.Recipient, subject, message.ID, messageIDHost)
	encoder := quotedprintable.NewWriter(&body)
	if _, err := encoder.Write([]byte(text)); err != nil {
		return "", fmt.Errorf("encode SMTP body: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("encode SMTP body: %w", err)
	}
	return body.String(), nil
}

// foldEncodedWords puts each RFC 2047 encoded word of a header value on its
// own line. The encoder splits long text into words of at most 75 characters
// but keeps them on one line, which a long multibyte tenant name pushes past
// the 998 characters RFC 5322 allows. Encoded words hold no space, so the
// space between two of them is a safe folding point.
func foldEncodedWords(value string) string {
	return strings.ReplaceAll(value, "?= =?", "?=\r\n =?")
}
