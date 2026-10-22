package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/beewii/chat/internal/core/auth/domain"
	"github.com/beewii/chat/internal/core/auth/port/driven"
)

type HandoffStore struct{ pool *pgxpool.Pool }

var _ driven.HandoffStore = (*HandoffStore)(nil)

func NewHandoffStore(pool *pgxpool.Pool) *HandoffStore { return &HandoffStore{pool: pool} }

func (s *HandoffStore) Create(ctx context.Context, tenantID, hostname, principalID, providerID string, tokenHash, bindingHash []byte, expiresAt, startedAt time.Time, gatewayToken domain.GatewayToken) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM session_handoffs WHERE expires_at <= statement_timestamp()`); err != nil {
		return fmt.Errorf("purge session handoffs: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin handoff creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var logoutAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT logout_at FROM principals WHERE id=$1 FOR UPDATE`, principalID).Scan(&logoutAt); err != nil {
		return fmt.Errorf("lock handoff principal: %w", err)
	}
	if logoutAt != nil && !startedAt.After(*logoutAt) {
		return domain.ErrNotFound
	}

	var rawToken, tokenExpiry any
	if gatewayToken.Raw != "" {
		rawToken, tokenExpiry = gatewayToken.Raw, gatewayToken.ExpiresAt
	}
	if _, err := tx.Exec(ctx, `INSERT INTO session_handoffs (active_tenant_id, target_hostname, principal_id, provider_id, token_hash, browser_binding_hash, expires_at, gateway_token, gateway_token_expires_at) VALUES (NULLIF($1, '')::uuid,$2,$3,$4,$5,$6,$7,$8,$9)`, tenantID, hostname, principalID, providerID, tokenHash, bindingHash, expiresAt, rawToken, tokenExpiry); err != nil {
		return fmt.Errorf("insert session handoff: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit session handoff: %w", err)
	}
	return nil
}

func (s *HandoffStore) Complete(ctx context.Context, input domain.HandoffCompletion) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= statement_timestamp()`); err != nil {
		return fmt.Errorf("purge expired sessions: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin handoff completion: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var principalID string
	err = tx.QueryRow(ctx, `SELECT principal_id FROM session_handoffs WHERE target_hostname=$1 AND token_hash=$2 AND browser_binding_hash=$3 AND expires_at>$4 AND active_tenant_id IS NOT DISTINCT FROM NULLIF($5, '')::uuid`, input.Hostname, input.CodeHash, input.BindingHash, input.Now, input.TenantID).Scan(&principalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find session handoff: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM principals WHERE id=$1 FOR UPDATE`, principalID); err != nil {
		return fmt.Errorf("lock session principal: %w", err)
	}
	var providerID string
	var gatewayToken *string
	var tokenExpiry *time.Time
	// Re-read after the principal lock: logout or another completion may have won.
	err = tx.QueryRow(ctx, `DELETE FROM session_handoffs WHERE token_hash=$1 AND expires_at>clock_timestamp() RETURNING provider_id, gateway_token, gateway_token_expires_at`, input.CodeHash).Scan(&providerID, &gatewayToken, &tokenExpiry)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("consume session handoff: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE hostname=$1 AND token_hash=$2`, input.Hostname, input.PreviousTokenHash); err != nil {
		return fmt.Errorf("delete previous session: %w", err)
	}
	// A session that keeps a gateway token ends with it.
	if _, err := tx.Exec(ctx, `INSERT INTO sessions(principal_id,hostname,active_tenant_id,provider_id,token_hash,expires_at,gateway_token,gateway_token_expires_at) VALUES ($1,$2,NULLIF($3,'')::uuid,$4,$5,LEAST($6::timestamptz,COALESCE($8::timestamptz,$6::timestamptz)),$7,$8)`, principalID, input.Hostname, input.TenantID, providerID, input.TokenHash, input.ExpiresAt, gatewayToken, tokenExpiry); err != nil {
		return fmt.Errorf("insert handoff session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit handoff session: %w", err)
	}
	return nil
}
