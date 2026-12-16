package service

import (
	"context"
	"errors"
	"testing"

	"paywave/internal/domain"
	"paywave/internal/payment/sandbox"
)

type fakeBankRepo struct {
	params domain.ProcessBankCreditParams
	result domain.BankCreditResult
	err    error
	calls  int
}

func (f *fakeBankRepo) ProcessBankCredit(_ context.Context, p domain.ProcessBankCreditParams) (domain.BankCreditResult, error) {
	f.calls++
	f.params = p
	return f.result, f.err
}

func signedInput(t *testing.T, p *sandbox.Provider) BankCreditInput {
	t.Helper()
	raw := []byte(`{"session_id":"sess-1","virtual_account_number":"0123456789","amount_kobo":250000,"currency":"NGN"}`)
	return BankCreditInput{
		SessionID:            "sess-1",
		VirtualAccountNumber: "0123456789",
		AmountKobo:           250000,
		Currency:             "NGN",
		RawPayload:           raw,
		Signature:            p.SignPayload(raw),
	}
}

func TestProcessBankCreditVerifiesSignature(t *testing.T) {
	prov, err := sandbox.New("bank-secret")
	if err != nil {
		t.Fatalf("sandbox.New: %v", err)
	}
	repo := &fakeBankRepo{result: domain.BankCreditResult{Status: domain.BankCreditProcessed, Reference: "paywave_txn_x"}}
	svc := NewBankWebhookService(repo, prov, nil, nil)

	// Valid signature reaches the repository with provider stamped.
	result, err := svc.ProcessBankCredit(context.Background(), signedInput(t, prov))
	if err != nil {
		t.Fatalf("ProcessBankCredit: %v", err)
	}
	if result.Status != domain.BankCreditProcessed || result.Reference != "paywave_txn_x" {
		t.Fatalf("result = %+v", result)
	}
	if repo.params.Provider != "sandbox" || repo.params.SessionID != "sess-1" {
		t.Errorf("repo params = %+v", repo.params)
	}

	// Tampered signature: rejected before any repository call.
	bad := signedInput(t, prov)
	bad.Signature = prov.SignPayload([]byte(`{"tampered":true}`))
	callsBefore := repo.calls
	if _, err := svc.ProcessBankCredit(context.Background(), bad); !errors.Is(err, ErrInvalidBankSignature) {
		t.Fatalf("bad-signature err = %v, want ErrInvalidBankSignature", err)
	}
	if repo.calls != callsBefore {
		t.Error("repository called despite invalid signature")
	}

	// Missing signature likewise.
	bad.Signature = ""
	if _, err := svc.ProcessBankCredit(context.Background(), bad); !errors.Is(err, ErrInvalidBankSignature) {
		t.Fatalf("missing-signature err = %v, want ErrInvalidBankSignature", err)
	}
}

func TestProcessBankCreditValidation(t *testing.T) {
	prov, _ := sandbox.New("bank-secret")
	repo := &fakeBankRepo{}
	svc := NewBankWebhookService(repo, prov, nil, nil)

	cases := []struct {
		name   string
		mutate func(in *BankCreditInput)
	}{
		{"no session", func(in *BankCreditInput) { in.SessionID = "" }},
		{"no va", func(in *BankCreditInput) { in.VirtualAccountNumber = "" }},
		{"zero amount", func(in *BankCreditInput) { in.AmountKobo = 0 }},
		{"wrong currency", func(in *BankCreditInput) { in.Currency = "USD" }},
		{"array payload", func(in *BankCreditInput) { in.RawPayload = []byte(`[1,2]`) }},
		{"empty payload", func(in *BankCreditInput) { in.RawPayload = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := signedInput(t, prov)
			tc.mutate(&in)
			// Re-sign after mutation so only validation can reject.
			in.Signature = prov.SignPayload(in.RawPayload)
			if _, err := svc.ProcessBankCredit(context.Background(), in); !errors.Is(err, ErrInvalidBankPayload) {
				t.Fatalf("err = %v, want ErrInvalidBankPayload", err)
			}
		})
	}
	if repo.calls != 0 {
		t.Errorf("repository called %d times on invalid payloads, want 0", repo.calls)
	}
}
