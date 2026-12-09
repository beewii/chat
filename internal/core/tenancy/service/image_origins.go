package service

import (
	"context"
	"fmt"

	"github.com/beewii/chat/internal/core/tenancy/domain"
)

// ImageOriginStore persists the image origins of a tenant. AddImageOrigin
// takes the lifecycle guard, refuses a tenant that already holds
// domain.MaxImageOrigins origins with ErrConflict and treats an origin already
// listed as a no-op, reporting whether it inserted one; RemoveImageOrigin
// treats a missing origin as a no-op too, reporting whether it deleted one.
type ImageOriginStore interface {
	ListImageOrigins(context.Context, string) ([]domain.ImageOrigin, error)
	AddImageOrigin(context.Context, domain.Actor, string) (domain.ImageOrigin, bool, error)
	RemoveImageOrigin(context.Context, domain.Actor, string) (bool, error)
}

// ImageOrigins serves the console page that edits the origins replies may
// load images from, and the chat pages that render those replies.
type ImageOrigins struct{ store ImageOriginStore }

func NewImageOrigins(store ImageOriginStore) *ImageOrigins { return &ImageOrigins{store: store} }

// List is the console read and requires PermissionManageImageOrigins.
func (s *ImageOrigins) List(ctx context.Context, actor domain.Actor) ([]domain.ImageOrigin, error) {
	actor, err := authorizeTenant(actor, domain.PermissionManageImageOrigins)
	if err != nil {
		return nil, err
	}
	result, err := s.store.ListImageOrigins(ctx, actor.TenantID)
	if err != nil {
		return nil, fmt.Errorf("list image origins: %w", err)
	}
	return result, nil
}

// Allowed returns the origins of a tenant for rendering. Every member who
// reads a reply of the tenant needs them, so it requires no permission.
func (s *ImageOrigins) Allowed(ctx context.Context, tenantID string) ([]string, error) {
	tenantID, err := domain.NormalizeID("tenant_id", tenantID)
	if err != nil {
		return nil, err
	}
	items, err := s.store.ListImageOrigins(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list image origins: %w", err)
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		result = append(result, item.Origin)
	}
	return result, nil
}

// Add lists an origin and reports whether it was not listed yet.
func (s *ImageOrigins) Add(ctx context.Context, actor domain.Actor, origin string) (domain.ImageOrigin, bool, error) {
	actor, err := authorizeTenant(actor, domain.PermissionManageImageOrigins)
	if err != nil {
		return domain.ImageOrigin{}, false, err
	}
	if origin, err = domain.NormalizeImageOrigin(origin); err != nil {
		return domain.ImageOrigin{}, false, err
	}
	result, added, err := s.store.AddImageOrigin(ctx, actor, origin)
	if err != nil {
		return domain.ImageOrigin{}, false, fmt.Errorf("add image origin: %w", err)
	}
	return result, added, nil
}

// Remove unlists an origin and reports whether it was listed.
func (s *ImageOrigins) Remove(ctx context.Context, actor domain.Actor, origin string) (bool, error) {
	actor, err := authorizeTenant(actor, domain.PermissionManageImageOrigins)
	if err != nil {
		return false, err
	}
	if origin, err = domain.NormalizeImageOrigin(origin); err != nil {
		return false, domain.ErrNotFound
	}
	removed, err := s.store.RemoveImageOrigin(ctx, actor, origin)
	if err != nil {
		return false, fmt.Errorf("remove image origin: %w", err)
	}
	return removed, nil
}
