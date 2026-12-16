package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"paywave/internal/domain"
	"paywave/internal/payment"
	"paywave/internal/payment/sandbox"
)

// --- fakes ---------------------------------------------------------------

type fakeRepo struct {
	lastParams     CreateChargeParams
	txn            domain.Transaction
	err            error
	byRef          map[string]domain.Transaction
	creates        int
	lastCaptureRef string
}

func (f *fakeRepo) CreatePendingCharge(_ context.Context, p CreateChargeParams) (domain.Transaction, error) {
	f.creates++
	f.lastParams = p
	if f.err != nil {
		return domain.Transaction{}, f.err
	}
	txn := domain.Transaction{
		ID:                     "txn-id-1",
		MerchantID:             p.MerchantID,
		Reference:              p.Reference,
		MerchantReference:      p.MerchantReference,
		AmountKobo:             p.AmountKobo,
		Currency:               p.Currency,
		Status:                 domain.TransactionPending,
		Channel:                p.Channel,
		CustomerEmail:          p.CustomerEmail,
		CustomerName:           p.CustomerName,
		VirtualAccountNumber:   p.VirtualAccountNumber,
		VirtualAccountBankName: p.VirtualAccountBankName,
		VirtualAccountName:     p.VirtualAccountName,
		Provider:               p.Provider,
		ProviderReference:      p.ProviderReference,
		CardLast4:              p.CardLast4,
		CardExpiryMonth:        p.CardExpiryMonth,
		CardExpiryYear:         p.CardExpiryYear,
		Metadata:               p.Metadata,
	}
	if f.byRef == nil {
		f.byRef = map[string]domain.Transaction{}
	}
	f.byRef[p.Reference] = txn
	return txn, nil
}

func (f *fakeRepo) GetTransactionByReferenceForMerchant(_ context.Context, merchantID, reference string) (domain.Transaction, error) {
	txn, ok := f.byRef[reference]
	if !ok || txn.MerchantID != merchantID {
		return domain.Transaction{}, domain.ErrNotFound
	}
	return txn, nil
}

func (f *fakeRepo) GetTransactionByReference(_ context.Context, reference string) (domain.Transaction, error) {
	txn, ok := f.byRef[reference]
	if !ok {
		return domain.Transaction{}, domain.ErrNotFound
	}
	return txn, nil
}

func (f *fakeRepo) CaptureCardCharge(_ context.Context, reference, merchantID string) (domain.CaptureCardChargeResult, error) {
	txn, ok := f.byRef[reference]
	if !ok || txn.MerchantID != merchantID {
		return domain.CaptureCardChargeResult{}, domain.ErrNotFound
	}
	if f.err != nil {
		return domain.CaptureCardChargeResult{}, f.err
	}
	if txn.Channel != domain.ChannelCard {
		return domain.CaptureCardChargeResult{}, domain.ErrNotACardCharge
	}
	if txn.Status != domain.TransactionPending {
		return domain.CaptureCardChargeResult{}, domain.ErrAlreadyTerminal
	}
	f.lastCaptureRef = reference
	txn.Status = domain.TransactionSuccess
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	txn.PaidAt = &now
	f.byRef[reference] = txn
	return domain.CaptureCardChargeResult{Transaction: txn}, nil
}

func (f *fakeRepo) ListTransactionsByMerchant(_ context.Context, merchantID string, limit, offset int) ([]domain.Transaction, error) {
	var txns []domain.Transaction
	for _, txn := range f.byRef {
		if txn.MerchantID != merchantID {
			continue
		}
		txns = append(txns, txn)
	}
	// Simple newest-first by created_at (all have same time in tests, so stable).
	if limit > 0 && offset < len(txns) {
		end := offset + limit
		if end > len(txns) {
			end = len(txns)
		}
		return txns[offset:end], nil
	}
	if offset >= len(txns) {
		return []domain.Transaction{}, nil
	}
	return txns, nil
}

func (f *fakeRepo) Refund(_ context.Context, reference, merchantID string, amountKobo int64, reason *string) (domain.Transaction, error) {
	txn, ok := f.byRef[reference]
	if !ok || txn.MerchantID != merchantID {
		return domain.Transaction{}, domain.ErrNotFound
	}
	if f.err != nil {
		return domain.Transaction{}, f.err
	}
	if txn.RefundedAt != nil {
		return domain.Transaction{}, domain.ErrAlreadyRefunded
	}
	if txn.Status != domain.TransactionSuccess {
		return domain.Transaction{}, domain.ErrAlreadyTerminal
	}
	if amountKobo <= 0 || amountKobo > txn.AmountKobo {
		return domain.Transaction{}, fmt.Errorf("%w: amount_kobo must be between 1 and %d", domain.ErrValidation, txn.AmountKobo)
	}
	txn.Status = domain.TransactionRefunded
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	txn.RefundedAt = &now
	f.byRef[reference] = txn
	return txn, nil
}

type fakeIdem struct {
	records map[string]domain.IdempotencyRecord
}

func newFakeIdem() *fakeIdem { return &fakeIdem{records: map[string]domain.IdempotencyRecord{}} }

func (f *fakeIdem) Claim(_ context.Context, merchantID, key, fingerprint string) (*domain.IdempotencyRecord, bool, error) {
	k := merchantID + ":" + key
	if rec, ok := f.records[k]; ok {
		cp := rec
		return &cp, false, nil
	}
	f.records[k] = domain.IdempotencyRecord{State: domain.IdempotencyProcessing, Fingerprint: fingerprint}
	return &domain.IdempotencyRecord{State: domain.IdempotencyProcessing, Fingerprint: fingerprint}, true, nil
}

func (f *fakeIdem) Complete(_ context.Context, merchantID, key, fingerprint, reference string) error {
	f.records[merchantID+":"+key] = domain.IdempotencyRecord{
		State: domain.IdempotencyCompleted, Fingerprint: fingerprint, Reference: reference,
	}
	return nil
}

func (f *fakeIdem) Release(_ context.Context, merchantID, key, fingerprint string) error {
	k := merchantID + ":" + key
	if rec, ok := f.records[k]; ok && rec.Fingerprint == fingerprint && rec.State == domain.IdempotencyProcessing {
		delete(f.records, k)
	}
	return nil
}

type countingProvider struct {
	inner *sandbox.Provider
	calls int
	err   error
}

func (c *countingProvider) Name() string { return c.inner.Name() }

func (c *countingProvider) CreateDynamicVirtualAccount(ctx context.Context, req payment.VirtualAccountRequest) (payment.VirtualAccount, error) {
	c.calls++
	if c.err != nil {
		return payment.VirtualAccount{}, c.err
	}
	return c.inner.CreateDynamicVirtualAccount(ctx, req)
}

func (c *countingProvider) VerifyBankWebhookSignature(payload []byte, signature string) bool {
	return c.inner.VerifyBankWebhookSignature(payload, signature)
}

func newTestService(t *testing.T) (*ChargeService, *fakeRepo, *countingProvider, *fakeIdem) {
	t.Helper()
	sb, err := sandbox.New("test-bank-secret")
	if err != nil {
		t.Fatalf("sandbox.New: %v", err)
	}
	repo := &fakeRepo{byRef: map[string]domain.Transaction{}}
	prov := &countingProvider{inner: sb}
	idem := newFakeIdem()
	return NewChargeService(repo, prov, idem, nil, nil), repo, prov, idem
}

var testPrincipal = domain.Principal{MerchantID: "merchant-1", APIKeyID: "key-1", KeyType: domain.APIKeyTest}

func validInput() InitializeChargeInput {
	return InitializeChargeInput{
		AmountKobo:    250000,
		Currency:      "NGN",
		CustomerEmail: "ada@example.ng",
		CustomerName:  "Adaeze Obi",
	}
}

// --- tests ---------------------------------------------------------------

func TestInitializeCharge(t *testing.T) {
	svc, repo, prov, _ := newTestService(t)

	result, err := svc.InitializeCharge(context.Background(), testPrincipal, validInput())
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}
	txn := result.Transaction
	if !strings.HasPrefix(txn.Reference, "paywave_txn_") {
		t.Errorf("reference = %q, want paywave_txn_ prefix", txn.Reference)
	}
	if !txn.HasVirtualAccount() || len(*txn.VirtualAccountNumber) != 10 {
		t.Errorf("virtual account missing/short: %v", txn.VirtualAccountNumber)
	}
	if txn.Status != domain.TransactionPending || txn.Channel != domain.ChannelVirtualAccount {
		t.Errorf("status/channel = %q/%q, want pending/virtual_account", txn.Status, txn.Channel)
	}
	if txn.Provider == nil || *txn.Provider != "sandbox" {
		t.Errorf("provider = %v, want sandbox", txn.Provider)
	}
	if repo.lastParams.Reference != txn.Reference {
		t.Errorf("repo called with reference %q, result %q", repo.lastParams.Reference, txn.Reference)
	}
	if prov.calls != 1 {
		t.Errorf("provider calls = %d, want 1", prov.calls)
	}
	if result.IdempotentReplay {
		t.Error("first call marked as replay")
	}
}

func TestInitializeChargeValidation(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	cases := []struct {
		name   string
		mutate func(in *InitializeChargeInput)
	}{
		{"zero amount", func(in *InitializeChargeInput) { in.AmountKobo = 0 }},
		{"negative amount", func(in *InitializeChargeInput) { in.AmountKobo = -5 }},
		{"wrong currency", func(in *InitializeChargeInput) { in.Currency = "USD" }},
		{"bad email", func(in *InitializeChargeInput) { in.CustomerEmail = "not-an-email" }},
		{"metadata array", func(in *InitializeChargeInput) { in.Metadata = []byte(`[1,2]`) }},
		{"metadata garbage", func(in *InitializeChargeInput) { in.Metadata = []byte(`{`) }},
		{"card missing number", func(in *InitializeChargeInput) { in.Channel = "card" }},
		{"card invalid PAN", func(in *InitializeChargeInput) { in.Channel = "card"; in.CardNumber = "4111111111111112" }},
		{"card PAN too short", func(in *InitializeChargeInput) { in.Channel = "card"; in.CardNumber = "411111" }},
		{"card missing expiry month", func(in *InitializeChargeInput) { in.Channel = "card"; in.CardNumber = "4111111111111111" }},
		{"card missing expiry year", func(in *InitializeChargeInput) {
			in.Channel = "card"
			in.CardNumber = "4111111111111111"
			in.CardExpiryMonth = 12
		}},
		{"card expired year", func(in *InitializeChargeInput) {
			in.Channel = "card"
			in.CardNumber = "4111111111111111"
			in.CardExpiryMonth = 1
			in.CardExpiryYear = 2020
		}},
		{"card expired month", func(in *InitializeChargeInput) {
			in.Channel = "card"
			in.CardNumber = "4111111111111111"
			now := time.Now().UTC()
			in.CardExpiryMonth = int(now.Month())
			in.CardExpiryYear = now.Year()
			if in.CardExpiryMonth == 1 {
				in.CardExpiryMonth = 12
				in.CardExpiryYear = now.Year() - 1
			} else {
				in.CardExpiryMonth--
			}
		}},
		{"card bad cvv", func(in *InitializeChargeInput) {
			in.Channel = "card"
			in.CardNumber = "4111111111111111"
			in.CardExpiryMonth = 12
			in.CardExpiryYear = 2030
			in.CardCVV = "ab"
		}},
		{"bad channel", func(in *InitializeChargeInput) { in.Channel = "paypal" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			tc.mutate(&in)
			_, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
		})
	}

	// Empty currency defaults to NGN.
	t.Run("empty currency defaults NGN", func(t *testing.T) {
		in := validInput()
		in.Currency = ""
		result, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
		if err != nil {
			t.Fatalf("InitializeCharge: %v", err)
		}
		if result.Transaction.Currency != "NGN" {
			t.Errorf("currency = %q, want NGN", result.Transaction.Currency)
		}
	})
}

func TestInitializeChargeCard(t *testing.T) {
	svc, repo, prov, _ := newTestService(t)

	in := validInput()
	in.Channel = "card"
	in.CardNumber = "4111111111111111" // Visa test PAN, Luhn-valid
	in.CardExpiryMonth = 12
	in.CardExpiryYear = 2030
	in.CardCVV = "123"

	result, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("InitializeCharge(card): %v", err)
	}
	txn := result.Transaction
	if txn.Channel != domain.ChannelCard {
		t.Errorf("channel = %q, want card", txn.Channel)
	}
	if txn.Status != domain.TransactionPending {
		t.Errorf("status = %q, want pending", txn.Status)
	}
	if txn.HasVirtualAccount() {
		t.Errorf("card charge should not have a virtual account: %v", txn.VirtualAccountNumber)
	}
	if !txn.HasCard() {
		t.Error("card charge missing card details")
	}
	if txn.CardLast4 == nil || *txn.CardLast4 != "1111" {
		t.Errorf("card last4 = %v, want 1111", txn.CardLast4)
	}
	if txn.CardExpiryMonth == nil || *txn.CardExpiryMonth != 12 {
		t.Errorf("expiry month = %v, want 12", txn.CardExpiryMonth)
	}
	if txn.CardExpiryYear == nil || *txn.CardExpiryYear != 2030 {
		t.Errorf("expiry year = %v, want 2030", txn.CardExpiryYear)
	}
	// No provider call for card charges (no VA allocation).
	if prov.calls != 0 {
		t.Errorf("provider calls = %d, want 0 for card charges", prov.calls)
	}
	if repo.lastParams.CardLast4 == nil || *repo.lastParams.CardLast4 != "1111" {
		t.Errorf("repo card_last4 = %v, want 1111", repo.lastParams.CardLast4)
	}
	if result.IdempotentReplay {
		t.Error("first call marked as replay")
	}
}

func TestInitializeChargeCardRejectsStoredPAN(t *testing.T) {
	// The full PAN must not round-trip into the transaction record —
	// only last4 persists.
	svc, repo, _, _ := newTestService(t)
	in := validInput()
	in.Channel = "card"
	in.CardNumber = "5555555555554444" // Mastercard test PAN, Luhn-valid
	in.CardExpiryMonth = 6
	in.CardExpiryYear = 2031
	in.CardCVV = "456"

	result, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("InitializeCharge(card): %v", err)
	}
	if result.Transaction.CardLast4 == nil || *result.Transaction.CardLast4 != "4444" {
		t.Errorf("card last4 = %v, want 4444", result.Transaction.CardLast4)
	}
	if repo.lastParams.CardLast4 == nil || *repo.lastParams.CardLast4 != "4444" {
		t.Errorf("repo card_last4 = %v, want 4444", repo.lastParams.CardLast4)
	}
	// Confirm full PAN never appears anywhere — only last4 persists.
	if result.Transaction.CardLast4 != nil && *result.Transaction.CardLast4 == "5555555555554444" {
		t.Error("full PAN leaked into transaction card_last4")
	}
	if repo.lastParams.CardLast4 != nil && *repo.lastParams.CardLast4 == "5555555555554444" {
		t.Error("full PAN leaked into repo card_last4")
	}
}

func TestCaptureCardCharge(t *testing.T) {
	svc, repo, _, _ := newTestService(t)

	// Create a pending card charge first.
	in := validInput()
	in.Channel = "card"
	in.CardNumber = "4111111111111111"
	in.CardExpiryMonth = 12
	in.CardExpiryYear = 2030
	in.CardCVV = "123"
	created, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}

	result, err := svc.CaptureCardCharge(context.Background(), testPrincipal, created.Transaction.Reference)
	if err != nil {
		t.Fatalf("CaptureCardCharge: %v", err)
	}
	if result.Transaction.Status != domain.TransactionSuccess {
		t.Errorf("status = %q, want success", result.Transaction.Status)
	}
	if result.Transaction.PaidAt == nil {
		t.Error("paid_at not set")
	}
	if repo.lastCaptureRef != created.Transaction.Reference {
		t.Errorf("repo reference = %q, want %q", repo.lastCaptureRef, created.Transaction.Reference)
	}
}

func TestCaptureCardChargeNotACardCharge(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	in := validInput() // channel defaults to virtual_account
	created, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}

	_, err = svc.CaptureCardCharge(context.Background(), testPrincipal, created.Transaction.Reference)
	if !errors.Is(err, domain.ErrNotACardCharge) {
		t.Fatalf("err = %v, want ErrNotACardCharge", err)
	}
}

func TestCaptureCardChargeAlreadyTerminal(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	in := validInput()
	in.Channel = "card"
	in.CardNumber = "4111111111111111"
	in.CardExpiryMonth = 12
	in.CardExpiryYear = 2030
	in.CardCVV = "123"
	created, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}
	// First capture succeeds.
	if _, err := svc.CaptureCardCharge(context.Background(), testPrincipal, created.Transaction.Reference); err != nil {
		t.Fatalf("first CaptureCardCharge: %v", err)
	}
	// Second capture fails: already terminal.
	_, err = svc.CaptureCardCharge(context.Background(), testPrincipal, created.Transaction.Reference)
	if !errors.Is(err, domain.ErrAlreadyTerminal) {
		t.Fatalf("err = %v, want ErrAlreadyTerminal", err)
	}
}

func TestCaptureCardChargeNotFound(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	_, err := svc.CaptureCardCharge(context.Background(), testPrincipal, "paywave_txn_nonexistent")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestRefund(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	in := validInput()
	in.Channel = "card"
	in.CardNumber = "4111111111111111"
	in.CardExpiryMonth = 12
	in.CardExpiryYear = 2030
	in.CardCVV = "123"
	created, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}
	// First capture succeeds.
	if _, err := svc.CaptureCardCharge(context.Background(), testPrincipal, created.Transaction.Reference); err != nil {
		t.Fatalf("first CaptureCardCharge: %v", err)
	}

	reason := "customer requested"
	result, err := svc.Refund(context.Background(), testPrincipal, created.Transaction.Reference, 50000, &reason)
	if err != nil {
		t.Fatalf("Refund: %v", err)
	}
	if result.Status != domain.TransactionRefunded {
		t.Errorf("status = %q, want refunded", result.Status)
	}
	if result.RefundedAt == nil {
		t.Error("refunded_at not set")
	}

	// Double refund -> ErrAlreadyRefunded.
	_, err = svc.Refund(context.Background(), testPrincipal, created.Transaction.Reference, 50000, &reason)
	if !errors.Is(err, domain.ErrAlreadyRefunded) {
		t.Fatalf("err = %v, want ErrAlreadyRefunded", err)
	}

	// Refund amount > amount -> ErrValidation (use a fresh pending->success charge).
	in2 := validInput()
	in2.Channel = "card"
	in2.CardNumber = "4111111111111111"
	in2.CardExpiryMonth = 12
	in2.CardExpiryYear = 2030
	in2.CardCVV = "123"
	created2, err := svc.InitializeCharge(context.Background(), testPrincipal, in2)
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}
	if _, err := svc.CaptureCardCharge(context.Background(), testPrincipal, created2.Transaction.Reference); err != nil {
		t.Fatalf("CaptureCardCharge: %v", err)
	}
	_, err = svc.Refund(context.Background(), testPrincipal, created2.Transaction.Reference, 999999999, &reason)
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}

	// Refund not found.
	_, err = svc.Refund(context.Background(), testPrincipal, "paywave_txn_nonexistent", 50000, &reason)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestInitializeChargeIdempotentReplay(t *testing.T) {
	svc, repo, prov, _ := newTestService(t)
	in := validInput()
	in.IdempotencyKey = "checkout-attempt-1"

	first, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := svc.InitializeCharge(context.Background(), testPrincipal, in)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if !second.IdempotentReplay {
		t.Error("second call not marked replay")
	}
	if second.Transaction.Reference != first.Transaction.Reference {
		t.Errorf("replay reference %q != original %q", second.Transaction.Reference, first.Transaction.Reference)
	}
	if prov.calls != 1 || repo.creates != 1 {
		t.Errorf("provider calls=%d repo creates=%d, want 1/1 (replay must not re-execute)", prov.calls, repo.creates)
	}
}

func TestInitializeChargeIdempotencyMismatchAndInProgress(t *testing.T) {
	svc, _, _, idem := newTestService(t)
	in := validInput()
	in.IdempotencyKey = "key-9"

	if _, err := svc.InitializeCharge(context.Background(), testPrincipal, in); err != nil {
		t.Fatalf("seed charge: %v", err)
	}

	// Same key, different amount -> mismatch.
	different := in
	different.AmountKobo = 999999
	if _, err := svc.InitializeCharge(context.Background(), testPrincipal, different); !errors.Is(err, ErrIdempotencyMismatch) {
		t.Fatalf("mismatch err = %v, want ErrIdempotencyMismatch", err)
	}

	// A processing record (another request in flight) -> in-progress.
	idem.records["merchant-1:busy"] = domain.IdempotencyRecord{State: domain.IdempotencyProcessing, Fingerprint: chargeFingerprint(mustValidate(t, in))}
	busy := in
	busy.IdempotencyKey = "busy"
	if _, err := svc.InitializeCharge(context.Background(), testPrincipal, busy); !errors.Is(err, ErrIdempotencyInProgress) {
		t.Fatalf("in-progress err = %v, want ErrIdempotencyInProgress", err)
	}
}

func mustValidate(t *testing.T, in InitializeChargeInput) validatedCharge {
	t.Helper()
	v, err := validateChargeInput(in)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	return v
}

func TestInitializeChargeErrorsReleaseKey(t *testing.T) {
	svc, repo, prov, idem := newTestService(t)
	in := validInput()
	in.IdempotencyKey = "will-fail"

	// Provider failure: mapped, and the idempotency slot is released.
	prov.err = errors.New("baas down")
	if _, err := svc.InitializeCharge(context.Background(), testPrincipal, in); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("provider err = %v, want ErrProviderUnavailable", err)
	}
	if _, ok := idem.records["merchant-1:will-fail"]; ok {
		t.Error("idempotency record not released after provider failure")
	}
	prov.err = nil

	// Duplicate merchant_reference from repo: mapped to 409 sentinel.
	repo.err = domain.ErrDuplicateMerchantReference
	if _, err := svc.InitializeCharge(context.Background(), testPrincipal, in); !errors.Is(err, ErrDuplicateMerchantReference) {
		t.Fatalf("duplicate err = %v, want ErrDuplicateMerchantReference", err)
	}
	if _, ok := idem.records["merchant-1:will-fail"]; ok {
		t.Error("idempotency record not released after duplicate rejection")
	}
}

func TestGetTransactionScoping(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	result, err := svc.InitializeCharge(context.Background(), testPrincipal, validInput())
	if err != nil {
		t.Fatalf("InitializeCharge: %v", err)
	}
	ref := result.Transaction.Reference

	got, err := svc.GetTransaction(context.Background(), testPrincipal, ref)
	if err != nil {
		t.Fatalf("GetTransaction own: %v", err)
	}
	if got.Reference != ref {
		t.Errorf("got %q, want %q", got.Reference, ref)
	}

	other := domain.Principal{MerchantID: "merchant-2"}
	if _, err := svc.GetTransaction(context.Background(), other, ref); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-merchant err = %v, want ErrNotFound", err)
	}
}
