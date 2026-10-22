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

// ServiceBindingStore keeps each tenant's service bindings. The provisioning
// listener writes them with the provisioner role; the public server reads the
// gateway's binding with the application role through TenantGateway.
type ServiceBindingStore struct {
	pool *pgxpool.Pool
	// gatewayService is the service ID of the binding TenantGateway reads.
	gatewayService string
}

var _ driven.GatewayDirectory = (*ServiceBindingStore)(nil)

func NewServiceBindingStore(pool *pgxpool.Pool, gatewayService string) *ServiceBindingStore {
	return &ServiceBindingStore{pool: pool, gatewayService: gatewayService}
}

const serviceBindingColumns = `tenant_id::text, service_id, endpoint, audience, CASE WHEN disabled_at IS NULL THEN 'active' ELSE 'suspended' END, updated_at`

func scanServiceBinding(row pgx.Row) (domain.ServiceBinding, error) {
	var item domain.ServiceBinding
	err := row.Scan(&item.TenantID, &item.ServiceID, &item.Endpoint, &item.Audience, &item.Status, &item.UpdatedAt)
	return item, err
}

// Ensure writes one binding of the tenant and publishes
// service_binding.updated in the same transaction when it changed. A missing
// tenant is tenantdomain.ErrNotFound, one pending deletion
// tenantdomain.ErrDeleted.
func (s *ServiceBindingStore) Ensure(ctx context.Context, actor tenantdomain.ProvisioningActor, item domain.ServiceBinding, condition *tenantdomain.WriteCondition) (domain.ServiceBinding, error) {
	err := withTenant(ctx, s.pool, item.TenantID, func(tx pgx.Tx) error {
		if err := LockLifecycleWrites(ctx, tx); err != nil {
			return err
		}
		if err := RequireLiveResource(ctx, tx, "tenant", item.TenantID, item.TenantID); err != nil {
			return err
		}
		previous, err := scanServiceBinding(tx.QueryRow(ctx, `SELECT `+serviceBindingColumns+` FROM tenant_service_bindings WHERE tenant_id = $1 AND service_id = $2 FOR UPDATE`, item.TenantID, item.ServiceID))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if condition != nil && (!exists || !(condition.Any || slices.Contains(condition.UpdatedAtMicros, previous.UpdatedAt.UnixMicro()))) {
			return tenantdomain.ErrPreconditionFailed
		}
		if exists && previous.Endpoint == item.Endpoint && previous.Audience == item.Audience && previous.Status == item.Status {
			item = previous
			return nil
		}
		// The read above locks nothing while the binding is missing, so a
		// concurrent first write may win the insert: the upsert then updates
		// it only when it changed.
		var changed bool
		err = tx.QueryRow(ctx, `INSERT INTO tenant_service_bindings (tenant_id, service_id, endpoint, audience, disabled_at)
			VALUES ($1, $2, $3, $4, CASE WHEN $5 THEN clock_timestamp() END)
			ON CONFLICT (tenant_id, service_id) DO UPDATE SET endpoint = EXCLUDED.endpoint, audience = EXCLUDED.audience,
				disabled_at = CASE WHEN $5 THEN COALESCE(tenant_service_bindings.disabled_at, clock_timestamp()) END,
				updated_at = CASE WHEN ROW(tenant_service_bindings.endpoint, tenant_service_bindings.audience, tenant_service_bindings.disabled_at IS NOT NULL)
					IS DISTINCT FROM ROW(EXCLUDED.endpoint, EXCLUDED.audience, $5) THEN clock_timestamp() ELSE tenant_service_bindings.updated_at END
			RETURNING `+serviceBindingColumns+`, old.tenant_id IS NULL OR ROW(old.endpoint, old.audience, old.disabled_at IS NOT NULL)
				IS DISTINCT FROM ROW(new.endpoint, new.audience, new.disabled_at IS NOT NULL)`,
			item.TenantID, item.ServiceID, item.Endpoint, item.Audience, item.Status == domain.ServiceBindingSuspended).
			Scan(&item.TenantID, &item.ServiceID, &item.Endpoint, &item.Audience, &item.Status, &item.UpdatedAt, &changed)
		if err != nil || !changed {
			return err
		}
		return RecordResourceEvent(ctx, tx, ResourceEvent{TenantID: item.TenantID, ActorURI: actor.URI, RequestID: actor.RequestID, Action: "service_binding.updated", ResourceType: "service_binding",
			SubjectID: item.ServiceID, Key: map[string]string{"tenant_id": item.TenantID, "service_id": item.ServiceID}, UpdatedAt: item.UpdatedAt})
	})
	if isForeignKey(err) {
		return domain.ServiceBinding{}, tenantdomain.ErrNotFound
	}
	if err != nil {
		return domain.ServiceBinding{}, fmt.Errorf("ensure service binding: %w", err)
	}
	return item, nil
}

// Read returns domain.ErrGatewayNotConfigured for a missing binding of an
// existing tenant and tenantdomain.ErrNotFound for a missing tenant.
func (s *ServiceBindingStore) Read(ctx context.Context, tenantID, serviceID string) (domain.ServiceBinding, error) {
	var item domain.ServiceBinding
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		var err error
		item, err = scanServiceBinding(tx.QueryRow(ctx, `SELECT `+serviceBindingColumns+` FROM tenant_service_bindings WHERE tenant_id = $1 AND service_id = $2`, tenantID, serviceID))
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := requireTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		return domain.ErrGatewayNotConfigured
	})
	if err != nil {
		return domain.ServiceBinding{}, fmt.Errorf("read service binding: %w", err)
	}
	return item, nil
}

// List returns at most Limit+1 bindings after page.After, in service ID
// order. A missing tenant is tenantdomain.ErrNotFound.
func (s *ServiceBindingStore) List(ctx context.Context, tenantID string, page tenantdomain.ReadPage) ([]domain.ServiceBinding, error) {
	var items []domain.ServiceBinding
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		if err := requireTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `SELECT `+serviceBindingColumns+` FROM tenant_service_bindings WHERE tenant_id = $1 AND service_id > $2 ORDER BY service_id LIMIT $3`, tenantID, page.After, page.Limit+1)
		var err error
		items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ServiceBinding, error) { return scanServiceBinding(row) })
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list service bindings: %w", err)
	}
	return items, nil
}

// TenantGateway reads the tenant's binding to the gateway service.
func (s *ServiceBindingStore) TenantGateway(ctx context.Context, tenantID string) (domain.TenantGateway, error) {
	var gateway domain.TenantGateway
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT endpoint, audience, disabled_at IS NULL FROM tenant_service_bindings WHERE tenant_id = $1 AND service_id = $2`, tenantID, s.gatewayService).
			Scan(&gateway.Endpoint, &gateway.Audience, &gateway.Active)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TenantGateway{}, domain.ErrGatewayNotConfigured
	}
	if err != nil {
		return domain.TenantGateway{}, fmt.Errorf("read tenant gateway binding: %w", err)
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
