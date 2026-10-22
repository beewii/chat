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

func gatewayTokenClaims(expiresAt time.Time) domain.Claims {
	claims := validClaims()
	claims.GatewayToken = domain.GatewayToken{Raw: "raw-access-token", ExpiresAt: expiresAt}
	return claims
}

func signIn(t *testing.T, f *fixture) (domain.SessionHandoff, error) {
	t.Helper()
	f.users.byEmail = domain.User{ID: testUser, TenantID: testTenant, Email: "ada@example.com", DisplayName: "Ada"}
	f.users.emailErr = nil
	state, oidcBinding, _ := startAndContinue(t, f)
	return f.service.CompleteProviderSignIn(context.Background(), domain.ProviderCallback{ProviderID: "oidc", State: state, BrowserBinding: oidcBinding, Code: "code"})
}

func TestSignInKeepsTheGatewayTokenOnlyWhenAsked(t *testing.T) {
	expiry := testNow.Add(time.Hour)
	f := newFixture(t, gatewayTokenClaims(expiry))
	if _, err := signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if f.handoffs.gatewayToken != (domain.GatewayToken{}) {
		t.Fatal("the access token was kept outside delegated mode")
	}

	f = newFixture(t, gatewayTokenClaims(expiry))
	f.service.keepGatewayTokens = true
	if _, err := signIn(t, f); err != nil {
		t.Fatal(err)
	}
	if f.handoffs.gatewayToken != (domain.GatewayToken{Raw: "raw-access-token", ExpiresAt: expiry}) {
		t.Fatalf("handoff gateway token = %+v", f.handoffs.gatewayToken)
	}
}

func TestSignInRefusesAnUnusableGatewayTokenWhenKeepingIt(t *testing.T) {
	for name, claims := range map[string]domain.Claims{
		"missing":                     validClaims(),
		"expired":                     gatewayTokenClaims(testNow),
		"expiring before the handoff": gatewayTokenClaims(testNow.Add(30 * time.Second)),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, claims)
			f.service.keepGatewayTokens = true
			var logs bytes.Buffer
			f.service.logger = slog.New(slog.NewTextHandler(&logs, nil))
			if _, err := signIn(t, f); !errors.Is(err, ErrUnusableClaims) {
				t.Fatalf("CompleteProviderSignIn() error = %v, want %v", err, ErrUnusableClaims)
			}
			if f.handoffs.tokenHash != nil {
				t.Fatal("a handoff was created")
			}
			if strings.Contains(logs.String(), "raw-access-token") {
				t.Fatal("the access token reached the logs")
			}
		})
	}
}

func TestGatewayTokenNeverReachesLogs(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	logger.Info("identity", "identity", domain.Identity{ID: testUser, GatewayToken: "raw-access-token"}, "token", domain.GatewayToken{Raw: "raw-access-token", ExpiresAt: testNow})
	if strings.Contains(logs.String(), "raw-access-token") || !strings.Contains(logs.String(), testUser) {
		t.Fatalf("logs = %s", logs.String())
	}
}
