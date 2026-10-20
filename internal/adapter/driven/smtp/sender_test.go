package smtp

import (
	"context"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"

	"github.com/beewii/chat/internal/core/accessmail/domain"
)

func TestSenderRejectsHeaderInjectionBeforeConnecting(t *testing.T) {
	valid := domain.Message{ID: "message", Recipient: "owner@example.com", TenantName: "Tenant"}
	for name, mutate := range map[string]func(*Config, *domain.Message){
		"recipient":   func(_ *Config, m *domain.Message) { m.Recipient += "\r\nBcc:x@example.com" },
		"tenant name": func(_ *Config, m *domain.Message) { m.TenantName += "\nBcc:x@example.com" },
		"message ID":  func(_ *Config, m *domain.Message) { m.ID += "\r\nBcc:x@example.com" },
		"from":        func(c *Config, _ *domain.Message) { c.From += "\r\nBcc:x@example.com" },
		"brand name":  func(c *Config, _ *domain.Message) { c.BrandName = "Chat\r\nBcc:x@example.com" },
	} {
		t.Run(name, func(t *testing.T) {
			config, message := Config{Address: "invalid:1", From: "no-reply@example.com", BaseURL: "https://app.example.com", BrandName: "Chat"}, valid
			mutate(&config, &message)
			err := New(config).SendAccess(context.Background(), message)
			if err == nil || !strings.Contains(err.Error(), "invalid SMTP message fields") {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

// The longest valid names, in a script that needs three UTF-8 bytes per
// character, would make a 1190-character subject line if it were not folded.
// Each encoded word then sits on its own line, which keeps every line far
// below the 998-character limit of RFC 5322.
func TestLongSubjectIsFoldedUnderTheLineLimit(t *testing.T) {
	tenant, brand := strings.Repeat("漢", 66), strings.Repeat("字", 40)
	sender := New(Config{From: "no-reply@example.com", BaseURL: "https://app.example.com", BrandName: brand})
	body, err := sender.compose(domain.Message{ID: "m1", Recipient: "owner@example.com", TenantName: tenant})
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(body, "\r\n\r\n")
	for _, line := range strings.Split(header, "\r\n") {
		if len(line) > 90 {
			t.Errorf("header line of %d characters: %q", len(line), line)
		}
	}
	msg, err := mail.ReadMessage(strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Votre accès à "+tenant+" sur "+brand {
		t.Fatalf("subject = %q, %v", subject, err)
	}
	from, err := msg.Header.AddressList("From")
	if err != nil || from[0].Name != brand || from[0].Address != "no-reply@example.com" {
		t.Fatalf("from = %v, %v", from, err)
	}
}

func TestAccessMessageIsFrenchBrandedAndEncoded(t *testing.T) {
	sender := New(Config{From: "no-reply@example.com", BaseURL: "https://app.example.com/", BrandName: "Aparté"})
	body, err := sender.compose(domain.Message{ID: "m1", Recipient: "owner@example.com", TenantName: "Équipe Nord"})
	if err != nil {
		t.Fatal(err)
	}
	header, text, ok := strings.Cut(body, "\r\n\r\n")
	if !ok {
		t.Fatal("no header separator")
	}
	msg, err := mail.ReadMessage(strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	from, err := msg.Header.AddressList("From")
	if err != nil || from[0].Name != "Aparté" || from[0].Address != "no-reply@example.com" {
		t.Fatalf("from = %v, %v", from, err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Votre accès à Équipe Nord sur Aparté" {
		t.Fatalf("subject = %q, %v", subject, err)
	}
	for _, r := range header {
		if r > 127 {
			t.Fatalf("header carries raw non-ASCII text: %q", header)
		}
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(text)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Votre accès à Équipe Nord sur Aparté est prêt.", "https://app.example.com/sign-in", "Message-ID: <m1@app.example.com>", "Content-Transfer-Encoding: quoted-printable"} {
		if !strings.Contains(string(decoded), want) && !strings.Contains(header, want) {
			t.Errorf("message lacks %q", want)
		}
	}
}
