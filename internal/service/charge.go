package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"paywave/internal/domain"
	"paywave/internal/payment"
)

// Charge-flow sentinels. Handlers map these to HTTP statuses; messages
// here are safe to begin building a client-facing error on but handlers
// own the exact wording.
var (
	// ErrValidation marks a malformed charge request (HTTP 400).
	ErrValidation = errors.New("service: invalid charge request")
	// ErrDuplicateMerchantReference: merchant_reference already used (409).
	ErrDuplicateMerchantReference = errors.New("service: merchant_reference already used for this merchant")
	// ErrIdempotencyMismatch: key replayed with a different payload (409).
	ErrIdempotencyMismatch = errors.New("service: idempotency key already used with a different request")
	// ErrIdempotencyInProgress: original request still executing (409).
	ErrIdempotencyInProgress = errors.New("service: a request with this idempotency key is still in progress")
	// ErrProviderUnavailable: the BaaS adapter failed (502).
	ErrProviderUnavailable = errors.New("service: payment provider unavailable")
)

// TransactionRepository is the persistence port the charge flow needs.
type TransactionRepository interface {
	CreatePendingCharge(ctx context.Context, params CreateChargeParams) (domain.Transaction, error)
	GetTransactionByReferenceForMerchant(ctx context.Context, merchantID, reference string) (domain.Transaction, error)
	GetTransactionByReference(ctx context.Context, reference string) (domain.Transaction, error)
	CaptureCardCharge(ctx context.Context, reference, merchantID string) (domain.CaptureCardChargeResult, error)
	ListTransactionsByMerchant(ctx context.Context, merchantID string, limit, offset int) ([]domain.Transaction, error)
	Refund(ctx context.Context, reference, merchantID string, amountKobo int64, reason *string) (domain.Transaction, error)
}

// CreateChargeParams aliases the domain params so the Postgres
// repository satisfies TransactionRepository structurally.
type CreateChargeParams = domain.CreateChargeParams

// IdempotencyStore is the Redis idempotency port.
type IdempotencyStore interface {
	Claim(ctx context.Context, merchantID, key, fingerprint string) (*domain.IdempotencyRecord, bool, error)
	Complete(ctx context.Context, merchantID, key, fingerprint, reference string) error
	Release(ctx context.Context, merchantID, key, fingerprint string) error
}

// InitializeChargeInput is the validated-by-service charge request.
type InitializeChargeInput struct {
	AmountKobo        int64
	Currency          string
	MerchantReference string
	CustomerEmail     string
	CustomerName      string
	Metadata          json.RawMessage
	IdempotencyKey    string

	// Channel selects the payment rail: "virtual_account" (default) or
	// "card". Card charges do not allocate a virtual account.
	Channel string

	// Card details, required when Channel == "card". The full PAN is
	// validated at request time then discarded; only the last 4 digits
	// are persisted.
	CardNumber      string
	CardExpiryMonth int
	CardExpiryYear  int
	CardCVV         string
}

// ChargeResult is a created (or replayed) pending charge.
type ChargeResult struct {
	Transaction      domain.Transaction
	IdempotentReplay bool
}

// ChargeService implements charge initialization and lookup.
type ChargeService struct {
	repo     TransactionRepository
	provider payment.Provider
	idem     IdempotencyStore
	enqueuer DeliveryEnqueuer
	logger   *slog.Logger
}

// NewChargeService wires the charge use case. Dependencies are
// interfaces so tests substitute fakes at the same seams production
// uses.
func NewChargeService(repo TransactionRepository, provider payment.Provider, idem IdempotencyStore, enqueuer DeliveryEnqueuer, logger *slog.Logger) *ChargeService {
	if logger == nil {
		logger = slog.Default()
	}
	return &ChargeService{repo: repo, provider: provider, idem: idem, enqueuer: enqueuer, logger: logger}
}

// InitializeCharge validates the request, honors the Idempotency-Key,
// allocates a dynamic virtual account from the provider, and persists
// the pending transaction. A replayed key with the same fingerprint
// returns the original transaction without touching the provider again.
func (s *ChargeService) InitializeCharge(ctx context.Context, principal domain.Principal, in InitializeChargeInput) (ChargeResult, error) {
	if principal.MerchantID == "" {
		return ChargeResult{}, fmt.Errorf("%w: unauthenticated", ErrValidation)
	}
	req, err := validateChargeInput(in)
	if err != nil {
		return ChargeResult{}, err
	}
	fingerprint := chargeFingerprint(req)

	idemKey := strings.TrimSpace(in.IdempotencyKey)
	claimed := false
	if idemKey != "" {
		record, isClaimed, err := s.idem.Claim(ctx, principal.MerchantID, idemKey, fingerprint)
		if err != nil {
			return ChargeResult{}, fmt.Errorf("service: idempotency claim: %w", err)
		}
		if !isClaimed {
			return s.resolveReplay(ctx, principal, record, fingerprint)
		}
		claimed = true
	}
	// Any failure after claiming must free the key so the client can
	// retry; success replaces the claim with a completed record.
	completed := false
	defer func() {
		if claimed && !completed {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := s.idem.Release(releaseCtx, principal.MerchantID, idemKey, fingerprint); err != nil {
				s.logger.Warn("charge: idempotency release failed", "error", err)
			}
		}
	}()

	result, err := s.createCharge(ctx, principal, req)
	if err != nil {
		return ChargeResult{}, err
	}

	if claimed {
		if err := s.idem.Complete(ctx, principal.MerchantID, idemKey, fingerprint, result.Transaction.Reference); err != nil {
			// The charge exists; a failed completion only risks a
			// duplicate on replay, which DB uniques still guard for
			// merchant_reference. Log loudly rather than failing the
			// already-created charge.
			s.logger.Error("charge: idempotency completion failed",
				"error", err, "reference", result.Transaction.Reference)
		} else {
			completed = true
		}
	}
	return result, nil
}

// GetTransaction returns a merchant's transaction by gateway reference.
// Cross-merchant references surface as domain.ErrNotFound.
func (s *ChargeService) GetTransaction(ctx context.Context, principal domain.Principal, reference string) (domain.Transaction, error) {
	if principal.MerchantID == "" {
		return domain.Transaction{}, fmt.Errorf("%w: unauthenticated", ErrValidation)
	}
	if strings.TrimSpace(reference) == "" {
		return domain.Transaction{}, fmt.Errorf("%w: reference is required", ErrValidation)
	}
	txn, err := s.repo.GetTransactionByReferenceForMerchant(ctx, principal.MerchantID, strings.TrimSpace(reference))
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("service: get transaction: %w", err)
	}
	return txn, nil
}

// CaptureCardCharge settles a pending card charge: posts the balanced
// settlement journal, marks the transaction success, and enqueues the
// charge.success merchant webhook delivery.
func (s *ChargeService) CaptureCardCharge(ctx context.Context, principal domain.Principal, reference string) (domain.CaptureCardChargeResult, error) {
	if principal.MerchantID == "" {
		return domain.CaptureCardChargeResult{}, fmt.Errorf("%w: unauthenticated", ErrValidation)
	}
	if strings.TrimSpace(reference) == "" {
		return domain.CaptureCardChargeResult{}, fmt.Errorf("%w: reference is required", ErrValidation)
	}

	result, err := s.repo.CaptureCardCharge(ctx, strings.TrimSpace(reference), principal.MerchantID)
	if err != nil {
		return domain.CaptureCardChargeResult{}, fmt.Errorf("service: capture card charge: %w", err)
	}

	// Enqueue the outbound delivery after commit; the reconciler covers
	// any enqueue lost here.
	if result.DeliveryID != "" {
		if err := s.enqueuer.EnqueueDelivery(ctx, result.DeliveryID); err != nil {
			s.logger.Warn("card capture: delivery enqueue failed, reconciler will retry",
				"delivery_id", result.DeliveryID, "error", err)
		}
	}

	return result, nil
}

// ListTransactions returns the authenticated merchant's transactions,
// newest first, with optional limit/offset pagination.
func (s *ChargeService) ListTransactions(ctx context.Context, principal domain.Principal, limit, offset int) ([]domain.Transaction, error) {
	if principal.MerchantID == "" {
		return nil, fmt.Errorf("%w: unauthenticated", ErrValidation)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	txns, err := s.repo.ListTransactionsByMerchant(ctx, principal.MerchantID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("service: list transactions: %w", err)
	}
	return txns, nil
}

// Refund reverses a settled charge: posts the reversal journal, marks the
// transaction refunded, and inserts the refund row — atomically.
func (s *ChargeService) Refund(ctx context.Context, principal domain.Principal, reference string, amountKobo int64, reason *string) (domain.Transaction, error) {
	if principal.MerchantID == "" {
		return domain.Transaction{}, fmt.Errorf("%w: unauthenticated", ErrValidation)
	}
	if strings.TrimSpace(reference) == "" {
		return domain.Transaction{}, fmt.Errorf("%w: reference is required", ErrValidation)
	}
	txn, err := s.repo.Refund(ctx, strings.TrimSpace(reference), principal.MerchantID, amountKobo, reason)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("service: refund: %w", err)
	}
	return txn, nil
}

func (s *ChargeService) resolveReplay(ctx context.Context, principal domain.Principal, record *domain.IdempotencyRecord, fingerprint string) (ChargeResult, error) {
	if record == nil {
		return ChargeResult{}, ErrIdempotencyInProgress
	}
	if record.Fingerprint != fingerprint {
		return ChargeResult{}, ErrIdempotencyMismatch
	}
	if record.State != domain.IdempotencyCompleted {
		return ChargeResult{}, ErrIdempotencyInProgress
	}
	txn, err := s.repo.GetTransactionByReferenceForMerchant(ctx, principal.MerchantID, record.Reference)
	if err != nil {
		return ChargeResult{}, fmt.Errorf("service: replay lookup: %w", err)
	}
	return ChargeResult{Transaction: txn, IdempotentReplay: true}, nil
}

type validatedCharge struct {
	amountKobo        int64
	currency          string
	channel           string
	merchantReference *string
	customerEmail     *string
	customerName      *string
	metadata          json.RawMessage

	cardLast4       string
	cardExpiryMonth int
	cardExpiryYear  int
}

func validateChargeInput(in InitializeChargeInput) (validatedCharge, error) {
	if in.AmountKobo <= 0 {
		return validatedCharge{}, fmt.Errorf("%w: amount_kobo must be greater than zero", ErrValidation)
	}

	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = "NGN"
	}
	if currency != "NGN" {
		return validatedCharge{}, fmt.Errorf("%w: currency must be NGN", ErrValidation)
	}

	channel := strings.ToLower(strings.TrimSpace(in.Channel))
	if channel == "" {
		channel = string(domain.ChannelVirtualAccount)
	}
	if channel != string(domain.ChannelVirtualAccount) && channel != string(domain.ChannelCard) {
		return validatedCharge{}, fmt.Errorf("%w: channel must be virtual_account or card", ErrValidation)
	}

	email := strings.TrimSpace(in.CustomerEmail)
	if email != "" && !validEmailShape(email) {
		return validatedCharge{}, fmt.Errorf("%w: customer_email is invalid", ErrValidation)
	}

	metadata := in.Metadata
	if len(metadata) > 0 {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(metadata, &obj); err != nil || obj == nil {
			return validatedCharge{}, fmt.Errorf("%w: metadata must be a JSON object", ErrValidation)
		}
	} else {
		metadata = json.RawMessage(`{}`)
	}

	var cardLast4 string
	var cardExpiryMonth, cardExpiryYear int
	if channel == string(domain.ChannelCard) {
		// Card rail: validate PAN, expiry, CVV at request time. Full PAN
		// is never persisted — only last4.
		cardNumber := strings.TrimSpace(in.CardNumber)
		if cardNumber == "" {
			return validatedCharge{}, fmt.Errorf("%w: card_number is required for card charges", ErrValidation)
		}
		if !luhnValid(cardNumber) {
			return validatedCharge{}, fmt.Errorf("%w: card_number is invalid", ErrValidation)
		}
		cardLast4 = cardNumber[len(cardNumber)-4:]

		if in.CardExpiryMonth < 1 || in.CardExpiryMonth > 12 {
			return validatedCharge{}, fmt.Errorf("%w: card_expiry_month must be between 1 and 12", ErrValidation)
		}
		now := time.Now().UTC()
		if in.CardExpiryYear < now.Year() ||
			(in.CardExpiryYear == now.Year() && in.CardExpiryMonth < int(now.Month())) {
			return validatedCharge{}, fmt.Errorf("%w: card has expired", ErrValidation)
		}
		cardExpiryMonth = in.CardExpiryMonth
		cardExpiryYear = in.CardExpiryYear

		cvv := strings.TrimSpace(in.CardCVV)
		if len(cvv) < 3 || len(cvv) > 4 || !isAllDigits(cvv) {
			return validatedCharge{}, fmt.Errorf("%w: card_cvv must be 3 or 4 digits", ErrValidation)
		}
	}

	return validatedCharge{
		amountKobo:        in.AmountKobo,
		currency:          currency,
		channel:           channel,
		merchantReference: emptyToNil(in.MerchantReference),
		customerEmail:     emptyToNil(email),
		customerName:      emptyToNil(in.CustomerName),
		metadata:          metadata,
		cardLast4:         cardLast4,
		cardExpiryMonth:   cardExpiryMonth,
		cardExpiryYear:    cardExpiryYear,
	}, nil
}

// luhnValid runs the Luhn algorithm over a card number (spaces/dashes
// stripped). Returns false for non-digit input or a failed checksum.
func luhnValid(number string) bool {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, number)
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	alternate := false
	for i := len(digits) - 1; i >= 0; i-- {
		n := int(digits[i] - '0')
		if alternate {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		alternate = !alternate
	}
	return sum%10 == 0
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

func validEmailShape(email string) bool {
	at := strings.Index(email, "@")
	return at > 0 && at < len(email)-1 && !strings.Contains(email, " ")
}

func emptyToNil(s string) *string {
	v := strings.TrimSpace(s)
	if v == "" {
		return nil
	}
	return &v
}

func chargeFingerprint(req validatedCharge) string {
	payload := struct {
		AmountKobo        int64           `json:"amount_kobo"`
		Currency          string          `json:"currency"`
		Channel           string          `json:"channel"`
		MerchantReference string          `json:"merchant_reference,omitempty"`
		CustomerEmail     string          `json:"customer_email,omitempty"`
		CustomerName      string          `json:"customer_name,omitempty"`
		CardLast4         string          `json:"card_last4,omitempty"`
		CardExpiryMonth   int             `json:"card_expiry_month,omitempty"`
		CardExpiryYear    int             `json:"card_expiry_year,omitempty"`
		Metadata          json.RawMessage `json:"metadata"`
	}{
		AmountKobo: req.amountKobo,
		Currency:   req.currency,
		Channel:    req.channel,
		Metadata:   req.metadata,
	}
	if req.merchantReference != nil {
		payload.MerchantReference = *req.merchantReference
	}
	if req.customerEmail != nil {
		payload.CustomerEmail = *req.customerEmail
	}
	if req.customerName != nil {
		payload.CustomerName = *req.customerName
	}
	if req.channel == string(domain.ChannelCard) {
		payload.CardLast4 = req.cardLast4
		payload.CardExpiryMonth = req.cardExpiryMonth
		payload.CardExpiryYear = req.cardExpiryYear
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func newTransactionReference() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("service: generate reference: %w", err)
	}
	return "paywave_txn_" + hex.EncodeToString(b), nil
}

func (s *ChargeService) createCharge(ctx context.Context, principal domain.Principal, req validatedCharge) (ChargeResult, error) {
	// A generated-reference collision is astronomically unlikely but
	// cheap to retry; merchant_reference duplicates are terminal.
	for attempt := 0; attempt < 3; attempt++ {
		reference, err := newTransactionReference()
		if err != nil {
			return ChargeResult{}, err
		}

		params := domain.CreateChargeParams{
			MerchantID:        principal.MerchantID,
			Reference:         reference,
			MerchantReference: req.merchantReference,
			AmountKobo:        req.amountKobo,
			Currency:          req.currency,
			Channel:           domain.Channel(req.channel),
			CustomerEmail:     req.customerEmail,
			CustomerName:      req.customerName,
			Metadata:          req.metadata,
		}

		if req.channel == string(domain.ChannelCard) {
			// Card rail: no virtual account allocated, no provider call.
			// The charge stays pending until captured by a card webhook or
			// settlement flow (out of scope for MVP).
			params.CardLast4 = &req.cardLast4
			params.CardExpiryMonth = &req.cardExpiryMonth
			params.CardExpiryYear = &req.cardExpiryYear
		} else {
			// Virtual account rail: allocate a dynamic NUBAN from the
			// provider before persisting.
			vaReq := payment.VirtualAccountRequest{
				Reference:         reference,
				AmountKobo:        req.amountKobo,
				Currency:          req.currency,
				CustomerEmail:     strValue(req.customerEmail),
				CustomerName:      strValue(req.customerName),
				MerchantReference: strValue(req.merchantReference),
			}
			va, err := s.provider.CreateDynamicVirtualAccount(ctx, vaReq)
			if err != nil {
				return ChargeResult{}, fmt.Errorf("%w: %w", ErrProviderUnavailable, err)
			}

			providerName := s.provider.Name()
			params.VirtualAccountNumber = &va.AccountNumber
			params.VirtualAccountBankName = &va.BankName
			params.VirtualAccountName = &va.AccountName
			params.Provider = &providerName
			params.ProviderReference = &va.ProviderReference
		}

		txn, err := s.repo.CreatePendingCharge(ctx, params)
		if err == nil {
			return ChargeResult{Transaction: txn}, nil
		}
		switch {
		case errors.Is(err, domain.ErrDuplicateMerchantReference):
			return ChargeResult{}, ErrDuplicateMerchantReference
		case errors.Is(err, domain.ErrDuplicateReference), errors.Is(err, domain.ErrDuplicateVirtualAccount):
			continue
		default:
			return ChargeResult{}, fmt.Errorf("service: create charge: %w", err)
		}
	}
	return ChargeResult{}, fmt.Errorf("%w: could not allocate a unique reference", ErrProviderUnavailable)
}

func strValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
