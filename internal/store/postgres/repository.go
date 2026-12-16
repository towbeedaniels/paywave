package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"paywave/internal/domain"
)

// Repository is the Postgres-backed store for merchants and API keys.
// It wraps the pool created by NewPool; the charge/ledger repositories
// added by later modules follow the same shape.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository binds a Repository to an existing pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// rowQuerier is satisfied by both *pgxpool.Pool and pgx.Tx, letting insert
// helpers run identically inside and outside transactions.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const merchantColumns = `id, business_name, email, fee_bps, webhook_url, webhook_secret, status, created_at, updated_at`

func scanMerchant(row pgx.Row) (domain.Merchant, error) {
	var m domain.Merchant
	err := row.Scan(
		&m.ID, &m.BusinessName, &m.Email, &m.FeeBps, &m.WebhookURL, &m.WebhookSecret,
		&m.Status, &m.CreatedAt, &m.UpdatedAt,
	)
	return m, err
}

const apiKeyColumns = `id, merchant_id, key_prefix, key_hash, key_type, expires_at, revoked_at, last_used_at, created_at, updated_at`

func scanAPIKey(row pgx.Row) (domain.APIKey, error) {
	var k domain.APIKey
	err := row.Scan(
		&k.ID, &k.MerchantID, &k.KeyPrefix, &k.KeyHash, &k.KeyType,
		&k.ExpiresAt, &k.RevokedAt, &k.LastUsedAt, &k.CreatedAt, &k.UpdatedAt,
	)
	return k, err
}
