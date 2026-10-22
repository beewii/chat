package persistence

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// GatewayStore keeps each tenant's gateway. The provisioning listener writes
// it with the provisioner role; the public server reads it with the
// application role through TenantGateway.
type GatewayStore struct{ pool *pgxpool.Pool }

var _ driven.GatewayDirectory = (*GatewayStore)(nil)

func NewGatewayStore(pool *pgxpool.Pool) *GatewayStore { return &GatewayStore{pool: pool} }

const gatewayColumns = `tenant_id::text, gateway_id, base_url, tenant_host, auth, CASE WHEN disabled_at IS NULL THEN 'active' ELSE 'suspended' END, updated_at`

func scanGateway(row pgx.Row) (domain.GatewayConfiguration, error) {
	var item domain.GatewayConfiguration
	err := row.Scan(&item.TenantID, &item.GatewayID, &item.BaseURL, &item.TenantHost, &item.Auth, &item.Status, &item.UpdatedAt)
	return item, err
}

// Ensure writes the tenant's gateway and publishes gateway.updated in the
// same transaction when it changed. A tenant has one gateway: another
// gateway ID is domain.ErrGatewayConflict. A missing tenant is
// tenantdomain.ErrNotFound, one pending deletion tenantdomain.ErrDeleted.
func (s *GatewayStore) Ensure(ctx context.Context, actor tenantdomain.ProvisioningActor, item domain.GatewayConfiguration, condition *tenantdomain.WriteCondition) (domain.GatewayConfiguration, error) {
	err := withTenant(ctx, s.pool, item.TenantID, func(tx pgx.Tx) error {
		if err := LockLifecycleWrites(ctx, tx); err != nil {
			return err
		}
		if err := RequireLiveResource(ctx, tx, "tenant", item.TenantID, item.TenantID); err != nil {
			return err
		}
		previous, err := scanGateway(tx.QueryRow(ctx, `SELECT `+gatewayColumns+` FROM tenant_gateways WHERE tenant_id = $1 FOR UPDATE`, item.TenantID))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if exists && previous.GatewayID != item.GatewayID {
			return domain.ErrGatewayConflict
		}
		if condition != nil && (!exists || !(condition.Any || slices.Contains(condition.UpdatedAtMicros, previous.UpdatedAt.UnixMicro()))) {
			return tenantdomain.ErrPreconditionFailed
		}
		if exists && previous.BaseURL == item.BaseURL && previous.TenantHost == item.TenantHost && previous.Auth == item.Auth && previous.Status == item.Status {
			item = previous
			return nil
		}
		// The read above locks nothing while the tenant has no gateway, so a
		// concurrent first write may win the insert: the upsert then updates
		// only a gateway of the same ID, and only when it changed.
		var changed bool
		err = tx.QueryRow(ctx, `INSERT INTO tenant_gateways (tenant_id, gateway_id, base_url, tenant_host, auth, disabled_at)
			VALUES ($1, $2, $3, $4, $5, CASE WHEN $6 THEN clock_timestamp() END)
			ON CONFLICT (tenant_id) DO UPDATE SET base_url = EXCLUDED.base_url, tenant_host = EXCLUDED.tenant_host, auth = EXCLUDED.auth,
				disabled_at = CASE WHEN $6 THEN COALESCE(tenant_gateways.disabled_at, clock_timestamp()) END,
				updated_at = CASE WHEN ROW(tenant_gateways.base_url, tenant_gateways.tenant_host, tenant_gateways.auth, tenant_gateways.disabled_at IS NOT NULL)
					IS DISTINCT FROM ROW(EXCLUDED.base_url, EXCLUDED.tenant_host, EXCLUDED.auth, $6) THEN clock_timestamp() ELSE tenant_gateways.updated_at END
			WHERE tenant_gateways.gateway_id = EXCLUDED.gateway_id
			RETURNING `+gatewayColumns+`, old.tenant_id IS NULL OR ROW(old.base_url, old.tenant_host, old.auth, old.disabled_at IS NOT NULL)
				IS DISTINCT FROM ROW(new.base_url, new.tenant_host, new.auth, new.disabled_at IS NOT NULL)`,
			item.TenantID, item.GatewayID, item.BaseURL, item.TenantHost, item.Auth, item.Status == domain.GatewaySuspended).
			Scan(&item.TenantID, &item.GatewayID, &item.BaseURL, &item.TenantHost, &item.Auth, &item.Status, &item.UpdatedAt, &changed)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrGatewayConflict
		}
		if err != nil || !changed {
			return err
		}
		return RecordResourceEvent(ctx, tx, ResourceEvent{TenantID: item.TenantID, ActorURI: actor.URI, RequestID: actor.RequestID, Action: "gateway.updated", ResourceType: "gateway",
			SubjectID: item.GatewayID, Key: map[string]string{"tenant_id": item.TenantID, "gateway_id": item.GatewayID}, UpdatedAt: item.UpdatedAt})
	})
	if isForeignKey(err) {
		return domain.GatewayConfiguration{}, tenantdomain.ErrNotFound
	}
	if err != nil {
		return domain.GatewayConfiguration{}, fmt.Errorf("ensure tenant gateway: %w", err)
	}
	return item, nil
}

// Read returns domain.ErrGatewayNotConfigured for a missing gateway of an
// existing tenant and tenantdomain.ErrNotFound for a missing tenant.
func (s *GatewayStore) Read(ctx context.Context, tenantID, gatewayID string) (domain.GatewayConfiguration, error) {
	var item domain.GatewayConfiguration
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		var err error
		item, err = scanGateway(tx.QueryRow(ctx, `SELECT `+gatewayColumns+` FROM tenant_gateways WHERE tenant_id = $1 AND gateway_id = $2`, tenantID, gatewayID))
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := requireTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		return domain.ErrGatewayNotConfigured
	})
	if err != nil {
		return domain.GatewayConfiguration{}, fmt.Errorf("read tenant gateway: %w", err)
	}
	return item, nil
}

// List returns at most Limit+1 gateways after page.After, in gateway ID
// order. A missing tenant is tenantdomain.ErrNotFound.
func (s *GatewayStore) List(ctx context.Context, tenantID string, page tenantdomain.ReadPage) ([]domain.GatewayConfiguration, error) {
	var items []domain.GatewayConfiguration
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		if err := requireTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `SELECT `+gatewayColumns+` FROM tenant_gateways WHERE tenant_id = $1 AND gateway_id > $2 ORDER BY gateway_id LIMIT $3`, tenantID, page.After, page.Limit+1)
		var err error
		items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.GatewayConfiguration, error) { return scanGateway(row) })
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list tenant gateways: %w", err)
	}
	return items, nil
}

// TenantGateway reads the gateway the public server reaches for a tenant.
func (s *GatewayStore) TenantGateway(ctx context.Context, tenantID string) (domain.TenantGateway, error) {
	var gateway domain.TenantGateway
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT base_url, tenant_host, disabled_at IS NULL FROM tenant_gateways WHERE tenant_id = $1`, tenantID).Scan(&gateway.BaseURL, &gateway.Host, &gateway.Active)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TenantGateway{}, domain.ErrGatewayNotConfigured
	}
	if err != nil {
		return domain.TenantGateway{}, fmt.Errorf("read tenant gateway: %w", err)
	}
	return gateway, nil
}

func requireTenant(ctx context.Context, tx pgx.Tx, tenantID string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tenants WHERE id = $1)`, tenantID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return tenantdomain.ErrNotFound
	}
	return nil
}
