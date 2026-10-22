package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/auth/domain"
)

func idTokenClaims(expiresAt time.Time) domain.Claims {
	claims := validClaims()
	claims.IDToken = domain.IDToken{Raw: "raw-id-token", ExpiresAt: expiresAt}
	return claims
}

func signIn(t *testing.T, f *fixture) (domain.SessionHandoff, error) {
	t.Helper()
	f.users.byEmail = domain.User{ID: testUser, TenantID: testTenant, Email: "ada@example.com", DisplayName: "Ada"}
	f.users.emailErr = nil
	state, oidcBinding, _ := startAndContinue(t, f)
	return f.service.CompleteProviderSignIn(context.Background(), domain.ProviderCallback{ProviderID: "oidc", State: state, BrowserBinding: oidcBinding, Code: "code"})
}

func TestSignInKeepsTheIDTokenOnlyWhenAsked(t *testing.T) {
	expiry := testNow.Add(time.Hour)
	f := newFixture(t, idTokenClaims(expiry))
	if _, err := signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if f.handoffs.idToken != (domain.IDToken{}) {
		t.Fatal("the ID token was kept outside id_token mode")
	}

	f = newFixture(t, idTokenClaims(expiry))
	f.service.keepIDTokens = true
	if _, err := signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if f.handoffs.idToken != (domain.IDToken{Raw: "raw-id-token", ExpiresAt: expiry}) {
		t.Fatalf("handoff ID token = %+v", f.handoffs.idToken)
	}
}

func TestSignInRefusesAnUnusableIDTokenWhenKeepingIt(t *testing.T) {
	for name, claims := range map[string]domain.Claims{
		"missing":                     validClaims(),
		"expired":                     idTokenClaims(testNow),
		"expiring before the handoff": idTokenClaims(testNow.Add(30 * time.Second)),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, claims)
			f.service.keepIDTokens = true
			var logs bytes.Buffer
			f.service.logger = slog.New(slog.NewTextHandler(&logs, nil))
			if _, err := signIn(t, f); !errors.Is(err, ErrUnusableClaims) {
				t.Fatalf("CompleteProviderSignIn() error = %v, want %v", err, ErrUnusableClaims)
			}
			if f.handoffs.tokenHash != nil {
				t.Fatal("a handoff was created")
			}
			if strings.Contains(logs.String(), "raw-id-token") {
				t.Fatal("the ID token reached the logs")
			}
		})
	}
}

func TestIDTokenNeverReachesLogs(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	logger.Info("identity", "identity", domain.Identity{ID: testUser, GatewayToken: "raw-id-token"}, "token", domain.IDToken{Raw: "raw-id-token", ExpiresAt: testNow})
	if strings.Contains(logs.String(), "raw-id-token") || !strings.Contains(logs.String(), testUser) {
		t.Fatalf("logs = %s", logs.String())
	}
}
