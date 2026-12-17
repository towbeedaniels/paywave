package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"paywave/internal/domain"
	"paywave/internal/httpx"
	"paywave/internal/service"
)

// SelfServicePort is the self-serve use-case port the HTTP layer depends on.
type SelfServicePort interface {
	GetProfile(ctx context.Context, merchantID string) (domain.Merchant, error)
	RotateAPIKey(ctx context.Context, merchantID string) (service.IssueAPIKeyResult, error)
	UpdateWebhookURL(ctx context.Context, merchantID string, webhookURL *string) (domain.Merchant, error)
	GetSummary(ctx context.Context, merchantID string) (domain.MerchantSummary, error)
	ListWebhookDeliveries(ctx context.Context, merchantID string, limit, offset int) ([]domain.WebhookDelivery, error)
}

// SelfHandler serves the /v1/me self-serve endpoints. Every route is behind
// the merchant Bearer auth middleware, so the principal identifies the
// merchant making the request.
type SelfHandler struct {
	self   SelfServicePort
	logger *slog.Logger
}

// NewSelfHandler wires the self-serve handler.
func NewSelfHandler(self SelfServicePort, logger *slog.Logger) *SelfHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &SelfHandler{self: self, logger: logger}
}

// GetProfile handles GET /v1/me. Returns the merchant's own profile
// (webhook secret omitted).
func (h *SelfHandler) GetProfile(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	merchant, err := h.self.GetProfile(r.Context(), principal.MerchantID)
	if err != nil {
		h.writeServiceError(w, err, "invalid profile request")
		return
	}
	httpx.Success(w, http.StatusOK, "ok", merchantResponse(merchant))
}

// RotateAPIKey handles POST /v1/me/api-keys. Issues a new API key and
// revokes all other non-expiring keys. The plaintext key is shown once.
func (h *SelfHandler) RotateAPIKey(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	result, err := h.self.RotateAPIKey(r.Context(), principal.MerchantID)
	if err != nil {
		h.writeServiceError(w, err, "invalid key rotation request")
		return
	}

	httpx.Success(w, http.StatusCreated, "api key rotated", map[string]any{
		"api_key":    result.Plaintext,
		"api_key_id": result.APIKey.ID,
		"key_prefix": result.APIKey.KeyPrefix,
		"key_type":   string(result.APIKey.KeyType),
		"created_at": result.APIKey.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	})
}

type updateWebhookURLRequest struct {
	WebhookURL *string `json:"webhook_url"`
}

// UpdateWebhookURL handles PATCH /v1/me/webhook-url. Updates the merchant's
// outbound webhook URL for charge.success deliveries. Empty clears it.
func (h *SelfHandler) UpdateWebhookURL(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	var req updateWebhookURLRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	merchant, err := h.self.UpdateWebhookURL(r.Context(), principal.MerchantID, req.WebhookURL)
	if err != nil {
		h.writeServiceError(w, err, "invalid webhook url request")
		return
	}

	httpx.Success(w, http.StatusOK, "webhook url updated", merchantResponse(merchant))
}

func (h *SelfHandler) writeServiceError(w http.ResponseWriter, err error, validationMessage string) {
	switch {
	case errors.Is(err, service.ErrValidation):
		httpx.Error(w, http.StatusBadRequest, validationMessage)
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "merchant not found")
	default:
		h.logger.Error("self-serve: unexpected error", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
	}
}

// GetSummary handles GET /v1/me/summary. Returns the merchant's settlement
// summary: payable balance, total volume, total fees, and counts by status.
func (h *SelfHandler) GetSummary(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	summary, err := h.self.GetSummary(r.Context(), principal.MerchantID)
	if err != nil {
		h.writeServiceError(w, err, "invalid summary request")
		return
	}

	httpx.Success(w, http.StatusOK, "ok", map[string]any{
		"payable_balance_kobo": summary.PayableBalanceKobo,
		"total_volume_kobo":    summary.TotalVolumeKobo,
		"total_fees_kobo":      summary.TotalFeesKobo,
		"status_counts":        summary.StatusCounts,
	})
}

// ListWebhookDeliveries handles GET /v1/me/webhook-deliveries. Returns the
// merchant's outbound webhook deliveries, newest first, paginated.
func (h *SelfHandler) ListWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	principal, ok := domain.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "missing or invalid API key")
		return
	}

	limit := 50
	offset := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 100 {
				n = 100
			}
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}

	deliveries, err := h.self.ListWebhookDeliveries(r.Context(), principal.MerchantID, limit, offset)
	if err != nil {
		h.writeServiceError(w, err, "invalid webhook delivery request")
		return
	}

	data := make([]map[string]any, len(deliveries))
	for i, d := range deliveries {
		data[i] = webhookDeliveryResponse(d)
	}
	httpx.Success(w, http.StatusOK, "ok", map[string]any{
		"deliveries": data,
		"limit":      limit,
		"offset":     offset,
	})
}

func webhookDeliveryResponse(d domain.WebhookDelivery) map[string]any {
	return map[string]any{
		"id":                 d.ID,
		"transaction_id":     strOrNil(d.TransactionID),
		"event_type":         d.EventType,
		"endpoint":           d.Endpoint,
		"status":             string(d.Status),
		"attempts":           d.Attempts,
		"last_error":         strOrNil(d.LastError),
		"last_response_code": d.LastResponseCode,
		"last_attempt_at":    timePtr(d.LastAttemptAt),
		"next_attempt_at":    timePtr(d.NextAttemptAt),
		"delivered_at":       timePtr(d.DeliveredAt),
		"created_at":         d.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		"updated_at":         d.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

func timePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format("2006-01-02T15:04:05Z07:00")
}
