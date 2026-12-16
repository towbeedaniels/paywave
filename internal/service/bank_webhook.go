package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"paywave/internal/domain"
	"paywave/internal/payment"
)

// Bank-webhook sentinels for handler mapping.
var (
	// ErrInvalidBankSignature: HMAC verification failed (HTTP 401). The
	// signature is checked before any state is touched.
	ErrInvalidBankSignature = errors.New("service: invalid bank webhook signature")
	// ErrInvalidBankPayload: malformed or incomplete credit (HTTP 400).
	ErrInvalidBankPayload = errors.New("service: invalid bank webhook payload")
)

// BankCreditRepository is the atomic posting port.
type BankCreditRepository interface {
	ProcessBankCredit(ctx context.Context, params domain.ProcessBankCreditParams) (domain.BankCreditResult, error)
}

// BankCreditInput is one parsed inbound bank credit plus its raw bytes
// and signature header.
type BankCreditInput struct {
	SessionID            string
	VirtualAccountNumber string
	AmountKobo           int64
	Currency             string
	Narration            string
	RawPayload           []byte
	Signature            string
}

// DeliveryEnqueuer queues a webhook delivery attempt after commit.
// It is best-effort: the worker reconciler re-enqueues from the DB if
// this enqueue is lost. May be nil (tests, degraded mode).
type DeliveryEnqueuer interface {
	EnqueueDelivery(ctx context.Context, deliveryID string) error
}

// BankWebhookService verifies and posts inbound bank credits.
type BankWebhookService struct {
	repo     BankCreditRepository
	provider payment.Provider
	enqueuer DeliveryEnqueuer
	logger   *slog.Logger
}

// NewBankWebhookService wires the bank-webhook use case.
func NewBankWebhookService(repo BankCreditRepository, provider payment.Provider, enqueuer DeliveryEnqueuer, logger *slog.Logger) *BankWebhookService {
	if logger == nil {
		logger = slog.Default()
	}
	return &BankWebhookService{repo: repo, provider: provider, enqueuer: enqueuer, logger: logger}
}

// ProcessBankCredit validates shape, verifies the provider signature
// over the raw payload, then delegates to the repository's atomic
// posting transaction. All domain outcomes (including unmatched and
// mismatch) are successes here — the bank must be acked 200 either way.
func (s *BankWebhookService) ProcessBankCredit(ctx context.Context, in BankCreditInput) (domain.BankCreditResult, error) {
	params, err := normalizeBankCredit(in)
	if err != nil {
		return domain.BankCreditResult{}, err
	}
	params.Provider = s.provider.Name()

	if !s.provider.VerifyBankWebhookSignature(in.RawPayload, in.Signature) {
		s.logger.Warn("bank webhook: signature verification failed",
			"provider", params.Provider, "session_id", params.SessionID)
		return domain.BankCreditResult{}, ErrInvalidBankSignature
	}

	result, err := s.repo.ProcessBankCredit(ctx, params)
	if err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("service: process bank credit: %w", err)
	}
	if result.DeliveryID != "" && s.enqueuer != nil {
		if err := s.enqueuer.EnqueueDelivery(ctx, result.DeliveryID); err != nil {
			// The ledger/outbox commit already succeeded; the
			// reconciler will enqueue this delivery. Never fail the
			// bank credit acknowledgement over the enqueue.
			s.logger.Warn("bank webhook: delivery enqueue failed, reconciler will retry",
				"delivery_id", result.DeliveryID, "error", err)
		}
	}
	s.logger.Info("bank webhook: credit processed",
		"provider", params.Provider, "session_id", params.SessionID,
		"outcome", string(result.Status), "reference", result.Reference,
		"amount_kobo", params.AmountKobo)
	return result, nil
}

func normalizeBankCredit(in BankCreditInput) (domain.ProcessBankCreditParams, error) {
	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		return domain.ProcessBankCreditParams{}, fmt.Errorf("%w: session_id is required", ErrInvalidBankPayload)
	}
	va := strings.TrimSpace(in.VirtualAccountNumber)
	if va == "" {
		return domain.ProcessBankCreditParams{}, fmt.Errorf("%w: virtual_account_number is required", ErrInvalidBankPayload)
	}
	if in.AmountKobo <= 0 {
		return domain.ProcessBankCreditParams{}, fmt.Errorf("%w: amount_kobo must be greater than zero", ErrInvalidBankPayload)
	}
	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = "NGN"
	}
	if currency != "NGN" {
		return domain.ProcessBankCreditParams{}, fmt.Errorf("%w: currency must be NGN", ErrInvalidBankPayload)
	}
	if len(in.RawPayload) == 0 {
		return domain.ProcessBankCreditParams{}, fmt.Errorf("%w: raw payload is required", ErrInvalidBankPayload)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(in.RawPayload, &obj); err != nil || obj == nil {
		return domain.ProcessBankCreditParams{}, fmt.Errorf("%w: raw payload must be a JSON object", ErrInvalidBankPayload)
	}

	return domain.ProcessBankCreditParams{
		SessionID:            sessionID,
		VirtualAccountNumber: va,
		AmountKobo:           in.AmountKobo,
		Currency:             currency,
		Narration:            strings.TrimSpace(in.Narration),
		Signature:            strings.TrimSpace(in.Signature),
		RawPayload:           json.RawMessage(append([]byte(nil), in.RawPayload...)),
	}, nil
}
