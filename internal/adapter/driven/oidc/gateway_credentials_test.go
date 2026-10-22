package oidc

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

func jwtWithPayload(payload string) string {
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
}

func TestAudienceCredentialsRelayATokenOfTheAudience(t *testing.T) {
	for name, token := range map[string]string{
		"array":  jwtWithPayload(`{"aud":["xolo","chat"],"azp":"chat"}`),
		"string": jwtWithPayload(`{"aud":"xolo"}`),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := (AudienceCredentials{}).Token(context.Background(), token, "xolo"); err != nil || got != token {
				t.Fatalf("Token() = %q, %v", got, err)
			}
		})
	}
}

func TestAudienceCredentialsRefuseAnotherAudience(t *testing.T) {
	for name, token := range map[string]string{
		"chat only":      jwtWithPayload(`{"aud":"chat"}`),
		"no audience":    jwtWithPayload(`{"sub":"member"}`),
		"numeric":        jwtWithPayload(`{"aud":42}`),
		"opaque":         "opaque-access-token",
		"bad encoding":   "a.!!!.c",
		"payload not js": "a." + base64.RawURLEncoding.EncodeToString([]byte("xolo")) + ".c",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := (AudienceCredentials{}).Token(context.Background(), token, "xolo")
			if !errors.Is(err, chatdomain.ErrGatewayRejected) || got != "" {
				t.Fatalf("Token() = %q, %v, want ErrGatewayRejected", got, err)
			}
		})
	}
}
