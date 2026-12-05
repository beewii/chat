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
// listener writes them with the provisioner role; the public server reads one
// binding by tenant and service with the application role through Binding.
type ServiceBindingStore struct {
	pool *pgxpool.Pool
}

var _ driven.GatewayDirectory = (*ServiceBindingStore)(nil)

func NewServiceBindingStore(pool *pgxpool.Pool) *ServiceBindingStore {
	return &ServiceBindingStore{pool: pool}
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
		lock := func() (domain.ServiceBinding, error) {
			return scanServiceBinding(tx.QueryRow(ctx, `SELECT `+serviceBindingColumns+` FROM tenant_service_bindings WHERE tenant_id = $1 AND service_id = $2 FOR UPDATE`, item.TenantID, item.ServiceID))
		}
		previous, err := lock()
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if condition != nil && (!exists || !(condition.Any || slices.Contains(condition.UpdatedAtMicros, previous.UpdatedAt.UnixMicro()))) {
			return tenantdomain.ErrPreconditionFailed
		}
		unchanged := func() bool {
			return previous.Endpoint == item.Endpoint && previous.Audience == item.Audience && previous.Status == item.Status
		}
		if exists && unchanged() {
			item = previous
			return nil
		}
		args := []any{item.TenantID, item.ServiceID, item.Endpoint, item.Audience, item.Status == domain.ServiceBindingSuspended}
		if !exists {
			// The read above locks nothing while the binding is missing, so a
			// concurrent first write may win the insert: this write then
			// updates that binding only when it differs.
			inserted, err := scanServiceBinding(tx.QueryRow(ctx, `INSERT INTO tenant_service_bindings (tenant_id, service_id, endpoint, audience, disabled_at)
				VALUES ($1, $2, $3, $4, CASE WHEN $5 THEN clock_timestamp() END)
				ON CONFLICT (tenant_id, service_id) DO NOTHING
				RETURNING `+serviceBindingColumns, args...))
			if err == nil {
				item = inserted
				return recordServiceBinding(ctx, tx, actor, item)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if previous, err = lock(); err != nil {
				return err
			}
			if unchanged() {
				item = previous
				return nil
			}
		}
		// The binding exists, differs and is locked, so this write changes it.
		item, err = scanServiceBinding(tx.QueryRow(ctx, `UPDATE tenant_service_bindings SET endpoint = $3, audience = $4,
				disabled_at = CASE WHEN $5 THEN COALESCE(disabled_at, clock_timestamp()) END,
				updated_at = clock_timestamp()
			WHERE tenant_id = $1 AND service_id = $2
			RETURNING `+serviceBindingColumns, args...))
		if err != nil {
			return err
		}
		return recordServiceBinding(ctx, tx, actor, item)
	})
	if isForeignKey(err) {
		return domain.ServiceBinding{}, tenantdomain.ErrNotFound
	}
	if err != nil {
		return domain.ServiceBinding{}, fmt.Errorf("ensure service binding: %w", err)
	}
	return item, nil
}

// recordServiceBinding publishes service_binding.updated for a write that
// changed the binding.
func recordServiceBinding(ctx context.Context, tx pgx.Tx, actor tenantdomain.ProvisioningActor, item domain.ServiceBinding) error {
	return RecordResourceEvent(ctx, tx, ResourceEvent{TenantID: item.TenantID, ActorURI: actor.URI, RequestID: actor.RequestID, Action: "service_binding.updated", ResourceType: "service_binding",
		SubjectID: item.ServiceID, Key: map[string]string{"tenant_id": item.TenantID, "service_id": item.ServiceID}, UpdatedAt: item.UpdatedAt})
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

// Binding reads the tenant's binding to serviceID, inactive when suspended.
// A missing binding is domain.ErrGatewayNotConfigured.
func (s *ServiceBindingStore) Binding(ctx context.Context, tenantID, serviceID string) (domain.TenantGateway, error) {
	var binding domain.TenantGateway
	err := withTenantReadOnly(ctx, s.pool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT endpoint, audience, disabled_at IS NULL FROM tenant_service_bindings WHERE tenant_id = $1 AND service_id = $2`, tenantID, serviceID).
			Scan(&binding.Endpoint, &binding.Audience, &binding.Active)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TenantGateway{}, domain.ErrGatewayNotConfigured
	}
	if err != nil {
		return domain.TenantGateway{}, fmt.Errorf("read tenant service binding: %w", err)
	}
	return binding, nil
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
