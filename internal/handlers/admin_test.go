package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"paywave/internal/domain"
	"paywave/internal/service"
)

type fakeAdminService struct {
	createResult service.CreateMerchantResult
	createErr    error
	createdInput service.CreateMerchantInput

	issueResult service.IssueAPIKeyResult
	issueErr    error
	issuedID    string

	getResult domain.Merchant
	getErr    error

	updateResult  domain.Merchant
	updateErr     error
	updatedID     string
	updatedStatus domain.MerchantStatus
}

func (f *fakeAdminService) CreateMerchant(_ context.Context, in service.CreateMerchantInput) (service.CreateMerchantResult, error) {
	f.createdInput = in
	return f.createResult, f.createErr
}

func (f *fakeAdminService) IssueAPIKey(_ context.Context, merchantID string, _ service.IssueAPIKeyInput) (service.IssueAPIKeyResult, error) {
	f.issuedID = merchantID
	return f.issueResult, f.issueErr
}

func (f *fakeAdminService) GetMerchant(_ context.Context, _ string) (domain.Merchant, error) {
	return f.getResult, f.getErr
}

func (f *fakeAdminService) UpdateMerchantStatus(_ context.Context, merchantID string, status domain.MerchantStatus) (domain.Merchant, error) {
	f.updatedID = merchantID
	f.updatedStatus = status
	return f.updateResult, f.updateErr
}

func ctxWithMerchantID(r *http.Request, id string) *http.Request {
	chiCtx := chi.NewRouteContext()
	chiCtx.URLParams.Add("merchant_id", id)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, chiCtx))
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response not JSON: %v (%s)", err, rec.Body.String())
	}
	return body
}

func sampleMerchant() domain.Merchant {
	whsec := "whsec_test_secret"
	return domain.Merchant{
		ID:            "11111111-1111-4111-8111-111111111111",
		BusinessName:  "Ada Ventures",
		Email:         "ada@example.ng",
		FeeBps:        150,
		WebhookURL:    ptr("https://example.ng/hooks"),
		WebhookSecret: &whsec,
		Status:        domain.MerchantActive,
		CreatedAt:     time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
		UpdatedAt:     time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
	}
}

func ptr(s string) *string { return &s }

func TestCreateMerchant201ShowsCredentialsOnce(t *testing.T) {
	fake := &fakeAdminService{createResult: service.CreateMerchantResult{
		Merchant:        sampleMerchant(),
		APIKey:          domain.APIKey{ID: "key-1"},
		APIKeyPlaintext: "sk_test_plaintext",
		WebhookSecret:   "whsec_test_secret",
	}}
	h := NewAdminHandler(fake, nil)

	body := `{"business_name":"Ada Ventures","email":"ada@example.ng","webhook_url":"https://example.ng/hooks"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchants", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.CreateMerchant(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope(t, rec)["data"].(map[string]any)
	if data["api_key"] != "sk_test_plaintext" {
		t.Errorf("data.api_key = %v, want plaintext shown once", data["api_key"])
	}
	if data["webhook_secret"] != "whsec_test_secret" {
		t.Errorf("data.webhook_secret = %v, want secret shown once", data["webhook_secret"])
	}
	if data["fee_bps"] != float64(150) {
		t.Errorf("data.fee_bps = %v, want 150", data["fee_bps"])
	}
	if fake.createdInput.Email != "ada@example.ng" || fake.createdInput.FeeBps != nil {
		t.Errorf("input passthrough wrong: %+v", fake.createdInput)
	}
}

func TestCreateMerchantErrors(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		svcErr     error
		wantStatus int
	}{
		{"malformed json", `{`, nil, http.StatusBadRequest},
		{"unknown field", `{"business_name":"Co","email":"a@b.ng","surprise":1}`, nil, http.StatusBadRequest},
		{"validation", `{"business_name":"Co","email":"a@b.ng"}`, fmt.Errorf("%w: email is invalid", service.ErrValidation), http.StatusBadRequest},
		{"duplicate email", `{"business_name":"Co","email":"a@b.ng"}`, domain.ErrMerchantEmailExists, http.StatusConflict},
		{"unexpected", `{"business_name":"Co","email":"a@b.ng"}`, errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewAdminHandler(&fakeAdminService{createErr: tc.svcErr}, nil)
			req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchants", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.CreateMerchant(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestIssueAPIKey201And404(t *testing.T) {
	fake := &fakeAdminService{issueResult: service.IssueAPIKeyResult{
		APIKey:    domain.APIKey{ID: "key-9", KeyPrefix: "sk_test_abcd1234", KeyType: domain.APIKeyTest, CreatedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)},
		Plaintext: "sk_test_newplain",
	}}
	h := NewAdminHandler(fake, nil)

	req := ctxWithMerchantID(httptest.NewRequest(http.MethodPost, "/v1/admin/merchants/m-1/api-keys", strings.NewReader(`{"revoke_existing":true}`)), "m-1")
	rec := httptest.NewRecorder()
	h.IssueAPIKey(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope(t, rec)["data"].(map[string]any)
	if data["api_key"] != "sk_test_newplain" || data["key_prefix"] != "sk_test_abcd1234" {
		t.Errorf("unexpected data: %v", data)
	}
	if fake.issuedID != "m-1" {
		t.Errorf("merchant id passthrough = %q, want m-1", fake.issuedID)
	}

	fake.issueErr = fmt.Errorf("service: issue api key: %w", domain.ErrNotFound)
	rec = httptest.NewRecorder()
	h.IssueAPIKey(rec, ctxWithMerchantID(httptest.NewRequest(http.MethodPost, "/v1/admin/merchants/nope/api-keys", strings.NewReader(`{}`)), "nope"))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown merchant status = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
}

func TestGetMerchantOmitsSecret(t *testing.T) {
	h := NewAdminHandler(&fakeAdminService{getResult: sampleMerchant()}, nil)
	req := ctxWithMerchantID(httptest.NewRequest(http.MethodGet, "/v1/admin/merchants/m-1", nil), "m-1")
	rec := httptest.NewRecorder()
	h.GetMerchant(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope(t, rec)["data"].(map[string]any)
	if _, leaked := data["webhook_secret"]; leaked {
		t.Errorf("webhook_secret leaked in GET response: %v", data)
	}
	if data["has_webhook_secret"] != true {
		t.Errorf("has_webhook_secret = %v, want true", data["has_webhook_secret"])
	}
	if strings.Contains(rec.Body.String(), "whsec_test_secret") {
		t.Errorf("secret value appeared in response body")
	}
}

func TestUpdateMerchantStatus200AndSuspend(t *testing.T) {
	whsec := "whsec_test_secret"
	fake := &fakeAdminService{updateResult: domain.Merchant{
		ID:            "11111111-1111-4111-8111-111111111111",
		BusinessName:  "Ada Ventures",
		Email:         "ada@example.ng",
		FeeBps:        150,
		WebhookURL:    ptr("https://example.ng/hooks"),
		WebhookSecret: &whsec,
		Status:        domain.MerchantSuspended,
	}}
	h := NewAdminHandler(fake, nil)

	req := ctxWithMerchantID(httptest.NewRequest(http.MethodPatch, "/v1/admin/merchants/m-1/status",
		strings.NewReader(`{"status":"suspended"}`)), "m-1")
	rec := httptest.NewRecorder()
	h.UpdateMerchantStatus(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope(t, rec)["data"].(map[string]any)
	if data["status"] != "suspended" {
		t.Errorf("data.status = %v, want suspended", data["status"])
	}
	if fake.updatedID != "m-1" || fake.updatedStatus != domain.MerchantSuspended {
		t.Errorf("passthrough: id=%q status=%q", fake.updatedID, fake.updatedStatus)
	}
}

func TestUpdateMerchantStatusErrors(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		svcErr     error
		wantStatus int
	}{
		{"malformed json", `{`, nil, http.StatusBadRequest},
		{"unknown field", `{"status":"active","extra":1}`, nil, http.StatusBadRequest},
		{"validation", `{"status":"frozen"}`, fmt.Errorf("%w: status must be active or suspended", service.ErrValidation), http.StatusBadRequest},
		{"not found", `{"status":"suspended"}`, domain.ErrNotFound, http.StatusNotFound},
		{"unexpected", `{"status":"suspended"}`, errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewAdminHandler(&fakeAdminService{updateErr: tc.svcErr}, nil)
			req := ctxWithMerchantID(httptest.NewRequest(http.MethodPatch, "/v1/admin/merchants/m-1/status",
				strings.NewReader(tc.body)), "m-1")
			rec := httptest.NewRecorder()
			h.UpdateMerchantStatus(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}
