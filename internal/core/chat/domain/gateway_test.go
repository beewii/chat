package domain

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestNormalizeServiceBinding(t *testing.T) {
	valid := ServiceBinding{TenantID: "tenant", ServiceID: "xolo", Endpoint: "https://acme.xolo.example/api/v1", Audience: "xolo", Status: ServiceBindingActive}
	if got, err := NormalizeServiceBinding(valid, true); err != nil || got != valid {
		t.Fatalf("NormalizeServiceBinding() = %+v, %v", got, err)
	}
	if _, err := NormalizeServiceBinding(ServiceBinding{ServiceID: "xolo", Endpoint: "http://acme.xolo.localhost:13002/api/v1", Audience: "xolo", Status: ServiceBindingSuspended}, false); err != nil {
		t.Fatalf("a plain http endpoint outside production: %v", err)
	}
	if _, err := NormalizeServiceBinding(ServiceBinding{ServiceID: "xolo", Endpoint: "https://acme.xolo.example", Audience: "https://xolo.example/é", Status: ServiceBindingActive}, true); err != nil {
		t.Fatalf("a URL audience with UTF-8: %v", err)
	}
	for field, change := range map[string][]func(*ServiceBinding){
		"service_id": {
			func(b *ServiceBinding) { b.ServiceID = "" },
			func(b *ServiceBinding) { b.ServiceID = "Xolo" },
			func(b *ServiceBinding) { b.ServiceID = "1xolo" },
			func(b *ServiceBinding) { b.ServiceID = strings.Repeat("x", 17) },
		},
		"endpoint": {
			func(b *ServiceBinding) { b.Endpoint = "" },
			func(b *ServiceBinding) { b.Endpoint = "/api/v1" },
			func(b *ServiceBinding) { b.Endpoint = "http://acme.xolo.example/api/v1" },
			func(b *ServiceBinding) { b.Endpoint = "ftp://acme.xolo.example" },
			func(b *ServiceBinding) { b.Endpoint = "https://user:secret@acme.xolo.example" },
			func(b *ServiceBinding) { b.Endpoint = "https://acme.xolo.example/?token=x" },
			func(b *ServiceBinding) { b.Endpoint = "https://acme.xolo.example/?" },
			func(b *ServiceBinding) { b.Endpoint = "https://acme.xolo.example/#x" },
			func(b *ServiceBinding) { b.Endpoint = "https://acme.xolo.example/" + strings.Repeat("a", 2048) },
		},
		"audience": {
			func(b *ServiceBinding) { b.Audience = "" },
			func(b *ServiceBinding) { b.Audience = "xo\nlo" },
			func(b *ServiceBinding) { b.Audience = "xolo\x7f" },
			func(b *ServiceBinding) { b.Audience = "\xff" },
			func(b *ServiceBinding) { b.Audience = strings.Repeat("a", 256) },
		},
		"status": {func(b *ServiceBinding) { b.Status = "deleted" }},
	} {
		for i, change := range change {
			t.Run(fmt.Sprintf("%s %d", field, i), func(t *testing.T) {
				invalid := valid
				change(&invalid)
				var bindingErr *InvalidServiceBindingError
				if _, err := NormalizeServiceBinding(invalid, true); !errors.As(err, &bindingErr) || bindingErr.Field != field {
					t.Fatalf("NormalizeServiceBinding(%+v) error = %v, want field %s", invalid, err, field)
				}
			})
		}
	}
}

func TestASuspendedServiceIsNotConfigured(t *testing.T) {
	if !errors.Is(ErrServiceSuspended, ErrGatewayNotConfigured) || !IsGatewayFailure(ErrServiceSuspended) {
		t.Fatal("a suspended binding is not explained as a missing gateway")
	}
	if errors.Is(ErrGatewayNotConfigured, ErrServiceSuspended) {
		t.Fatal("a missing binding reads as suspended")
	}
}

func TestGatewayAccessKeepsTheTokenOutOfLogs(t *testing.T) {
	var logs strings.Builder
	slog.New(slog.NewTextHandler(&logs, nil)).Info("call", "access", GatewayAccess{BaseURL: "https://acme.xolo.example", Token: "member-token"})
	if strings.Contains(logs.String(), "member-token") || !strings.Contains(logs.String(), "acme.xolo.example") {
		t.Fatalf("logs = %s", logs.String())
	}
}
