package worker

import (
	"context"
	"log/slog"
	"time"

	"paywave/internal/domain"
)

const (
	defaultReconcileInterval = 10 * time.Second
	defaultReconcileBatch    = 50
)

// DueDeliveryScanner lists deliveries ready for an attempt.
type DueDeliveryScanner interface {
	ListDuePendingDeliveries(ctx context.Context, limit int) ([]domain.WebhookDelivery, error)
}

// DeliveryEnqueuer queues a delivery attempt (Dispatcher).
type DeliveryEnqueuer interface {
	EnqueueDelivery(ctx context.Context, deliveryID string) error
}

// Reconciler periodically enqueues due pending deliveries. It is the
// safety net under the best-effort enqueue-on-commit in the API: a
// crash between ledger commit and enqueue, or an exhausted backoff,
// still gets delivered, and the DB (not Redis) remains the source of
// truth for delivery state.
type Reconciler struct {
	scanner  DueDeliveryScanner
	enqueuer DeliveryEnqueuer
	logger   *slog.Logger
	interval time.Duration
	batch    int
}

// NewReconciler wires the reconciler with default interval/batch.
func NewReconciler(scanner DueDeliveryScanner, enqueuer DeliveryEnqueuer, logger *slog.Logger) *Reconciler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Reconciler{
		scanner:  scanner,
		enqueuer: enqueuer,
		logger:   logger,
		interval: defaultReconcileInterval,
		batch:    defaultReconcileBatch,
	}
}

// RunOnce enqueues every currently-due delivery once. Individual
// enqueue failures are logged and skipped; the next tick retries them.
func (r *Reconciler) RunOnce(ctx context.Context) (int, error) {
	due, err := r.scanner.ListDuePendingDeliveries(ctx, r.batch)
	if err != nil {
		return 0, err
	}
	enqueued := 0
	for _, d := range due {
		if err := r.enqueuer.EnqueueDelivery(ctx, d.ID); err != nil {
			r.logger.Warn("reconciler: enqueue failed", "delivery_id", d.ID, "error", err)
			continue
		}
		enqueued++
	}
	return enqueued, nil
}

// Run ticks until ctx is done.
func (r *Reconciler) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := r.RunOnce(ctx)
			if err != nil {
				r.logger.Warn("reconciler: scan failed", "error", err)
				continue
			}
			if n > 0 {
				r.logger.Info("reconciler: enqueued due deliveries", "count", n)
			}
		}
	}
}
