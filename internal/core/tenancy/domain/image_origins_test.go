package domain

import (
	"errors"
	"testing"
)

func TestNormalizeImageOrigin(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"https://media.example.com", "https://media.example.com"},
		{"  HTTPS://Media.Example.COM/ ", "https://media.example.com"},
		{"https://a.b.example.org", "https://a.b.example.org"},
		{"https://cdn.0x7f.example", "https://cdn.0x7f.example"},
		{"https://media.example.0xyz", "https://media.example.0xyz"},
		{"https://1.2.3.example", "https://1.2.3.example"},
	} {
		got, err := NormalizeImageOrigin(test.input)
		if err != nil || got != test.want {
			t.Errorf("NormalizeImageOrigin(%q) = %q, %v; want %q", test.input, got, err, test.want)
		}
	}
	for _, input := range []string{
		"", "media.example.com", "http://media.example.com", "//media.example.com",
		"https://media.example.com/gifs", "https://media.example.com:8443", "https://user@media.example.com",
		"https://media.example.com/?q=1", "https://media.example.com?", "https://media.example.com#x",
		"https://*.example.com", "https://localhost", "https://127.0.0.1", "https://[::1]",
		"https://127.1", "https://127.0.1", "https://0x7f.0.0.1", "https://0177.0.0.1", "https://a.0x", "https://media.example.0xBEEF",
		"https://exa mple.com", "https://média.example.com", "javascript:alert(1)", "https:media.example.com",
		"https://media.example.com; script-src *",
	} {
		_, err := NormalizeImageOrigin(input)
		var validation *ValidationError
		if !errors.As(err, &validation) || validation.Field != "origin" {
			t.Errorf("NormalizeImageOrigin(%q) error = %v, want an origin validation error", input, err)
		}
	}
}

func TestOnlyTheTenantOwnerManagesImageOrigins(t *testing.T) {
	if !TenantRoleOwner.Permits(PermissionManageImageOrigins) || TenantRoleMember.Permits(PermissionManageImageOrigins) {
		t.Fatal("manage_image_origins must belong to the tenant owner alone")
	}
	for _, role := range OrganizationRoles() {
		if role.Name.Permits(PermissionManageImageOrigins) {
			t.Fatalf("organization role %s grants manage_image_origins", role.Name)
		}
	}
}
