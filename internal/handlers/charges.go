package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"paywave/internal/domain"
	"paywave/internal/httpx"
	"paywave/internal/service"
)

// ChargeService is the charge use-case port the HTTP layer depends on.
type ChargeService interface {
	InitializeCharge(ctx context.Context, principal domain.Principal, in service.InitializeChargeInput) (service.ChargeResult, error)
	GetTransaction(ctx context.Context, principal domain.Principal, reference string) (domain.Transaction, error)
	CaptureCardCharge(ctx context.Context, principal domain.Principal, reference string) (domain.CaptureCardChargeResult, error)
	ListTransactions(ctx context.Context, principal domain.Principal, limit, offset int) ([]domain.Transaction, error)
	Refund(ctx context.Context, principal domain.Principal, reference string, amountKobo int64, reason *string) (domain.Transaction, error)
}

// ChargeHandler serves POST /v1/charges/initialize and
// GET /v1/transactions/{reference}. It is mounted behind the Bearer
// auth middleware, so a principal is always present on these routes.
type ChargeHandler struct {
	charges ChargeService
	logger  *slog.Logger
}

// NewChargeHandler wires the charge handler.
func NewChargeHandler(charges ChargeService, logger *slog.Logger) *ChargeHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &ChargeHandler{charges: charges, logger: logger}
}

type initializeChargeRequest struct {
	AmountKobo        int64           `json:"amount_kobo"`
	Currency          string          `json:"currency"`
	MerchantReference string          `json:"merchant_reference"`
	CustomerEmail     string          `json:"customer_email"`
	CustomerName      string          `json:"customer_name"`
	Metadata          json.RawMessage `json:"metadata"`
	Channel           string          `json:"channel"`
	CardNumber        string          `json:"card_number"`
	CardExpiryMonth   int             `json:"card_expiry_month"`
	CardExpiryYear    int             `json:"card_expiry_year"`
	CardCVV           string          `json:"card_cvv"`
}

// Initialize handles POST /v1/charges/initialize.
func (h *ChargeHandler) Initialize(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	var req initializeChargeRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.charges.InitializeCharge(r.Context(), principal, service.InitializeChargeInput{
		AmountKobo:        req.AmountKobo,
		Currency:          req.Currency,
		MerchantReference: req.MerchantReference,
		CustomerEmail:     req.CustomerEmail,
		CustomerName:      req.CustomerName,
		Metadata:          req.Metadata,
		IdempotencyKey:    r.Header.Get("Idempotency-Key"),
		Channel:           req.Channel,
		CardNumber:        req.CardNumber,
		CardExpiryMonth:   req.CardExpiryMonth,
		CardExpiryYear:    req.CardExpiryYear,
		CardCVV:           req.CardCVV,
	})
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	status := http.StatusCreated
	if result.IdempotentReplay {
		status = http.StatusOK
	}
	httpx.Success(w, status, "charge initialized", chargeResponse(result.Transaction))
}

// GetTransaction handles GET /v1/transactions/{reference}.
func (h *ChargeHandler) GetTransaction(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	txn, err := h.charges.GetTransaction(r.Context(), principal, chi.URLParam(r, "reference"))
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	httpx.Success(w, http.StatusOK, "ok", chargeResponse(txn))
}

// CaptureCardCharge handles POST /v1/charges/{reference}/capture.
// Settles a pending card charge: balanced journal, success status, and
// charge.success merchant webhook delivery.
func (h *ChargeHandler) CaptureCardCharge(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	result, err := h.charges.CaptureCardCharge(r.Context(), principal, chi.URLParam(r, "reference"))
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	httpx.Success(w, http.StatusOK, "card charge captured", chargeResponse(result.Transaction))
}

// ListTransactions handles GET /v1/transactions. Returns the merchant's
// transactions newest first, with optional limit/offset pagination.
func (h *ChargeHandler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	limit := 50
	offset := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}

	txns, err := h.charges.ListTransactions(r.Context(), principal, limit, offset)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	data := make([]map[string]any, len(txns))
	for i, txn := range txns {
		data[i] = chargeResponse(txn)
	}
	httpx.Success(w, http.StatusOK, "ok", map[string]any{
		"transactions": data,
		"limit":        limit,
		"offset":       offset,
	})
}

// Refund handles POST /v1/charges/{reference}/refund. Reverses a settled
// charge: posts the reversal journal, marks the transaction refunded, and
// inserts the refund row.
func (h *ChargeHandler) Refund(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	type refundRequest struct {
		AmountKobo int64  `json:"amount_kobo"`
		Reason     string `json:"reason"`
	}
	var req refundRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	var reason *string
	if req.Reason != "" {
		reason = &req.Reason
	}

	txn, err := h.charges.Refund(r.Context(), principal, chi.URLParam(r, "reference"), req.AmountKobo, reason)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	httpx.Success(w, http.StatusOK, "charge refunded", chargeResponse(txn))
}

func (h *ChargeHandler) writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrValidation):
		httpx.Error(w, http.StatusBadRequest, "invalid charge request")
	case errors.Is(err, domain.ErrAlreadyTerminal):
		httpx.Error(w, http.StatusConflict, "charge is not pending")
	case errors.Is(err, domain.ErrAlreadyRefunded):
		httpx.Error(w, http.StatusConflict, "charge already refunded")
	case errors.Is(err, domain.ErrNotACardCharge):
		httpx.Error(w, http.StatusBadRequest, "charge is not a card charge")
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "transaction not found")
	case errors.Is(err, service.ErrDuplicateMerchantReference):
		httpx.Error(w, http.StatusConflict, "merchant_reference already used for this merchant")
	case errors.Is(err, service.ErrIdempotencyMismatch):
		httpx.Error(w, http.StatusConflict, "idempotency key already used with a different request")
	case errors.Is(err, service.ErrIdempotencyInProgress):
		httpx.Error(w, http.StatusConflict, "a request with this idempotency key is still in progress")
	case errors.Is(err, service.ErrProviderUnavailable):
		h.logger.Error("charge: provider unavailable", "error", err)
		httpx.Error(w, http.StatusBadGateway, "payment provider unavailable")
	default:
		h.logger.Error("charge: unexpected error", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
	}
}

func chargeResponse(t domain.Transaction) map[string]any {
	data := map[string]any{
		"reference":          t.Reference,
		"merchant_reference": strOrNil(t.MerchantReference),
		"amount_kobo":        t.AmountKobo,
		"fee_kobo":           t.FeeKobo,
		"currency":           t.Currency,
		"status":             string(t.Status),
		"channel":            string(t.Channel),
		"customer_email":     strOrNil(t.CustomerEmail),
		"customer_name":      strOrNil(t.CustomerName),
		"created_at":         t.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if t.HasVirtualAccount() {
		data["virtual_account"] = map[string]any{
			"account_number": *t.VirtualAccountNumber,
			"bank_name":      strOrNil(t.VirtualAccountBankName),
			"account_name":   strOrNil(t.VirtualAccountName),
		}
	}
	if t.HasCard() {
		data["card"] = map[string]any{
			"last4":        *t.CardLast4,
			"expiry_month": *t.CardExpiryMonth,
			"expiry_year":  *t.CardExpiryYear,
		}
	}
	if t.ProviderReference != nil {
		data["provider_reference"] = *t.ProviderReference
	}
	return data
}

func strOrNil(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
