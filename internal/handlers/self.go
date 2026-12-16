package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"paywave/internal/domain"
	"paywave/internal/httpx"
	"paywave/internal/service"
)

// SelfServicePort is the self-serve use-case port the HTTP layer depends on.
type SelfServicePort interface {
	GetProfile(ctx context.Context, merchantID string) (domain.Merchant, error)
	RotateAPIKey(ctx context.Context, merchantID string) (service.IssueAPIKeyResult, error)
	UpdateWebhookURL(ctx context.Context, merchantID string, webhookURL *string) (domain.Merchant, error)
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
