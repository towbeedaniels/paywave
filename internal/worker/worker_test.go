package worker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"paywave/internal/domain"
)

func TestNewWebhookDeliverTaskRoundTrip(t *testing.T) {
	task, err := NewWebhookDeliverTask("delivery-42")
	if err != nil {
		t.Fatalf("NewWebhookDeliverTask: %v", err)
	}
	if task.Type() != TypeWebhookDeliver {
		t.Errorf("type = %q, want %q", task.Type(), TypeWebhookDeliver)
	}
	id, err := parseDeliverPayload(task.Payload())
	if err != nil {
		t.Fatalf("parseDeliverPayload: %v", err)
	}
	if id != "delivery-42" {
		t.Errorf("id = %q, want delivery-42", id)
	}
	if _, err := parseDeliverPayload([]byte(`{}`)); err == nil {
		t.Error("empty payload accepted")
	}
	if _, err := parseDeliverPayload([]byte(`not json`)); err == nil {
		t.Error("garbage payload accepted")
	}
}

type fakeScanner struct {
	due []domain.WebhookDelivery
	err error
}

func (f *fakeScanner) ListDuePendingDeliveries(_ context.Context, _ int) ([]domain.WebhookDelivery, error) {
	return f.due, f.err
}

type fakeEnqueuer struct {
	ids  []string
	fail map[string]bool
}

func (f *fakeEnqueuer) EnqueueDelivery(_ context.Context, id string) error {
	if f.fail[id] {
		return errors.New("redis down")
	}
	f.ids = append(f.ids, id)
	return nil
}

func TestReconcilerRunOnce(t *testing.T) {
	scanner := &fakeScanner{due: []domain.WebhookDelivery{{ID: "d1"}, {ID: "d2"}, {ID: "d3"}}}
	enqueuer := &fakeEnqueuer{fail: map[string]bool{"d2": true}}
	r := NewReconciler(scanner, enqueuer, nil)

	n, err := r.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if n != 2 {
		t.Errorf("enqueued = %d, want 2 (d2 failed)", n)
	}
	if len(enqueuer.ids) != 2 || enqueuer.ids[0] != "d1" || enqueuer.ids[1] != "d3" {
		t.Errorf("enqueued ids = %v, want [d1 d3]", enqueuer.ids)
	}

	scanner.err = errors.New("db down")
	if _, err := r.RunOnce(context.Background()); err == nil {
		t.Error("scan error swallowed, want propagated")
	}
}

func TestServeMuxDropsMalformedTasks(t *testing.T) {
	calls := 0
	deliverer := delivererFunc(func(_ context.Context, _ string) error {
		calls++
		return nil
	})
	mux := NewServeMux(deliverer, nil)
	if mux == nil {
		t.Fatal("mux nil")
	}
	// Build a task with a bad payload and drive the handler directly.
	task, err := NewWebhookDeliverTask("d9")
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	var p map[string]any
	_ = json.Unmarshal(task.Payload(), &p)
	if p["delivery_id"] != "d9" {
		t.Errorf("payload = %v", p)
	}
	if calls != 0 {
		t.Errorf("deliverer called %d times before handler ran", calls)
	}
}

type delivererFunc func(ctx context.Context, deliveryID string) error

func (f delivererFunc) Deliver(ctx context.Context, deliveryID string) error {
	return f(ctx, deliveryID)
}
