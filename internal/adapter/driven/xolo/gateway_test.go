package xolo

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// dialedHost is the address the request reached: a tenant access calls its
// endpoint as is, with no Host override.
func dialedHost(r *http.Request) string {
	return r.Context().Value(http.LocalAddrContextKey).(net.Addr).String()
}

func TestTenantAccessTargetsTheBindingEndpoint(t *testing.T) {
	var requests []string
	tenant := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.Host != dialedHost(r) || r.Header.Get("Authorization") != "Bearer member-token" {
			t.Errorf("Host = %q, Authorization = %q", r.Host, r.Header.Get("Authorization"))
		}
		if r.URL.Path == "/tenant/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"acme/small","name":"small"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Bonjour\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer tenant.Close()
	application := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a tenant access reached the application gateway")
	}))
	defer application.Close()

	client := New(application.URL, testToken, tenant.Client(), time.Second)
	access := domain.GatewayAccess{BaseURL: tenant.URL + "/tenant/v1/", Token: "member-token"}
	if models, err := client.ListModels(context.Background(), access); err != nil || len(models) != 1 {
		t.Fatalf("ListModels() = %+v, %v", models, err)
	}
	var reply strings.Builder
	if _, err := client.Stream(context.Background(), access, "acme/small", []domain.Turn{{Role: domain.RoleUser, Content: "Bonjour"}}, func(delta string) error {
		reply.WriteString(delta)
		return nil
	}); err != nil || reply.String() != "Bonjour" {
		t.Fatalf("Stream() = %q, %v", reply.String(), err)
	}
	if len(requests) != 2 || requests[1] != "POST /tenant/v1/chat/completions" {
		t.Fatalf("requests = %q", requests)
	}
}

func TestQuotaReadsTheMemberBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/quota" || r.URL.Query().Get("organization") != "org 1" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		if r.Host != dialedHost(r) || r.Header.Get("Authorization") != "Bearer member-token" {
			t.Errorf("Host = %q, Authorization = %q", r.Host, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"source":"shared","currency":"EUR","periods":{
			"daily":{"budget":2000000,"spent":500000,"resets_at":"2026-10-23T00:00:00Z"},
			"monthly":{"budget":null,"spent":1500000,"resets_at":"2026-11-01T00:00:00Z"},
			"yearly":{"spent":1500000,"resets_at":"2027-01-01T00:00:00Z"}}}`))
	}))
	defer server.Close()

	quota, err := New("https://unused.example", testToken, server.Client(), time.Second).Quota(context.Background(), domain.GatewayAccess{BaseURL: server.URL + "/api/v1", Token: "member-token"}, "org 1")
	if err != nil {
		t.Fatalf("Quota() error = %v", err)
	}
	if quota.Source != domain.QuotaShared || quota.Currency != "EUR" || quota.Daily.Budget == nil || *quota.Daily.Budget != 2_000_000 || quota.Daily.Spent != 500_000 ||
		quota.Monthly.Budget != nil || quota.Yearly.Budget != nil || !quota.Monthly.ResetsAt.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("Quota() = %+v", quota)
	}
}

func TestQuotaMapsFailures(t *testing.T) {
	period := `{"spent":0,"resets_at":"2026-11-01T00:00:00Z"}`
	periods := `"periods":{"daily":` + period + `,"monthly":` + period + `,"yearly":` + period + `}`
	for name, tt := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"unknown organization": {http.StatusNotFound, `{"error":{"message":"organization not found"}}`, domain.ErrQuotaUnavailable},
		"expired token":        {http.StatusUnauthorized, ``, domain.ErrGatewayRejected},
		"application token":    {http.StatusForbidden, ``, domain.ErrGatewayRejected},
		"rate limited":         {http.StatusTooManyRequests, ``, domain.ErrGatewayRateLimited},
		"server error":         {http.StatusInternalServerError, ``, domain.ErrGatewayUnavailable},
		"malformed body":       {http.StatusOK, `{`, domain.ErrGatewayUnavailable},
		"unknown source":       {http.StatusOK, `{"source":"team","currency":"EUR",` + periods + `}`, domain.ErrGatewayUnavailable},
		"missing currency":     {http.StatusOK, `{"source":"none",` + periods + `}`, domain.ErrGatewayUnavailable},
		"negative spending":    {http.StatusOK, `{"source":"none","currency":"EUR","periods":{"daily":{"spent":-1,"resets_at":"2026-11-01T00:00:00Z"},"monthly":` + period + `,"yearly":` + period + `}}`, domain.ErrGatewayUnavailable},
		"missing reset":        {http.StatusOK, `{"source":"none","currency":"EUR","periods":{"daily":{"spent":0},"monthly":` + period + `,"yearly":` + period + `}}`, domain.ErrGatewayUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			_, err := New(server.URL, testToken, server.Client(), time.Second).Quota(context.Background(), domain.GatewayAccess{BaseURL: server.URL, Token: "member-token"}, "org")
			if !errors.Is(err, tt.want) {
				t.Fatalf("Quota() error = %v, want %v", err, tt.want)
			}
			if strings.Contains(err.Error(), "member-token") || strings.Contains(err.Error(), "organization not found") {
				t.Fatalf("error carries the token or the gateway's message: %v", err)
			}
		})
	}
}
