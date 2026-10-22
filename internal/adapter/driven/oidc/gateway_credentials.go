package oidc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	chatdriven "github.com/beewii/chat/internal/core/chat/port/driven"
)

// AudienceCredentials relays the session's access token to a gateway whose
// audience the token already carries: the provider issued it for the chat and
// its trusted peers at sign-in, through the scope configured for that peer.
// The audience is read without verifying the signature, which the gateway
// does; it only spares a call bound to fail.
type AudienceCredentials struct{}

var _ chatdriven.GatewayCredentials = AudienceCredentials{}

func (AudienceCredentials) Token(_ context.Context, sessionToken, audience string) (string, error) {
	audiences, err := tokenAudiences(sessionToken)
	if err != nil {
		return "", fmt.Errorf("%w: %w", chatdomain.ErrGatewayRejected, err)
	}
	if !slices.Contains(audiences, audience) {
		return "", fmt.Errorf("%w: session token not issued for the gateway audience", chatdomain.ErrGatewayRejected)
	}
	return sessionToken, nil
}

// tokenAudiences reads the aud claim of a JWT, a string or an array.
func tokenAudiences(token string) ([]string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("session token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode session token payload: %w", err)
	}
	var claims struct {
		Audience json.RawMessage `json:"aud"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("read session token payload: %w", err)
	}
	var one string
	if json.Unmarshal(claims.Audience, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(claims.Audience, &many); err != nil {
		return nil, fmt.Errorf("read session token audience: %w", err)
	}
	return many, nil
}
