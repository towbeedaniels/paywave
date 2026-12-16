package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"paywave/internal/domain"
	"paywave/internal/httpx"
	"paywave/internal/service"
)

// AdminServicePort is the onboarding use-case port the HTTP layer depends on.
type AdminServicePort interface {
	CreateMerchant(ctx context.Context, in service.CreateMerchantInput) (service.CreateMerchantResult, error)
	IssueAPIKey(ctx context.Context, merchantID string, in service.IssueAPIKeyInput) (service.IssueAPIKeyResult, error)
	GetMerchant(ctx context.Context, merchantID string) (domain.Merchant, error)
	UpdateMerchantStatus(ctx context.Context, merchantID string, status domain.MerchantStatus) (domain.Merchant, error)
}

// AdminHandler serves the /v1/admin onboarding endpoints. It is mounted
// behind the admin-key middleware, never the merchant Bearer auth.
type AdminHandler struct {
	admin  AdminServicePort
	logger *slog.Logger
}

// NewAdminHandler wires the admin handler.
func NewAdminHandler(admin AdminServicePort, logger *slog.Logger) *AdminHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &AdminHandler{admin: admin, logger: logger}
}

type createMerchantRequest struct {
	BusinessName string `json:"business_name"`
	Email        string `json:"email"`
	WebhookURL   string `json:"webhook_url"`
	FeeBps       *int64 `json:"fee_bps"`
	KeyType      string `json:"key_type"`
}

// CreateMerchant handles POST /v1/admin/merchants. The response carries the
// plaintext API key and webhook secret — shown once, never retrievable again.
func (h *AdminHandler) CreateMerchant(w http.ResponseWriter, r *http.Request) {
	var req createMerchantRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.admin.CreateMerchant(r.Context(), service.CreateMerchantInput{
		BusinessName: req.BusinessName,
		Email:        req.Email,
		WebhookURL:   req.WebhookURL,
		FeeBps:       req.FeeBps,
		KeyType:      req.KeyType,
	})
	if err != nil {
		h.writeServiceError(w, err, "invalid merchant request")
		return
	}

	data := merchantResponse(result.Merchant)
	data["api_key"] = result.APIKeyPlaintext
	data["webhook_secret"] = result.WebhookSecret
	data["api_key_id"] = result.APIKey.ID
	httpx.Success(w, http.StatusCreated, "merchant created", data)
}

type issueAPIKeyRequest struct {
	KeyType        string `json:"key_type"`
	RevokeExisting bool   `json:"revoke_existing"`
}

// IssueAPIKey handles POST /v1/admin/merchants/{merchant_id}/api-keys.
func (h *AdminHandler) IssueAPIKey(w http.ResponseWriter, r *http.Request) {
	var req issueAPIKeyRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.admin.IssueAPIKey(r.Context(), chi.URLParam(r, "merchant_id"), service.IssueAPIKeyInput{
		KeyType:        req.KeyType,
		RevokeExisting: req.RevokeExisting,
	})
	if err != nil {
		h.writeServiceError(w, err, "invalid api key request")
		return
	}

	httpx.Success(w, http.StatusCreated, "api key created", map[string]any{
		"api_key":    result.Plaintext,
		"api_key_id": result.APIKey.ID,
		"key_prefix": result.APIKey.KeyPrefix,
		"key_type":   string(result.APIKey.KeyType),
		"created_at": result.APIKey.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	})
}

// GetMerchant handles GET /v1/admin/merchants/{merchant_id}. The response
// deliberately omits the webhook secret: profiles are for inspection,
// credentials are for provisioning responses only.
func (h *AdminHandler) GetMerchant(w http.ResponseWriter, r *http.Request) {
	merchant, err := h.admin.GetMerchant(r.Context(), chi.URLParam(r, "merchant_id"))
	if err != nil {
		h.writeServiceError(w, err, "invalid merchant request")
		return
	}
	httpx.Success(w, http.StatusOK, "ok", merchantResponse(merchant))
}

type updateMerchantStatusRequest struct {
	Status domain.MerchantStatus `json:"status"`
}

// UpdateMerchantStatus handles PATCH /v1/admin/merchants/{merchant_id}/status.
// Suspending a merchant invalidates its API keys at auth time; reactivating
// restores them. Transactions and ledger rows are untouched.
func (h *AdminHandler) UpdateMerchantStatus(w http.ResponseWriter, r *http.Request) {
	var req updateMerchantStatusRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	merchant, err := h.admin.UpdateMerchantStatus(r.Context(), chi.URLParam(r, "merchant_id"), req.Status)
	if err != nil {
		h.writeServiceError(w, err, "invalid status request")
		return
	}

	httpx.Success(w, http.StatusOK, "merchant status updated", merchantResponse(merchant))
}

func (h *AdminHandler) writeServiceError(w http.ResponseWriter, err error, validationMessage string) {
	switch {
	case errors.Is(err, service.ErrValidation):
		httpx.Error(w, http.StatusBadRequest, validationMessage)
	case errors.Is(err, domain.ErrMerchantEmailExists):
		httpx.Error(w, http.StatusConflict, "a merchant with this email already exists")
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "merchant not found")
	default:
		h.logger.Error("admin: unexpected error", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
	}
}

func merchantResponse(m domain.Merchant) map[string]any {
	return map[string]any{
		"id":                 m.ID,
		"business_name":      m.BusinessName,
		"email":              m.Email,
		"fee_bps":            m.FeeBps,
		"webhook_url":        strOrNil(m.WebhookURL),
		"has_webhook_secret": m.WebhookSecret != nil && *m.WebhookSecret != "",
		"status":             string(m.Status),
		"created_at":         m.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		"updated_at":         m.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}
