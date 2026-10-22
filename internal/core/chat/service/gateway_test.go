package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// fakeGateways serves one tenant gateway, or fails, and records the
// tenants asked. Set changes it between calls.
type fakeGateways struct {
	mu      sync.Mutex
	gateway domain.TenantGateway
	err     error
	asked   []string
}

func (f *fakeGateways) TenantGateway(_ context.Context, tenantID string) (domain.TenantGateway, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, tenantID)
	return f.gateway, f.err
}

func (f *fakeGateways) set(gateway domain.TenantGateway, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gateway, f.err = gateway, err
}

// recordingCatalog lists the test models and keeps the access it was given.
type recordingCatalog struct {
	mu     sync.Mutex
	access domain.GatewayAccess
}

func (c *recordingCatalog) ListModels(_ context.Context, access domain.GatewayAccess) ([]domain.Model, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.access = access
	return models, nil
}

type fakeQuotas struct {
	quota        domain.Quota
	err          error
	access       domain.GatewayAccess
	organization string
}

func (f *fakeQuotas) Quota(_ context.Context, access domain.GatewayAccess, organizationID string) (domain.Quota, error) {
	f.access, f.organization = access, organizationID
	return f.quota, f.err
}

// fakeCredentials turns a session token into "<token> for <audience>", and
// refuses the audience "other".
type fakeCredentials struct{}

func (fakeCredentials) Token(_ context.Context, sessionToken, audience string) (string, error) {
	if audience == "other" {
		return "", fmt.Errorf("%w: audience not granted", domain.ErrGatewayRejected)
	}
	return sessionToken + " for " + audience, nil
}

var activeGateway = domain.TenantGateway{Endpoint: "https://acme.xolo.example/api/v1", Audience: "xolo", Active: true}

func delegatedService(t *testing.T, gateways *fakeGateways, catalog *recordingCatalog, completer *fakeCompleter, quotas *fakeQuotas, logs *bytes.Buffer) *Service {
	t.Helper()
	options := Options{DefaultModel: "acme/large", MaxMessageBytes: 64, Gateways: gateways, Credentials: fakeCredentials{}, Logger: slog.New(slog.NewTextHandler(logs, nil))}
	if quotas != nil {
		options.Quotas = quotas
	}
	service := New(catalog, completer, newFakeStore(), options)
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service
}

func TestDelegatedModeReachesTheBoundEndpointWithTheMemberToken(t *testing.T) {
	gateways := &fakeGateways{gateway: activeGateway}
	catalog, completer := &recordingCatalog{}, &fakeCompleter{deltas: []string{"Bonjour"}}
	var logs bytes.Buffer
	service := delegatedService(t, gateways, catalog, completer, nil, &logs)
	want := domain.GatewayAccess{BaseURL: activeGateway.Endpoint, Token: "member-token for xolo"}

	if _, err := service.ModelChoice(context.Background(), "tenant", "member-token"); err != nil {
		t.Fatal(err)
	}
	if catalog.access != want {
		t.Fatalf("model list access = %+v, want %+v", catalog.access, want)
	}
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", "Bonjour", nil)
	if err != nil {
		t.Fatal(err)
	}
	if final, _ := follow(t, service, conversation.ID, reply.ID); final.Status != domain.StatusComplete {
		t.Fatalf("reply = %+v", final)
	}
	if completer.access != want {
		t.Fatalf("completion access = %+v, want %+v", completer.access, want)
	}
	if len(gateways.asked) == 0 || slices.ContainsFunc(gateways.asked, func(tenant string) bool { return tenant != owner.TenantID }) {
		t.Fatalf("asked the gateways of %q", gateways.asked)
	}
	if strings.Contains(logs.String(), "member-token") {
		t.Fatal("the member token reached the logs")
	}
}

func TestDelegatedModeFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		gateway domain.TenantGateway
		err     error
		token   string
		want    error
	}{
		"no gateway":            {err: domain.ErrGatewayNotConfigured, token: "member-token", want: domain.ErrGatewayNotConfigured},
		"suspended binding":     {gateway: domain.TenantGateway{Endpoint: "https://acme.xolo.example", Audience: "xolo"}, token: "member-token", want: domain.ErrGatewayNotConfigured},
		"session without token": {gateway: activeGateway, want: domain.ErrGatewayRejected},
		"audience not granted":  {gateway: domain.TenantGateway{Endpoint: "https://acme.xolo.example", Audience: "other", Active: true}, token: "member-token", want: domain.ErrGatewayRejected},
		"directory failure":     {err: errors.New("database down"), token: "member-token"},
	} {
		t.Run(name, func(t *testing.T) {
			service := delegatedService(t, &fakeGateways{gateway: tt.gateway, err: tt.err}, &recordingCatalog{}, &fakeCompleter{}, nil, &bytes.Buffer{})
			_, err := service.ModelChoice(context.Background(), "tenant", tt.token)
			if (tt.want == nil && err == nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("ModelChoice() error = %v, want %v", err, tt.want)
			}
			if tt.want != nil && !domain.IsGatewayFailure(err) {
				t.Fatalf("%v is not explained as a gateway failure", err)
			}
			if _, _, err := service.StartConversation(context.Background(), owner, tt.token, "acme/small", "Bonjour", nil); err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("StartConversation() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAReplyFailsWhenTheTenantGatewayIsGone(t *testing.T) {
	gateways := &fakeGateways{gateway: activeGateway}
	completer := &fakeCompleter{deltas: []string{"Bonjour"}}
	service := delegatedService(t, gateways, &recordingCatalog{}, completer, nil, &bytes.Buffer{})
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", "Bonjour", nil)
	if err != nil {
		t.Fatal(err)
	}
	if final, _ := follow(t, service, conversation.ID, reply.ID); final.Status != domain.StatusComplete {
		t.Fatalf("first reply = %+v", final)
	}

	gateways.set(domain.TenantGateway{}, domain.ErrGatewayNotConfigured)
	calls := func() int { _, _, n := completer.sent(); return n }()
	reply, err = service.RegenerateReply(context.Background(), owner, "member-token", conversation.ID, reply.ID)
	if err != nil {
		t.Fatal(err)
	}
	final, _ := follow(t, service, conversation.ID, reply.ID)
	if final.Status != domain.StatusFailed || final.Failure != domain.FailureUnavailable {
		t.Fatalf("reply = %+v, want failed as unavailable", final)
	}
	if _, _, n := completer.sent(); n != calls {
		t.Fatal("the reply reached a gateway the tenant no longer has")
	}
}

func TestQuotaReadsTheMemberBudgetOfTheOrganization(t *testing.T) {
	budget := int64(5_000_000)
	quotas := &fakeQuotas{quota: domain.Quota{Source: domain.QuotaPersonal, Currency: "EUR", Monthly: domain.QuotaPeriod{Budget: &budget, Spent: 1_000_000}}}
	service := delegatedService(t, &fakeGateways{gateway: activeGateway}, &recordingCatalog{}, &fakeCompleter{}, quotas, &bytes.Buffer{})
	quota, err := service.Quota(context.Background(), owner, "member-token")
	if err != nil {
		t.Fatal(err)
	}
	if quota.Source != domain.QuotaPersonal || quotas.organization != owner.OrganizationID || quotas.access != (domain.GatewayAccess{BaseURL: activeGateway.Endpoint, Token: "member-token for xolo"}) {
		t.Fatalf("quota = %+v, asked %q with %+v", quota, quotas.organization, quotas.access)
	}
	if remaining, ok := quota.Monthly.Remaining(); !ok || remaining != 4_000_000 {
		t.Fatalf("remaining = %d, %v", remaining, ok)
	}
}

func TestQuotaFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		gateways *fakeGateways
		quotas   *fakeQuotas
		token    string
		want     error
	}{
		"application token":     {nil, &fakeQuotas{}, "member-token", domain.ErrQuotaUnavailable},
		"no quota reader":       {&fakeGateways{gateway: activeGateway}, nil, "member-token", domain.ErrQuotaUnavailable},
		"no gateway":            {&fakeGateways{err: domain.ErrGatewayNotConfigured}, &fakeQuotas{}, "member-token", domain.ErrGatewayNotConfigured},
		"session without token": {&fakeGateways{gateway: activeGateway}, &fakeQuotas{}, "", domain.ErrGatewayRejected},
		"gateway failure":       {&fakeGateways{gateway: activeGateway}, &fakeQuotas{err: domain.ErrGatewayUnavailable}, "member-token", domain.ErrGatewayUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			options := Options{Credentials: fakeCredentials{}}
			if tt.gateways != nil {
				options.Gateways = tt.gateways
			}
			if tt.quotas != nil {
				options.Quotas = tt.quotas
			}
			service := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), options)
			if _, err := service.Quota(context.Background(), owner, tt.token); !errors.Is(err, tt.want) {
				t.Fatalf("Quota() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestQuotaPeriodRemainingIsNeverNegative(t *testing.T) {
	budget := int64(100)
	if remaining, ok := (domain.QuotaPeriod{Budget: &budget, Spent: 250}).Remaining(); !ok || remaining != 0 {
		t.Fatalf("remaining = %d, %v", remaining, ok)
	}
	if _, ok := (domain.QuotaPeriod{Spent: 250}).Remaining(); ok {
		t.Fatal("an unlimited period has a remainder")
	}
}
