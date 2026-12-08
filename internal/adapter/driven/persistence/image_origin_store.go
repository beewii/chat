package persistence

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/beewii/chat/internal/core/tenancy/domain"
	"github.com/beewii/chat/internal/core/tenancy/service"
)

// ImageOriginStore persists the origins the replies of a tenant may load
// images from. It records no tenancy audit fact: every such fact is published
// to the control plane, which declares no image origin resource. Each row
// keeps the account that added it instead.
type ImageOriginStore struct{ pool *pgxpool.Pool }

var _ service.ImageOriginStore = (*ImageOriginStore)(nil)

func NewImageOriginStore(pool *pgxpool.Pool) *ImageOriginStore { return &ImageOriginStore{pool: pool} }

func (s *ImageOriginStore) ListImageOrigins(ctx context.Context, tenantID string) ([]domain.ImageOrigin, error) {
	var result []domain.ImageOrigin
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT tenant_id, origin, COALESCE(created_by::text, ''), created_at
			FROM image_origins WHERE tenant_id = $1 ORDER BY origin`, tenantID)
		if err != nil {
			return err
		}
		result, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ImageOrigin, error) {
			var item domain.ImageOrigin
			err := row.Scan(&item.TenantID, &item.Origin, &item.CreatedBy, &item.CreatedAt)
			return item, err
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list image origins: %w", err)
	}
	return result, nil
}

func (s *ImageOriginStore) AddImageOrigin(ctx context.Context, actor domain.Actor, origin string) (domain.ImageOrigin, bool, error) {
	item := domain.ImageOrigin{TenantID: actor.TenantID, Origin: origin}
	added := false
	err := withTenant(ctx, s.pool, actor.TenantID, func(tx pgx.Tx) error {
		if err := checkTenant(ctx, tx, actor.TenantID, true); err != nil {
			return err
		}
		// Serializes the additions of one tenant, so two concurrent ones
		// cannot both pass the bound.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "image_origins:"+actor.TenantID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT COALESCE(created_by::text, ''), created_at FROM image_origins WHERE tenant_id = $1 AND origin = $2`,
			actor.TenantID, origin).Scan(&item.CreatedBy, &item.CreatedAt)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM image_origins WHERE tenant_id = $1`, actor.TenantID).Scan(&count); err != nil {
			return err
		}
		if count >= domain.MaxImageOrigins {
			return domain.ErrConflict
		}
		added = true
		return tx.QueryRow(ctx, `INSERT INTO image_origins (tenant_id, origin, created_by) VALUES ($1, $2, $3)
			RETURNING COALESCE(created_by::text, ''), created_at`, actor.TenantID, origin, actor.UserID).Scan(&item.CreatedBy, &item.CreatedAt)
	})
	if err != nil {
		return domain.ImageOrigin{}, false, imageOriginError("add image origin", err)
	}
	return item, added, nil
}

func (s *ImageOriginStore) RemoveImageOrigin(ctx context.Context, actor domain.Actor, origin string) (bool, error) {
	removed := false
	err := withTenant(ctx, s.pool, actor.TenantID, func(tx pgx.Tx) error {
		if err := checkTenant(ctx, tx, actor.TenantID, true); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM image_origins WHERE tenant_id = $1 AND origin = $2`, actor.TenantID, origin)
		removed = tag.RowsAffected() > 0
		return err
	})
	if err != nil {
		return false, imageOriginError("remove image origin", err)
	}
	return removed, nil
}

func imageOriginError(action string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrDeleted):
		return fmt.Errorf("%s: %w", action, err)
	case isForeignKey(err):
		return fmt.Errorf("%s: %w", action, domain.ErrNotFound)
	default:
		return fmt.Errorf("%s: %w", action, err)
	}
}
