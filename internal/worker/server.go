package worker

import (
	"context"
	"log/slog"

	"github.com/hibiken/asynq"
)

// Deliverer performs one delivery attempt (service.WebhookDeliveryService).
type Deliverer interface {
	Deliver(ctx context.Context, deliveryID string) error
}

// NewServeMux maps task types to handlers. Malformed payloads are
// poison tasks: logged and dropped (nil) rather than retried forever.
// Deliver errors are infrastructure failures only and are returned so
// asynq applies its bounded retry.
func NewServeMux(deliverer Deliverer, logger *slog.Logger) *asynq.ServeMux {
	if logger == nil {
		logger = slog.Default()
	}
	mux := asynq.NewServeMux()
	mux.HandleFunc(TypeWebhookDeliver, func(ctx context.Context, task *asynq.Task) error {
		deliveryID, err := parseDeliverPayload(task.Payload())
		if err != nil {
			logger.Error("worker: dropping malformed task", "error", err)
			return nil
		}
		return deliverer.Deliver(ctx, deliveryID)
	})
	return mux
}

// NewServer builds the asynq consuming server for webhook deliveries.
func NewServer(redisAddr string) *asynq.Server {
	return asynq.NewServer(asynq.RedisClientOpt{Addr: redisAddr}, asynq.Config{
		Concurrency: 10,
		Queues:      map[string]int{QueueName: 1},
	})
}
