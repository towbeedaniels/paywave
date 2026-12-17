package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"paywave/internal/domain"
	"paywave/internal/service"
)

type fakeSelfService struct {
	profileResult domain.Merchant
	profileErr    error

	rotateResult service.IssueAPIKeyResult
	rotateErr    error
	rotateID     string

	webhookResult domain.Merchant
	webhookErr    error
	webhookID     string

	summaryResult domain.MerchantSummary
	summaryErr    error
	summaryID     string

	deliveriesResult []domain.WebhookDelivery
	deliveriesErr    error
	deliveriesID     string
	deliveriesLimit  int
	deliveriesOffset int
}

func (f *fakeSelfService) GetProfile(_ context.Context, merchantID string) (domain.Merchant, error) {
	return f.profileResult, f.profileErr
}

func (f *fakeSelfService) RotateAPIKey(_ context.Context, merchantID string) (service.IssueAPIKeyResult, error) {
	f.rotateID = merchantID
	return f.rotateResult, f.rotateErr
}

func (f *fakeSelfService) UpdateWebhookURL(_ context.Context, merchantID string, webhookURL *string) (domain.Merchant, error) {
	f.webhookID = merchantID
	return f.webhookResult, f.webhookErr
}

func (f *fakeSelfService) GetSummary(_ context.Context, merchantID string) (domain.MerchantSummary, error) {
	f.summaryID = merchantID
	return f.summaryResult, f.summaryErr
}

func (f *fakeSelfService) ListWebhookDeliveries(_ context.Context, merchantID string, limit, offset int) ([]domain.WebhookDelivery, error) {
	f.deliveriesID = merchantID
	f.deliveriesLimit = limit
	f.deliveriesOffset = offset
	return f.deliveriesResult, f.deliveriesErr
}

func TestGetProfileHandler(t *testing.T) {
	whsec := "whsec_test_secret"
	merchant := domain.Merchant{
		ID:            "m-1",
		BusinessName:  "Ada Ventures",
		Email:         "ada@example.ng",
		WebhookURL:    strPtr("https://example.ng/hooks"),
		WebhookSecret: &whsec,
		Status:        domain.MerchantActive,
	}
	fake := &fakeSelfService{profileResult: merchant}
	h := NewSelfHandler(fake, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req = withPrincipal(req)
	rec := httptest.NewRecorder()
	h.GetProfile(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["id"] != "m-1" {
		t.Errorf("data.id = %v, want m-1", data["id"])
	}
	if _, leaked := data["webhook_secret"]; leaked {
		t.Error("webhook_secret leaked in profile response")
	}
	if _, ok := data["has_webhook_secret"]; !ok {
		t.Error("has_webhook_secret missing from profile response")
	}
}

func TestGetProfileHandlerErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"not found", domain.ErrNotFound, http.StatusNotFound},
		{"unexpected", errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSelfService{profileErr: tc.err}
			h := NewSelfHandler(fake, nil)
			req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
			req = withPrincipal(req)
			rec := httptest.NewRecorder()
			h.GetProfile(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestRotateAPIKeyHandler(t *testing.T) {
	fake := &fakeSelfService{rotateResult: service.IssueAPIKeyResult{
		APIKey:    domain.APIKey{ID: "key-new", KeyPrefix: "sk_test_abcd1234"},
		Plaintext: "sk_test_newplain",
	}}
	h := NewSelfHandler(fake, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/me/api-keys", nil)
	req = withPrincipal(req)
	rec := httptest.NewRecorder()
	h.RotateAPIKey(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["api_key"] != "sk_test_newplain" {
		t.Errorf("data.api_key = %v, want plaintext", data["api_key"])
	}
	if fake.rotateID != "merchant-1" {
		t.Errorf("rotate id = %q, want merchant-1", fake.rotateID)
	}

	fake.rotateErr = errors.New("db down")
	rec = httptest.NewRecorder()
	h.RotateAPIKey(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected status = %d, want 500", rec.Code)
	}
}

func TestUpdateWebhookURLHandler(t *testing.T) {
	merchant := domain.Merchant{ID: "m-1", WebhookURL: strPtr("https://example.ng/hooks")}
	fake := &fakeSelfService{webhookResult: merchant}
	h := NewSelfHandler(fake, nil)

	body := `{"webhook_url":"https://example.ng/new-hooks"}`
	req := httptest.NewRequest(http.MethodPatch, "/v1/me/webhook-url", strings.NewReader(body))
	req = withPrincipal(req)
	rec := httptest.NewRecorder()
	h.UpdateWebhookURL(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if fake.webhookID != "merchant-1" {
		t.Errorf("webhook id = %q, want merchant-1", fake.webhookID)
	}

	// Clear webhook URL.
	body = `{"webhook_url":null}`
	req = httptest.NewRequest(http.MethodPatch, "/v1/me/webhook-url", strings.NewReader(body))
	req = withPrincipal(req)
	rec = httptest.NewRecorder()
	h.UpdateWebhookURL(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear status = %d; body=%s", rec.Code, rec.Body.String())
	}

	// Invalid JSON.
	req = httptest.NewRequest(http.MethodPatch, "/v1/me/webhook-url", strings.NewReader("{"))
	req = withPrincipal(req)
	rec = httptest.NewRecorder()
	h.UpdateWebhookURL(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json status = %d, want 400", rec.Code)
	}

	// No principal.
	req = httptest.NewRequest(http.MethodPatch, "/v1/me/webhook-url", strings.NewReader(body))
	rec = httptest.NewRecorder()
	h.UpdateWebhookURL(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no principal status = %d, want 401", rec.Code)
	}
}

func TestGetSummaryHandler(t *testing.T) {
	fake := &fakeSelfService{summaryResult: domain.MerchantSummary{
		PayableBalanceKobo: 150000,
		TotalVolumeKobo:    250000,
		TotalFeesKobo:      3750,
		StatusCounts: map[string]int64{
			"success": 1,
			"pending": 2,
		},
	}}
	h := NewSelfHandler(fake, nil)

	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/v1/me/summary", nil))
	rec := httptest.NewRecorder()
	h.GetSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if toInt64(data["payable_balance_kobo"]) != 150000 {
		t.Errorf("payable_balance_kobo = %v, want 150000", data["payable_balance_kobo"])
	}
	if toInt64(data["total_volume_kobo"]) != 250000 {
		t.Errorf("total_volume_kobo = %v, want 250000", data["total_volume_kobo"])
	}
	if toInt64(data["total_fees_kobo"]) != 3750 {
		t.Errorf("total_fees_kobo = %v, want 3750", data["total_fees_kobo"])
	}
	if fake.summaryID != "merchant-1" {
		t.Errorf("summary id = %q, want merchant-1", fake.summaryID)
	}
}

func TestGetSummaryHandlerErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"unexpected", errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSelfService{summaryErr: tc.err}
			h := NewSelfHandler(fake, nil)
			req := withPrincipal(httptest.NewRequest(http.MethodGet, "/v1/me/summary", nil))
			rec := httptest.NewRecorder()
			h.GetSummary(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestListWebhookDeliveriesHandler(t *testing.T) {
	fake := &fakeSelfService{deliveriesResult: []domain.WebhookDelivery{
		{ID: "d-1", EventType: "charge.success", Endpoint: "https://example.ng/hooks", Status: domain.WebhookDeliverySuccess, Attempts: 1},
		{ID: "d-2", EventType: "charge.success", Endpoint: "https://example.ng/hooks", Status: domain.WebhookDeliveryPending, Attempts: 3},
	}}
	h := NewSelfHandler(fake, nil)

	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/v1/me/webhook-deliveries?limit=2&offset=0", nil))
	rec := httptest.NewRecorder()
	h.ListWebhookDeliveries(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	deliveries := data["deliveries"].([]any)
	if len(deliveries) != 2 {
		t.Fatalf("deliveries len = %d, want 2", len(deliveries))
	}
	if deliveries[0].(map[string]any)["id"] != "d-1" {
		t.Errorf("first delivery id = %v, want d-1", deliveries[0])
	}
	if fake.deliveriesID != "merchant-1" {
		t.Errorf("deliveries id = %q, want merchant-1", fake.deliveriesID)
	}
	if fake.deliveriesLimit != 2 {
		t.Errorf("deliveries limit = %d, want 2", fake.deliveriesLimit)
	}
	if fake.deliveriesOffset != 0 {
		t.Errorf("deliveries offset = %d, want 0", fake.deliveriesOffset)
	}
}

func TestListWebhookDeliveriesHandlerDefaults(t *testing.T) {
	fake := &fakeSelfService{}
	h := NewSelfHandler(fake, nil)

	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/v1/me/webhook-deliveries", nil))
	rec := httptest.NewRecorder()
	h.ListWebhookDeliveries(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if fake.deliveriesLimit != 50 {
		t.Errorf("default limit = %d, want 50", fake.deliveriesLimit)
	}
	if fake.deliveriesOffset != 0 {
		t.Errorf("default offset = %d, want 0", fake.deliveriesOffset)
	}
}

func TestListWebhookDeliveriesHandlerErrors(t *testing.T) {
	fake := &fakeSelfService{deliveriesErr: errors.New("db down")}
	h := NewSelfHandler(fake, nil)

	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/v1/me/webhook-deliveries", nil))
	rec := httptest.NewRecorder()
	h.ListWebhookDeliveries(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
	}
}

func TestListWebhookDeliveriesHandlerNoPrincipal(t *testing.T) {
	fake := &fakeSelfService{}
	h := NewSelfHandler(fake, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/me/webhook-deliveries", nil)
	rec := httptest.NewRecorder()
	h.ListWebhookDeliveries(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// toInt64 converts a JSON-decoded number (float64) to int64 for assertions.
func toInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	default:
		return 0
	}
}
