package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"paywave/internal/domain"
)

const webhookDeliveryColumns = `d.id, d.merchant_id, d.transaction_id, d.event_type,
	d.endpoint, d.payload, d.status, d.attempts, d.last_error,
	d.last_response_code, d.last_attempt_at, d.next_attempt_at, d.delivered_at,
	d.created_at, d.updated_at, m.webhook_secret`

// webhookDeliveryListColumns excludes the payload and webhook_secret:
// the payload can be large and the secret is a credential.
const webhookDeliveryListColumns = `d.id, d.transaction_id, d.event_type,
	d.endpoint, d.status, d.attempts, d.last_error,
	d.last_response_code, d.last_attempt_at, d.next_attempt_at, d.delivered_at,
	d.created_at, d.updated_at`

// GetWebhookDelivery loads a delivery plus its merchant's webhook secret
// (needed to sign), or domain.ErrNotFound.
func (r *Repository) GetWebhookDelivery(ctx context.Context, id string) (domain.WebhookDelivery, error) {
	d, err := scanWebhookDelivery(r.pool.QueryRow(ctx,
		`SELECT `+webhookDeliveryColumns+`
		 FROM webhook_deliveries d
		 JOIN merchants m ON m.id = d.merchant_id
		 WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.WebhookDelivery{}, fmt.Errorf("postgres: webhook delivery %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.WebhookDelivery{}, fmt.Errorf("postgres: webhook delivery by id: %w", err)
	}
	return d, nil
}

// ListDuePendingDeliveries returns pending deliveries ready for an
// attempt now: never attempted, or whose backoff has elapsed. The
// reconciler enqueues these onto asynq; the unique-task lock there
// prevents duplicate concurrent attempts.
func (r *Repository) ListDuePendingDeliveries(ctx context.Context, limit int) ([]domain.WebhookDelivery, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+webhookDeliveryColumns+`
		 FROM webhook_deliveries d
		 JOIN merchants m ON m.id = d.merchant_id
		 WHERE d.status = 'pending'
		   AND (d.next_attempt_at IS NULL OR d.next_attempt_at <= now())
		 ORDER BY d.created_at
		 LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: list due deliveries: %w", err)
	}
	defer rows.Close()

	deliveries := []domain.WebhookDelivery{}
	for rows.Next() {
		d, err := scanWebhookDelivery(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan due delivery: %w", err)
		}
		deliveries = append(deliveries, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list due deliveries: %w", err)
	}
	return deliveries, nil
}

// RecordDeliveryAttempt appends the outcome of one attempt: increments
// attempts and stamps last_attempt_at, response code, error, and the
// next state (success / still pending with a scheduled retry / failed).
func (r *Repository) RecordDeliveryAttempt(ctx context.Context, id string, params domain.RecordDeliveryAttemptParams) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE webhook_deliveries
		 SET attempts = attempts + 1,
		     status = $2,
		     last_response_code = $3,
		     last_error = $4,
		     last_attempt_at = now(),
		     next_attempt_at = $5,
		     delivered_at = $6,
		     updated_at = now()
		 WHERE id = $1`,
		id, string(params.Status), params.ResponseCode,
		nullableText(params.Error), params.NextAttemptAt, params.DeliveredAt,
	)
	if err != nil {
		return fmt.Errorf("postgres: record delivery attempt: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("postgres: webhook delivery %q: %w", id, domain.ErrNotFound)
	}
	return nil
}

type webhookDeliveryScanner interface {
	Scan(dest ...any) error
}

func scanWebhookDelivery(row webhookDeliveryScanner) (domain.WebhookDelivery, error) {
	var d domain.WebhookDelivery
	var status string
	err := row.Scan(
		&d.ID, &d.MerchantID, &d.TransactionID, &d.EventType,
		&d.Endpoint, &d.Payload, &status, &d.Attempts, &d.LastError,
		&d.LastResponseCode, &d.LastAttemptAt, &d.NextAttemptAt, &d.DeliveredAt,
		&d.CreatedAt, &d.UpdatedAt, &d.WebhookSecret,
	)
	if err != nil {
		return domain.WebhookDelivery{}, err
	}
	d.Status = domain.WebhookDeliveryStatus(status)
	return d, nil
}

// ListWebhookDeliveriesByMerchant returns a merchant's outbound webhook
// deliveries, newest first, with optional limit/offset pagination. The
// payload is excluded (use the delivery detail for signed bytes) and the
// webhook secret is never included.
func (r *Repository) ListWebhookDeliveriesByMerchant(ctx context.Context, merchantID string, limit, offset int) ([]domain.WebhookDelivery, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+webhookDeliveryListColumns+`
		 FROM webhook_deliveries d
		 WHERE d.merchant_id = $1
		 ORDER BY d.created_at DESC
		 LIMIT $2 OFFSET $3`,
		merchantID, limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("postgres: list webhook deliveries: %w", err)
	}
	defer rows.Close()

	deliveries := []domain.WebhookDelivery{}
	for rows.Next() {
		var d domain.WebhookDelivery
		var status string
		err := rows.Scan(
			&d.ID, &d.TransactionID, &d.EventType,
			&d.Endpoint, &status, &d.Attempts, &d.LastError,
			&d.LastResponseCode, &d.LastAttemptAt, &d.NextAttemptAt, &d.DeliveredAt,
			&d.CreatedAt, &d.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan webhook delivery: %w", err)
		}
		d.Status = domain.WebhookDeliveryStatus(status)
		d.MerchantID = merchantID
		deliveries = append(deliveries, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list webhook deliveries: %w", err)
	}
	return deliveries, nil
}
