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
	sender := New(Config{Address: "invalid:1", From: "no-reply@example.com", BaseURL: "https://app.example.com"})
	err := sender.SendAccess(context.Background(), domain.Message{ID: "message", Recipient: "owner@example.com\r\nBcc:x@example.com", TenantName: "Tenant"})
	if err == nil || !strings.Contains(err.Error(), "invalid SMTP message fields") {
		t.Fatalf("error=%v", err)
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
