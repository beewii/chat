package service

import (
	"context"
	"errors"
	"testing"

	"github.com/beewii/chat/internal/core/tenancy/domain"
)

type fakeImageOriginStore struct {
	origins []domain.ImageOrigin
	calls   int
	added   string
	removed string
}

func (s *fakeImageOriginStore) ListImageOrigins(_ context.Context, tenantID string) ([]domain.ImageOrigin, error) {
	s.calls++
	return s.origins, nil
}

func (s *fakeImageOriginStore) AddImageOrigin(_ context.Context, actor domain.Actor, origin string) (domain.ImageOrigin, bool, error) {
	s.calls++
	s.added = origin
	return domain.ImageOrigin{TenantID: actor.TenantID, Origin: origin, CreatedBy: actor.UserID}, true, nil
}

func (s *fakeImageOriginStore) RemoveImageOrigin(_ context.Context, _ domain.Actor, origin string) (bool, error) {
	s.calls++
	s.removed = origin
	return true, nil
}

func TestImageOriginsRefuseAMemberWithoutTouchingTheStore(t *testing.T) {
	ctx := context.Background()
	store := &fakeImageOriginStore{}
	origins := NewImageOrigins(store)
	if _, err := origins.List(ctx, tenantMember()); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("List error = %v", err)
	}
	if _, _, err := origins.Add(ctx, tenantMember(), "https://media.example.com"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("Add error = %v", err)
	}
	if _, err := origins.Remove(ctx, tenantMember(), "https://media.example.com"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("Remove error = %v", err)
	}
	if store.calls != 0 {
		t.Fatalf("store reached %d times", store.calls)
	}
}

func TestImageOriginsNormalizeBeforeTheStore(t *testing.T) {
	ctx := context.Background()
	store := &fakeImageOriginStore{}
	origins := NewImageOrigins(store)
	if _, _, err := origins.Add(ctx, tenantOwner(), " HTTPS://Media.Example.com/ "); err != nil || store.added != "https://media.example.com" {
		t.Fatalf("Add = %q, %v", store.added, err)
	}
	var validation *domain.ValidationError
	if _, _, err := origins.Add(ctx, tenantOwner(), "http://media.example.com"); !errors.As(err, &validation) {
		t.Fatalf("Add of an HTTP origin error = %v", err)
	}
	if _, err := origins.Remove(ctx, tenantOwner(), "not an origin"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Remove of an invalid origin error = %v", err)
	}
	if _, err := origins.Remove(ctx, tenantOwner(), "https://MEDIA.example.com"); err != nil || store.removed != "https://media.example.com" {
		t.Fatalf("Remove = %q, %v", store.removed, err)
	}
}

func TestAllowedImageOriginsNeedNoPermissionButATenant(t *testing.T) {
	ctx := context.Background()
	store := &fakeImageOriginStore{origins: []domain.ImageOrigin{{TenantID: testTenant, Origin: "https://media.example.com"}}}
	origins := NewImageOrigins(store)
	got, err := origins.Allowed(ctx, testTenant)
	if err != nil || len(got) != 1 || got[0] != "https://media.example.com" {
		t.Fatalf("Allowed = %v, %v", got, err)
	}
	store.calls = 0
	if _, err := origins.Allowed(ctx, "not-a-tenant"); err == nil || store.calls != 0 {
		t.Fatalf("Allowed of an invalid tenant = %v after %d store calls", err, store.calls)
	}
}
