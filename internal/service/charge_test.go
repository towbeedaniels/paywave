package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"paywave/internal/domain"
	"paywave/internal/payment"
	"paywave/internal/payment/sandbox"
)

// --- fakes ---------------------------------------------------------------

type fakeRepo struct {
	lastParams CreateChargeParams
	txn        domain.Transaction
	err        error
	byRef      map[string]domain.Transaction
	creates    int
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
	return NewChargeService(repo, prov, idem, nil), repo, prov, idem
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
