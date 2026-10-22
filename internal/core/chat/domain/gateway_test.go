package domain

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestNormalizeGatewayConfiguration(t *testing.T) {
	valid := GatewayConfiguration{TenantID: "tenant", GatewayID: "xolo", BaseURL: "https://xolo.example/api/v1", TenantHost: "acme.xolo.example.", Auth: GatewayAuthIDToken, Status: GatewayActive}
	got, err := NormalizeGatewayConfiguration(valid, true)
	if err != nil || got.TenantHost != "acme.xolo.example" {
		t.Fatalf("NormalizeGatewayConfiguration() = %+v, %v", got, err)
	}
	if _, err := NormalizeGatewayConfiguration(GatewayConfiguration{GatewayID: "xolo", BaseURL: "http://localhost:3002/api/v1", TenantHost: "acme.localhost", Auth: GatewayAuthIDToken, Status: GatewaySuspended}, false); err != nil {
		t.Fatalf("a plain http gateway outside production: %v", err)
	}
	for field, change := range map[string][]func(*GatewayConfiguration){
		"gateway_id": {
			func(c *GatewayConfiguration) { c.GatewayID = "" },
			func(c *GatewayConfiguration) { c.GatewayID = "Xolo" },
			func(c *GatewayConfiguration) { c.GatewayID = "1xolo" },
			func(c *GatewayConfiguration) { c.GatewayID = strings.Repeat("x", 17) },
		},
		"base_url": {
			func(c *GatewayConfiguration) { c.BaseURL = "" },
			func(c *GatewayConfiguration) { c.BaseURL = "/api/v1" },
			func(c *GatewayConfiguration) { c.BaseURL = "http://xolo.example/api/v1" },
			func(c *GatewayConfiguration) { c.BaseURL = "ftp://xolo.example" },
			func(c *GatewayConfiguration) { c.BaseURL = "https://user:secret@xolo.example" },
			func(c *GatewayConfiguration) { c.BaseURL = "https://xolo.example/?token=x" },
			func(c *GatewayConfiguration) { c.BaseURL = "https://xolo.example/?" },
			func(c *GatewayConfiguration) { c.BaseURL = "https://xolo.example/#x" },
			func(c *GatewayConfiguration) { c.BaseURL = "https://xolo.example/" + strings.Repeat("a", 2048) },
		},
		"tenant_host": {
			func(c *GatewayConfiguration) { c.TenantHost = "" },
			func(c *GatewayConfiguration) { c.TenantHost = "localhost" },
			func(c *GatewayConfiguration) { c.TenantHost = "Acme.example" },
			func(c *GatewayConfiguration) { c.TenantHost = "acme..example" },
			func(c *GatewayConfiguration) { c.TenantHost = "-acme.example" },
			func(c *GatewayConfiguration) { c.TenantHost = "acme.example:443" },
			func(c *GatewayConfiguration) { c.TenantHost = strings.Repeat("a", 64) + ".example" },
		},
		"auth":   {func(c *GatewayConfiguration) { c.Auth = "api_token" }},
		"status": {func(c *GatewayConfiguration) { c.Status = "deleted" }},
	} {
		for i, change := range change {
			t.Run(fmt.Sprintf("%s %d", field, i), func(t *testing.T) {
				invalid := valid
				change(&invalid)
				var gatewayErr *InvalidGatewayError
				if _, err := NormalizeGatewayConfiguration(invalid, true); !errors.As(err, &gatewayErr) || gatewayErr.Field != field {
					t.Fatalf("NormalizeGatewayConfiguration(%+v) error = %v, want field %s", invalid, err, field)
				}
			})
		}
	}
}

func TestGatewayAccessKeepsTheTokenOutOfLogs(t *testing.T) {
	var logs strings.Builder
	slog.New(slog.NewTextHandler(&logs, nil)).Info("call", "access", GatewayAccess{BaseURL: "https://xolo.example", Host: "acme.example", Token: "member-token"})
	if strings.Contains(logs.String(), "member-token") || !strings.Contains(logs.String(), "acme.example") {
		t.Fatalf("logs = %s", logs.String())
	}
}
