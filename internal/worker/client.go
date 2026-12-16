package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

// Dispatcher is the API-side asynq client. EnqueueDelivery is
// best-effort by design: if Redis hiccups after the ledger commit, the
// worker's reconciler picks the pending delivery up within seconds.
type Dispatcher struct {
	client *asynq.Client
}

// NewDispatcher connects an asynq client to Redis at addr.
func NewDispatcher(redisAddr string) *Dispatcher {
	return &Dispatcher{client: asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr})}
}

// Close releases the client.
func (d *Dispatcher) Close() error { return d.client.Close() }

// EnqueueDelivery queues one attempt for a delivery. The Unique lock
// (2m) collapses duplicate enqueues from the API + reconciler racing;
// a duplicate is success, not an error.
func (d *Dispatcher) EnqueueDelivery(ctx context.Context, deliveryID string) error {
	task, err := NewWebhookDeliverTask(deliveryID)
	if err != nil {
		return err
	}
	_, err = d.client.EnqueueContext(ctx, task,
		asynq.Queue(QueueName),
		// Infrastructure retries only; HTTP retry policy is in the DB.
		asynq.MaxRetry(3),
		asynq.Timeout(30*time.Second),
		asynq.Unique(2*time.Minute),
	)
	if errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("worker: enqueue delivery %q: %w", deliveryID, err)
	}
	return nil
}
