package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"paywave/internal/domain"
	"paywave/internal/httpx"
	"paywave/internal/service"
)

// SignatureHeader carries the provider's hex HMAC-SHA512 over the raw
// payload. Sandbox signs with the shared BANK_WEBHOOK_SECRET; real BaaS
// adapters verify in their own scheme behind payment.Provider.
const SignatureHeader = "X-Bank-Signature"

const maxBankWebhookBytes = 1 << 20 // 1 MiB

// BankWebhookService is the bank-credit use-case port.
type BankWebhookService interface {
	ProcessBankCredit(ctx context.Context, in service.BankCreditInput) (domain.BankCreditResult, error)
}

// BankWebhookHandler serves POST /internal/webhooks/bank. It is NOT
// behind merchant API-key auth: authenticity comes from the provider
// signature over the raw body, verified in the service layer.
type BankWebhookHandler struct {
	credits BankWebhookService
	logger  *slog.Logger
}

// NewBankWebhookHandler wires the handler.
func NewBankWebhookHandler(credits BankWebhookService, logger *slog.Logger) *BankWebhookHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &BankWebhookHandler{credits: credits, logger: logger}
}

type bankCreditRequest struct {
	SessionID            string `json:"session_id"`
	VirtualAccountNumber string `json:"virtual_account_number"`
	AmountKobo           int64  `json:"amount_kobo"`
	Currency             string `json:"currency"`
	Narration            string `json:"narration"`
}

// ProcessBankWebhook handles POST /internal/webhooks/bank. Every
// well-formed, correctly-signed credit is acknowledged 200 — including
// duplicates, unmatched accounts and amount mismatches — so the bank
// does not retry money that has already been recorded.
func (h *BankWebhookHandler) ProcessBankWebhook(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBankWebhookBytes))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid bank webhook payload")
		return
	}

	var req bankCreditRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid bank webhook payload")
		return
	}

	result, err := h.credits.ProcessBankCredit(r.Context(), service.BankCreditInput{
		SessionID:            req.SessionID,
		VirtualAccountNumber: req.VirtualAccountNumber,
		AmountKobo:           req.AmountKobo,
		Currency:             req.Currency,
		Narration:            req.Narration,
		RawPayload:           raw,
		Signature:            r.Header.Get(SignatureHeader),
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidBankSignature):
			httpx.Error(w, http.StatusUnauthorized, "invalid bank webhook signature")
		case errors.Is(err, service.ErrInvalidBankPayload):
			httpx.Error(w, http.StatusBadRequest, "invalid bank webhook payload")
		default:
			h.logger.Error("bank webhook: unexpected error", "error", err)
			httpx.Error(w, http.StatusInternalServerError, "internal error")
		}
		return
	}

	data := map[string]any{
		"status":      string(result.Status),
		"amount_kobo": result.ReceivedKobo,
		"session_id":  req.SessionID,
	}
	if result.Reference != "" {
		data["reference"] = result.Reference
	}
	if result.ExpectedKobo > 0 {
		data["expected_kobo"] = result.ExpectedKobo
	}
	httpx.Success(w, http.StatusOK, "ok", data)
}
