package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"paywave/internal/domain"
)

// CreateMerchantParams carries the fields needed to seed a merchant.
type CreateMerchantParams struct {
	BusinessName  string
	Email         string
	FeeBps        int64 // basis points; callers pass domain.DefaultFeeBps for the standard rate
	WebhookURL    string
	WebhookSecret string
}

// NewAPIKeyParams carries a pre-generated key's stored representation.
// Generation lives in the service layer so plaintext never reaches SQL.
type NewAPIKeyParams struct {
	Prefix string
	Hash   string
	Type   domain.APIKeyType
}

// FindMerchantByEmail returns the merchant with the given email
// (case-insensitive), or domain.ErrNotFound.
func (r *Repository) FindMerchantByEmail(ctx context.Context, email string) (domain.Merchant, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE lower(email) = lower($1)`,
		strings.TrimSpace(email),
	)
	m, err := scanMerchant(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by email %q: %w", email, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by email: %w", err)
	}
	return m, nil
}

// FindMerchantByID returns the merchant with the given ID, or
// domain.ErrNotFound. A malformed (non-UUID) ID is also NotFound: callers
// are HTTP handlers, where "no such merchant" is the truthful answer.
func (r *Repository) FindMerchantByID(ctx context.Context, id string) (domain.Merchant, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE id = $1`,
		strings.TrimSpace(id),
	)
	m, err := scanMerchant(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by id %q: %w", id, domain.ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" { // invalid_text_representation (bad UUID)
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by id %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by id: %w", err)
	}
	return m, nil
}

// CreateMerchantWithAPIKey atomically creates a merchant, its
// merchant_payable ledger account, and its first API key. Partial creation
// (a merchant with no payable account, or a key pointing nowhere) is the
// kind of half-state the seed CLI must never leave behind.
func (r *Repository) CreateMerchantWithAPIKey(
	ctx context.Context,
	params CreateMerchantParams,
	key NewAPIKeyParams,
) (domain.Merchant, domain.APIKey, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Merchant{}, domain.APIKey{}, fmt.Errorf("postgres: begin: %w", err)
	}
	defer tx.Rollback(ctx) // no-op after a successful Commit

	merchant, err := scanMerchant(tx.QueryRow(ctx,
		`INSERT INTO merchants (business_name, email, fee_bps, webhook_url, webhook_secret)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING `+merchantColumns,
		strings.TrimSpace(params.BusinessName),
		strings.ToLower(strings.TrimSpace(params.Email)),
		params.FeeBps,
		nullableText(params.WebhookURL),
		nullableText(params.WebhookSecret),
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			pgErr.ConstraintName == "merchants_email_lower_uidx" {
			return domain.Merchant{}, domain.APIKey{},
				fmt.Errorf("postgres: insert merchant: %w", domain.ErrMerchantEmailExists)
		}
		return domain.Merchant{}, domain.APIKey{}, fmt.Errorf("postgres: insert merchant: %w", err)
	}

	// The payable account every future settlement credits; its code is the
	// stable handle ledger posting will look up disputes-free by merchant.
	accountCode := MerchantPayableCode(merchant.ID)
	if _, err := tx.Exec(ctx,
		`INSERT INTO accounts (merchant_id, account_type, currency, code)
		 VALUES ($1, 'merchant_payable', 'NGN', $2)`,
		merchant.ID, accountCode,
	); err != nil {
		return domain.Merchant{}, domain.APIKey{}, fmt.Errorf("postgres: insert payable account: %w", err)
	}

	apiKey, err := insertAPIKey(ctx, tx, merchant.ID, key)
	if err != nil {
		return domain.Merchant{}, domain.APIKey{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Merchant{}, domain.APIKey{}, fmt.Errorf("postgres: commit create merchant: %w", err)
	}
	return merchant, apiKey, nil
}

// UpdateMerchantStatus sets a merchant's lifecycle state (active/suspended).
// A suspended merchant's API keys still exist but are rejected by auth, so
// the merchant can no longer initialize charges — the merchant stays intact
// (transactions, accounts, ledger rows are not touched).
func (r *Repository) UpdateMerchantStatus(ctx context.Context, id string, status domain.MerchantStatus) (domain.Merchant, error) {
	if status != domain.MerchantActive && status != domain.MerchantSuspended {
		return domain.Merchant{}, fmt.Errorf("%w: unknown merchant status %q", domain.ErrValidation, status)
	}
	row := r.pool.QueryRow(ctx,
		`UPDATE merchants SET status = $2
		 WHERE id = $1
		 RETURNING `+merchantColumns,
		id, status,
	)
	m, err := scanMerchant(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, fmt.Errorf("postgres: update merchant status %q: %w", id, domain.ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
		return domain.Merchant{}, fmt.Errorf("postgres: update merchant status %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("postgres: update merchant status: %w", err)
	}
	return m, nil
}

// UpdateWebhookURL sets a merchant's outbound webhook URL. Empty clears it
// (no charge.success deliveries). Returns domain.ErrNotFound for unknown
// merchants.
func (r *Repository) UpdateWebhookURL(ctx context.Context, id string, webhookURL *string) (domain.Merchant, error) {
	var url *string
	if webhookURL != nil {
		v := strings.TrimSpace(*webhookURL)
		if v != "" {
			url = &v
		}
	}
	row := r.pool.QueryRow(ctx,
		`UPDATE merchants SET webhook_url = $2
		 WHERE id = $1
		 RETURNING `+merchantColumns,
		id, url,
	)
	m, err := scanMerchant(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, fmt.Errorf("postgres: update webhook url %q: %w", id, domain.ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
		return domain.Merchant{}, fmt.Errorf("postgres: update webhook url %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("postgres: update webhook url: %w", err)
	}
	return m, nil
}

// MerchantPayableCode is the deterministic accounts.code for a merchant's
// settlement account, e.g. "merchant_payable:<uuid>:NGN".
func MerchantPayableCode(merchantID string) string {
	return "merchant_payable:" + merchantID + ":NGN"
}

func nullableText(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	v := strings.TrimSpace(s)
	return &v
}
