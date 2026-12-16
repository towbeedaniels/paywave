package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"paywave/internal/domain"
	"paywave/internal/signing"
)

// MaxDeliveryAttempts caps outbound webhook attempts per delivery. The
// backoff schedule between attempts is deliveryRetryBackoff; after the
// last attempt the delivery is failed permanently (with every attempt
// still logged for debugging).
const MaxDeliveryAttempts = 5

// Delivery HTTP timeout is the provider/client contract in AGENTS.md.
const deliveryHTTPTimeout = 5 * time.Second

var deliveryRetryBackoff = []time.Duration{
	30 * time.Second,
	2 * time.Minute,
	15 * time.Minute,
	1 * time.Hour,
	6 * time.Hour,
}

// WebhookDeliveryRepository is the persistence port for deliveries.
type WebhookDeliveryRepository interface {
	GetWebhookDelivery(ctx context.Context, id string) (domain.WebhookDelivery, error)
	RecordDeliveryAttempt(ctx context.Context, id string, params domain.RecordDeliveryAttemptParams) error
	ListDuePendingDeliveries(ctx context.Context, limit int) ([]domain.WebhookDelivery, error)
}

// WebhookDeliveryService performs single delivery attempts. Scheduling
// (when to call Deliver) belongs to asynq + the reconciler; this service
// owns only "attempt once, record the outcome honestly".
type WebhookDeliveryService struct {
	repo   WebhookDeliveryRepository
	client *http.Client
	logger *slog.Logger
}

// NewWebhookDeliveryService wires the delivery service. A nil client
// gets the contract default (5s timeout).
func NewWebhookDeliveryService(repo WebhookDeliveryRepository, client *http.Client, logger *slog.Logger) *WebhookDeliveryService {
	if client == nil {
		client = &http.Client{Timeout: deliveryHTTPTimeout}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &WebhookDeliveryService{repo: repo, client: client, logger: logger}
}

// Deliver performs one attempt for a delivery and records its outcome.
// Transport/HTTP failures are recorded and return nil (retry scheduling
// is database-driven via next_attempt_at); only infrastructure failures
// (loading/recording) return an error so asynq can retry the task.
func (s *WebhookDeliveryService) Deliver(ctx context.Context, deliveryID string) error {
	d, err := s.repo.GetWebhookDelivery(ctx, deliveryID)
	if errors.Is(err, domain.ErrNotFound) {
		s.logger.Warn("webhook delivery: not found, dropping task", "delivery_id", deliveryID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("service: load delivery: %w", err)
	}
	if d.Status == domain.WebhookDeliverySuccess || d.Status == domain.WebhookDeliveryFailed {
		return nil // already terminal; duplicate task is a no-op
	}

	now := time.Now().UTC()

	if d.WebhookSecret == nil || strings.TrimSpace(*d.WebhookSecret) == "" {
		// Without a secret we cannot sign; retrying will never help.
		return s.record(ctx, d, domain.RecordDeliveryAttemptParams{
			Status: domain.WebhookDeliveryFailed,
			Error:  "merchant webhook secret not configured",
		})
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Endpoint, bytes.NewReader(d.Payload))
	if err != nil {
		// A malformed URL will never become valid.
		return s.record(ctx, d, domain.RecordDeliveryAttemptParams{
			Status: domain.WebhookDeliveryFailed,
			Error:  truncateError("build request: " + err.Error()),
		})
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gateway-Signature", signing.Sign(d.Payload, *d.WebhookSecret))
	req.Header.Set("X-Gateway-Event", d.EventType)
	req.Header.Set("X-Gateway-Delivery-Id", d.ID)

	resp, err := s.client.Do(req)
	if err != nil {
		return s.recordFailure(ctx, d, now, nil, "request failed: "+err.Error())
	}
	code := resp.StatusCode
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	if code >= 200 && code < 300 {
		if err := s.record(ctx, d, domain.RecordDeliveryAttemptParams{
			Status:       domain.WebhookDeliverySuccess,
			ResponseCode: &code,
			DeliveredAt:  &now,
		}); err != nil {
			return err
		}
		s.logger.Info("webhook delivery: delivered",
			"delivery_id", d.ID, "event", d.EventType, "attempts", d.Attempts+1)
		return nil
	}
	return s.recordFailure(ctx, d, now, &code, fmt.Sprintf("non-2xx response: %d", code))
}

func (s *WebhookDeliveryService) recordFailure(ctx context.Context, d domain.WebhookDelivery, now time.Time, code *int, message string) error {
	attemptsAfter := d.Attempts + 1
	params := domain.RecordDeliveryAttemptParams{
		Status:       domain.WebhookDeliveryPending,
		ResponseCode: code,
		Error:        truncateError(message),
	}
	if attemptsAfter >= MaxDeliveryAttempts {
		params.Status = domain.WebhookDeliveryFailed
	} else {
		next := now.Add(retryDelay(attemptsAfter))
		params.NextAttemptAt = &next
	}
	if err := s.record(ctx, d, params); err != nil {
		return err
	}
	s.logger.Warn("webhook delivery: attempt failed",
		"delivery_id", d.ID, "attempts", attemptsAfter,
		"status", string(params.Status), "error", params.Error)
	return nil
}

func (s *WebhookDeliveryService) record(ctx context.Context, d domain.WebhookDelivery, params domain.RecordDeliveryAttemptParams) error {
	if err := s.repo.RecordDeliveryAttempt(ctx, d.ID, params); err != nil {
		return fmt.Errorf("service: record delivery attempt: %w", err)
	}
	return nil
}

// retryDelay returns the wait after the given number of completed
// attempts (1-based), clamped to the last schedule entry.
func retryDelay(attemptsDone int) time.Duration {
	idx := attemptsDone - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(deliveryRetryBackoff) {
		idx = len(deliveryRetryBackoff) - 1
	}
	return deliveryRetryBackoff[idx]
}

func truncateError(s string) string {
	s = strings.TrimSpace(s)
	const maxRunes = 512
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return s
}
