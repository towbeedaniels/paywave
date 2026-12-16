package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"paywave/internal/domain"
	"paywave/internal/payment/sandbox"
	"paywave/internal/service"
)

type fakeBankService struct {
	result domain.BankCreditResult
	err    error
	lastIn service.BankCreditInput
}

func (f *fakeBankService) ProcessBankCredit(_ context.Context, in service.BankCreditInput) (domain.BankCreditResult, error) {
	f.lastIn = in
	return f.result, f.err
}

func TestProcessBankWebhookHandler(t *testing.T) {
	prov, _ := sandbox.New("bank-secret")
	raw := []byte(`{"session_id":"sess-9","virtual_account_number":"0123456789","amount_kobo":250000,"currency":"NGN","narration":"transfer"}`)

	fake := &fakeBankService{result: domain.BankCreditResult{
		Status: domain.BankCreditProcessed, Reference: "paywave_txn_abc",
		ExpectedKobo: 250000, ReceivedKobo: 250000,
	}}
	h := NewBankWebhookHandler(fake, nil)

	req := httptest.NewRequest(http.MethodPost, "/internal/webhooks/bank", strings.NewReader(string(raw)))
	req.Header.Set(SignatureHeader, prov.SignPayload(raw))
	rec := httptest.NewRecorder()
	h.ProcessBankWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data := body["data"].(map[string]any)
	if data["status"] != "processed" || data["reference"] != "paywave_txn_abc" || data["amount_kobo"] != float64(250000) {
		t.Errorf("data = %v", data)
	}
	// Raw bytes and signature reach the service untouched.
	if string(fake.lastIn.RawPayload) != string(raw) || fake.lastIn.Signature == "" {
		t.Errorf("service input raw/sig mismatch: %q sig=%q", fake.lastIn.RawPayload, fake.lastIn.Signature)
	}
}

func TestProcessBankWebhookHandlerErrors(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		err        error
		wantStatus int
	}{
		{"malformed json", `{`, nil, http.StatusBadRequest},
		{"bad signature", `{"session_id":"s","virtual_account_number":"1","amount_kobo":1}`, service.ErrInvalidBankSignature, http.StatusUnauthorized},
		{"invalid payload", `{"session_id":"s"}`, service.ErrInvalidBankPayload, http.StatusBadRequest},
		{"unexpected", `{"session_id":"s","virtual_account_number":"1","amount_kobo":1}`, errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewBankWebhookHandler(&fakeBankService{err: tc.err}, nil)
			req := httptest.NewRequest(http.MethodPost, "/internal/webhooks/bank", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.ProcessBankWebhook(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}

	// Mismatch outcomes are still acked 200 with mismatch detail.
	fake := &fakeBankService{result: domain.BankCreditResult{
		Status: domain.BankCreditMismatch, Reference: "paywave_txn_m",
		ExpectedKobo: 250000, ReceivedKobo: 100,
	}}
	h := NewBankWebhookHandler(fake, nil)
	req := httptest.NewRequest(http.MethodPost, "/internal/webhooks/bank",
		strings.NewReader(`{"session_id":"s2","virtual_account_number":"0123456789","amount_kobo":100,"currency":"NGN"}`))
	rec := httptest.NewRecorder()
	h.ProcessBankWebhook(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mismatch status = %d; body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	data := body["data"].(map[string]any)
	if data["status"] != "mismatch" || data["expected_kobo"] != float64(250000) || data["amount_kobo"] != float64(100) {
		t.Errorf("mismatch data = %v", data)
	}
}
