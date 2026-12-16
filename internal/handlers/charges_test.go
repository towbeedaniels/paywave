package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"paywave/internal/domain"
	"paywave/internal/service"
)

type fakeChargeService struct {
	result service.ChargeResult
	err    error
	txn    domain.Transaction
	lastIn service.InitializeChargeInput
}

func (f *fakeChargeService) InitializeCharge(_ context.Context, _ domain.Principal, in service.InitializeChargeInput) (service.ChargeResult, error) {
	f.lastIn = in
	if f.err != nil {
		return service.ChargeResult{}, f.err
	}
	return f.result, nil
}

func (f *fakeChargeService) GetTransaction(_ context.Context, _ domain.Principal, reference string) (domain.Transaction, error) {
	if f.err != nil {
		return domain.Transaction{}, f.err
	}
	return f.txn, nil
}

func strPtr(s string) *string { return &s }

func sampleTxn() domain.Transaction {
	return domain.Transaction{
		ID:                     "txn-1",
		MerchantID:             "merchant-1",
		Reference:              "paywave_txn_abc",
		AmountKobo:             250000,
		Currency:               "NGN",
		Status:                 domain.TransactionPending,
		Channel:                domain.ChannelVirtualAccount,
		VirtualAccountNumber:   strPtr("0123456789"),
		VirtualAccountBankName: strPtr("Paywave Sandbox Bank"),
		VirtualAccountName:     strPtr("Adaeze Obi"),
		ProviderReference:      strPtr("sandbox_xyz"),
	}
}

func withPrincipal(req *http.Request) *http.Request {
	return req.WithContext(domain.WithPrincipal(req.Context(), domain.Principal{
		MerchantID: "merchant-1", APIKeyID: "key-1", KeyType: domain.APIKeyTest,
	}))
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestInitializeChargeHandler(t *testing.T) {
	fake := &fakeChargeService{result: service.ChargeResult{Transaction: sampleTxn()}}
	h := NewChargeHandler(fake, nil)

	body := `{"amount_kobo":250000,"currency":"NGN","customer_email":"ada@example.ng","customer_name":"Adaeze Obi","metadata":{"order_id":"42"}}`
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/v1/charges/initialize", strings.NewReader(body)))
	req.Header.Set("Idempotency-Key", "checkout-1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	h.Initialize(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeBody(t, rec)
	if resp["status"] != true || resp["message"] != "charge initialized" {
		t.Errorf("envelope = %v/%v", resp["status"], resp["message"])
	}
	data := resp["data"].(map[string]any)
	if data["reference"] != "paywave_txn_abc" || data["amount_kobo"] != float64(250000) || data["status"] != "pending" {
		t.Errorf("data = %v", data)
	}
	va := data["virtual_account"].(map[string]any)
	if va["account_number"] != "0123456789" || va["bank_name"] != "Paywave Sandbox Bank" {
		t.Errorf("virtual_account = %v", va)
	}
	if fake.lastIn.IdempotencyKey != "checkout-1" || fake.lastIn.AmountKobo != 250000 {
		t.Errorf("service input = %+v", fake.lastIn)
	}
}

func TestInitializeChargeHandlerErrors(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		err        error
		principal  bool
		wantStatus int
	}{
		{"invalid json", `{`, nil, true, http.StatusBadRequest},
		{"float amount", `{"amount_kobo":25.5,"currency":"NGN"}`, nil, true, http.StatusBadRequest},
		{"validation", `{"amount_kobo":100,"currency":"NGN"}`, service.ErrValidation, true, http.StatusBadRequest},
		{"duplicate merchant ref", `{"amount_kobo":100,"currency":"NGN"}`, service.ErrDuplicateMerchantReference, true, http.StatusConflict},
		{"idempotency mismatch", `{"amount_kobo":100,"currency":"NGN"}`, service.ErrIdempotencyMismatch, true, http.StatusConflict},
		{"idempotency in progress", `{"amount_kobo":100,"currency":"NGN"}`, service.ErrIdempotencyInProgress, true, http.StatusConflict},
		{"provider down", `{"amount_kobo":100,"currency":"NGN"}`, service.ErrProviderUnavailable, true, http.StatusBadGateway},
		{"no principal", `{"amount_kobo":100,"currency":"NGN"}`, nil, false, http.StatusUnauthorized},
		{"unexpected", `{"amount_kobo":100,"currency":"NGN"}`, errors.New("boom"), true, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeChargeService{err: tc.err}
			h := NewChargeHandler(fake, nil)
			req := httptest.NewRequest(http.MethodPost, "/v1/charges/initialize", strings.NewReader(tc.body))
			if tc.principal {
				req = withPrincipal(req)
			}
			rec := httptest.NewRecorder()
			h.Initialize(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if resp := decodeBody(t, rec); resp["status"] != false {
				t.Errorf("envelope status = %v, want false", resp["status"])
			}
		})
	}
}

func TestGetTransactionHandler(t *testing.T) {
	fake := &fakeChargeService{txn: sampleTxn()}
	h := NewChargeHandler(fake, nil)

	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("reference", "paywave_txn_abc")
	req := httptest.NewRequest(http.MethodGet, "/v1/transactions/paywave_txn_abc", nil)
	req = req.WithContext(context.WithValue(domain.WithPrincipal(req.Context(), domain.Principal{MerchantID: "merchant-1"}), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()

	h.GetTransaction(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["reference"] != "paywave_txn_abc" {
		t.Errorf("data = %v", data)
	}

	fake.err = domain.ErrNotFound
	rec = httptest.NewRecorder()
	h.GetTransaction(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("not-found status = %d, want 404", rec.Code)
	}
}
