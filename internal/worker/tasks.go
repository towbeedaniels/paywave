// Package worker wires hibiken/asynq: task definitions, the enqueue
// client used by the API, the consuming server + mux, and the
// reconciler that re-enqueues due deliveries. Retry policy for webhook
// HTTP attempts lives in the database (attempts/next_attempt_at); asynq
// retries only cover infrastructure errors in the task handler.
package worker

import (
	"encoding/json"
	"fmt"

	"github.com/hibiken/asynq"
)

// TypeWebhookDeliver is the asynq task type for one delivery attempt.
const TypeWebhookDeliver = "webhook:deliver"

// QueueName is the single queue webhook deliveries run on.
const QueueName = "default"

type deliverPayload struct {
	DeliveryID string `json:"delivery_id"`
}

// NewWebhookDeliverTask builds a delivery task for one delivery row.
func NewWebhookDeliverTask(deliveryID string) (*asynq.Task, error) {
	raw, err := json.Marshal(deliverPayload{DeliveryID: deliveryID})
	if err != nil {
		return nil, fmt.Errorf("worker: marshal task payload: %w", err)
	}
	return asynq.NewTask(TypeWebhookDeliver, raw), nil
}

func parseDeliverPayload(raw []byte) (string, error) {
	var p deliverPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("worker: decode task payload: %w", err)
	}
	if p.DeliveryID == "" {
		return "", fmt.Errorf("worker: task payload missing delivery_id")
	}
	return p.DeliveryID, nil
}
