package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"paywave/internal/domain"
	"paywave/internal/signing"
)

type fakeDeliveryRepo struct {
	delivery   domain.WebhookDelivery
	getErr     error
	recordErr  error
	lastParams domain.RecordDeliveryAttemptParams
	lastID     string
	records    int
}

func (f *fakeDeliveryRepo) GetWebhookDelivery(_ context.Context, id string) (domain.WebhookDelivery, error) {
	f.lastID = id
	if f.getErr != nil {
		return domain.WebhookDelivery{}, f.getErr
	}
	return f.delivery, nil
}

func (f *fakeDeliveryRepo) RecordDeliveryAttempt(_ context.Context, id string, p domain.RecordDeliveryAttemptParams) error {
	f.records++
	f.lastID = id
	f.lastParams = p
	if f.recordErr != nil {
		return f.recordErr
	}
	f.delivery.Attempts++
	f.delivery.Status = p.Status
	return nil
}

func (f *fakeDeliveryRepo) ListDuePendingDeliveries(_ context.Context, _ int) ([]domain.WebhookDelivery, error) {
	return nil, nil
}

func strPtrV(s string) *string { return &s }

func pendingDelivery(endpoint string, attempts int) domain.WebhookDelivery {
	return domain.WebhookDelivery{
		ID:            "delivery-1",
		MerchantID:    "merchant-1",
		EventType:     "charge.success",
		Endpoint:      endpoint,
		Payload:       []byte(`{"event":"charge.success"}`),
		Status:        domain.WebhookDeliveryPending,
		Attempts:      attempts,
		WebhookSecret: strPtrV("whsec_test_secret"),
	}
}

func TestDeliverSuccessSignsAndRecords(t *testing.T) {
	var gotSig, gotEvent, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get("X-Gateway-Signature")
		gotEvent = r.Header.Get("X-Gateway-Event")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	repo := &fakeDeliveryRepo{delivery: pendingDelivery(srv.URL+"/hook", 0)}
	svc := NewWebhookDeliveryService(repo, srv.Client(), nil)

	if err := svc.Deliver(context.Background(), "delivery-1"); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if gotEvent != "charge.success" || gotBody != `{"event":"charge.success"}` {
		t.Errorf("receiver saw event=%q body=%q", gotEvent, gotBody)
	}
	if !signing.Verify([]byte(gotBody), "whsec_test_secret", gotSig) {
		t.Errorf("signature header %q does not verify against payload+secret", gotSig)
	}
	p := repo.lastParams
	if p.Status != domain.WebhookDeliverySuccess || p.ResponseCode == nil || *p.ResponseCode != 200 || p.DeliveredAt == nil || p.NextAttemptAt != nil {
		t.Fatalf("recorded params = %+v", p)
	}
}

func TestDeliverFailureSchedulesRetryThenExhausts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	repo := &fakeDeliveryRepo{delivery: pendingDelivery(srv.URL, 0)}
	svc := NewWebhookDeliveryService(repo, srv.Client(), nil)

	// Attempt 1: still pending, retry scheduled ~30s out.
	before := time.Now()
	if err := svc.Deliver(context.Background(), "delivery-1"); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	p := repo.lastParams
	if p.Status != domain.WebhookDeliveryPending || p.NextAttemptAt == nil {
		t.Fatalf("attempt1 params = %+v", p)
	}
	if d := p.NextAttemptAt.Sub(before); d < 20*time.Second || d > 40*time.Second {
		t.Errorf("retry delay = %v, want ~30s", d)
	}
	if p.ResponseCode == nil || *p.ResponseCode != 500 || p.Error == "" {
		t.Errorf("attempt1 code/error = %v/%q", p.ResponseCode, p.Error)
	}

	// Final attempt: permanently failed, no further schedule.
	repo.delivery.Attempts = MaxDeliveryAttempts - 1
	if err := svc.Deliver(context.Background(), "delivery-1"); err != nil {
		t.Fatalf("Deliver final: %v", err)
	}
	p = repo.lastParams
	if p.Status != domain.WebhookDeliveryFailed || p.NextAttemptAt != nil {
		t.Fatalf("final params = %+v", p)
	}
}

func TestDeliverSkipsTerminalAndMissingSecret(t *testing.T) {
	repo := &fakeDeliveryRepo{delivery: pendingDelivery("http://127.0.0.1:1/hook", 0)}
	repo.delivery.Status = domain.WebhookDeliverySuccess
	svc := NewWebhookDeliveryService(repo, nil, nil)
	if err := svc.Deliver(context.Background(), "delivery-1"); err != nil {
		t.Fatalf("Deliver terminal: %v", err)
	}
	if repo.records != 0 {
		t.Errorf("terminal delivery recorded %d attempts, want 0", repo.records)
	}

	// Missing secret: permanent failure, no HTTP attempt made.
	repo.delivery = pendingDelivery("http://127.0.0.1:1/hook", 1)
	repo.delivery.WebhookSecret = nil
	repo.records = 0
	if err := svc.Deliver(context.Background(), "delivery-1"); err != nil {
		t.Fatalf("Deliver no-secret: %v", err)
	}
	if repo.lastParams.Status != domain.WebhookDeliveryFailed {
		t.Errorf("no-secret status = %q, want failed", repo.lastParams.Status)
	}
}

func TestDeliverInfraErrorsPropagate(t *testing.T) {
	repo := &fakeDeliveryRepo{getErr: errors.New("db down")}
	svc := NewWebhookDeliveryService(repo, nil, nil)
	if err := svc.Deliver(context.Background(), "delivery-1"); err == nil {
		t.Fatal("expected error on load failure")
	}

	// Not-found is a dropped task, not an error.
	repo.getErr = domain.ErrNotFound
	if err := svc.Deliver(context.Background(), "delivery-1"); err != nil {
		t.Fatalf("not-found err = %v, want nil", err)
	}
}

func TestRetryDelaySchedule(t *testing.T) {
	want := []time.Duration{30 * time.Second, 2 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}
	for i, w := range want {
		if got := retryDelay(i + 1); got != w {
			t.Errorf("retryDelay(%d) = %v, want %v", i+1, got, w)
		}
	}
	if got := retryDelay(99); got != 6*time.Hour {
		t.Errorf("retryDelay(99) = %v, want clamp to 6h", got)
	}
}
