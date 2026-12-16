package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"paywave/internal/domain"
)

// CreateAPIKey inserts a new key for an existing merchant. When
// revokeExisting is set, the merchant's other non-expiring keys are revoked
// in the same transaction (the schema forbids a key being both expired and
// revoked, so expiring keys — already time-boxed — are left alone).
func (r *Repository) CreateAPIKey(
	ctx context.Context,
	merchantID string,
	params NewAPIKeyParams,
	revokeExisting bool,
) (domain.APIKey, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.APIKey{}, fmt.Errorf("postgres: begin: %w", err)
	}
	defer tx.Rollback(ctx)

	if revokeExisting {
		if _, err := tx.Exec(ctx,
			`UPDATE api_keys SET revoked_at = now()
			 WHERE merchant_id = $1 AND revoked_at IS NULL AND expires_at IS NULL`,
			merchantID,
		); err != nil {
			return domain.APIKey{}, fmt.Errorf("postgres: revoke existing keys: %w", err)
		}
	}

	apiKey, err := insertAPIKey(ctx, tx, merchantID, params)
	if err != nil {
		return domain.APIKey{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.APIKey{}, fmt.Errorf("postgres: commit create api key: %w", err)
	}
	return apiKey, nil
}

func insertAPIKey(ctx context.Context, q rowQuerier, merchantID string, params NewAPIKeyParams) (domain.APIKey, error) {
	key, err := scanAPIKey(q.QueryRow(ctx,
		`INSERT INTO api_keys (merchant_id, key_prefix, key_hash, key_type)
		 VALUES ($1, $2, $3, $4)
		 RETURNING `+apiKeyColumns,
		merchantID, params.Prefix, params.Hash, string(params.Type),
	))
	if err != nil {
		return domain.APIKey{}, fmt.Errorf("postgres: insert api key: %w", err)
	}
	return key, nil
}

// FindAPIKeyByPrefix resolves a presented key's public prefix to its stored
// record (including the owning merchant's status), or domain.ErrNotFound.
// This is the auth middleware's only lookup: prefix index first, then a
// constant-time hash comparison in the middleware.
func (r *Repository) FindAPIKeyByPrefix(ctx context.Context, prefix string) (domain.APIKey, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT k.id, k.merchant_id, k.key_prefix, k.key_hash, k.key_type,
		        k.expires_at, k.revoked_at, k.last_used_at, k.created_at, k.updated_at,
		        m.status
		 FROM api_keys k
		 JOIN merchants m ON m.id = k.merchant_id
		 WHERE k.key_prefix = $1`,
		prefix,
	)
	var key domain.APIKey
	err := row.Scan(
		&key.ID, &key.MerchantID, &key.KeyPrefix, &key.KeyHash, &key.KeyType,
		&key.ExpiresAt, &key.RevokedAt, &key.LastUsedAt, &key.CreatedAt, &key.UpdatedAt,
		&key.MerchantStatus,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.APIKey{}, fmt.Errorf("postgres: api key by prefix %q: %w", prefix, domain.ErrNotFound)
	}
	if err != nil {
		return domain.APIKey{}, fmt.Errorf("postgres: api key by prefix: %w", err)
	}
	return key, nil
}
