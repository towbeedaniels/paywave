package service

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"paywave/internal/domain"
	"paywave/internal/store/postgres"
)

// AdminRepository is the persistence port for merchant onboarding: the same
// atomic create the seed CLI uses, plus by-ID lookup for admin reads and
// key issuance.
type AdminRepository interface {
	CreateMerchantWithAPIKey(ctx context.Context, params postgres.CreateMerchantParams, key postgres.NewAPIKeyParams) (domain.Merchant, domain.APIKey, error)
	CreateAPIKey(ctx context.Context, merchantID string, params postgres.NewAPIKeyParams, revokeExisting bool) (domain.APIKey, error)
	FindMerchantByID(ctx context.Context, id string) (domain.Merchant, error)
	UpdateMerchantStatus(ctx context.Context, id string, status domain.MerchantStatus) (domain.Merchant, error)
}

// AdminService provisions merchants over HTTP (behind the admin credential)
// so operations never has to reach for the seed CLI in production.
type AdminService struct {
	repo   AdminRepository
	logger *slog.Logger
}

// NewAdminService wires the admin service.
func NewAdminService(repo AdminRepository, logger *slog.Logger) *AdminService {
	if logger == nil {
		logger = slog.Default()
	}
	return &AdminService{repo: repo, logger: logger}
}

// CreateMerchantInput is an onboarding request. FeeBps nil means the
// standard rate (domain.DefaultFeeBps); KeyType "" means test.
type CreateMerchantInput struct {
	BusinessName string
	Email        string
	WebhookURL   string
	FeeBps       *int64
	KeyType      string
}

// CreateMerchantResult carries the one-time credentials: the API key
// plaintext and the webhook secret are shown exactly once, in this
// response, and are never stored in plaintext or logged.
type CreateMerchantResult struct {
	Merchant        domain.Merchant
	APIKey          domain.APIKey
	APIKeyPlaintext string
	WebhookSecret   string
}

// IssueAPIKeyInput mints an additional key for an existing merchant.
type IssueAPIKeyInput struct {
	KeyType        string // "" defaults to test
	RevokeExisting bool
}

// IssueAPIKeyResult carries the new key's plaintext (once) with its record.
type IssueAPIKeyResult struct {
	APIKey    domain.APIKey
	Plaintext string
}

// CreateMerchant provisions a merchant, its payable ledger account, first
// API key, and a fresh webhook signing secret — atomically, exactly like
// the seed CLI. Duplicate emails surface as domain.ErrMerchantEmailExists.
func (s *AdminService) CreateMerchant(ctx context.Context, in CreateMerchantInput) (CreateMerchantResult, error) {
	businessName := strings.TrimSpace(in.BusinessName)
	if businessName == "" {
		return CreateMerchantResult{}, fmt.Errorf("%w: business_name is required", ErrValidation)
	}

	email := strings.TrimSpace(in.Email)
	if !validEmailShape(email) {
		return CreateMerchantResult{}, fmt.Errorf("%w: email is invalid", ErrValidation)
	}

	webhookURL := strings.TrimSpace(in.WebhookURL)
	if webhookURL != "" && !validWebhookURL(webhookURL) {
		return CreateMerchantResult{}, fmt.Errorf("%w: webhook_url must be an http(s) URL", ErrValidation)
	}

	feeBps := domain.DefaultFeeBps
	if in.FeeBps != nil {
		feeBps = *in.FeeBps
	}
	if feeBps < 0 || feeBps > 10000 {
		return CreateMerchantResult{}, fmt.Errorf("%w: fee_bps must be between 0 and 10000", ErrValidation)
	}

	keyType, err := parseKeyType(in.KeyType)
	if err != nil {
		return CreateMerchantResult{}, err
	}

	webhookSecret, err := GenerateWebhookSecret()
	if err != nil {
		return CreateMerchantResult{}, fmt.Errorf("service: create merchant: %w", err)
	}

	generated, err := GenerateAPIKey(keyType)
	if err != nil {
		return CreateMerchantResult{}, fmt.Errorf("service: create merchant: %w", err)
	}

	merchant, apiKey, err := s.repo.CreateMerchantWithAPIKey(ctx,
		postgres.CreateMerchantParams{
			BusinessName:  businessName,
			Email:         email,
			FeeBps:        feeBps,
			WebhookURL:    webhookURL,
			WebhookSecret: webhookSecret,
		},
		postgres.NewAPIKeyParams{
			Prefix: generated.Prefix,
			Hash:   generated.Hash,
			Type:   generated.Type,
		},
	)
	if err != nil {
		return CreateMerchantResult{}, fmt.Errorf("service: create merchant: %w", err)
	}

	s.logger.InfoContext(ctx, "merchant provisioned via admin api",
		"merchant_id", merchant.ID, "email", merchant.Email, "key_type", string(keyType), "fee_bps", feeBps)

	return CreateMerchantResult{
		Merchant:        merchant,
		APIKey:          apiKey,
		APIKeyPlaintext: generated.Plaintext,
		WebhookSecret:   webhookSecret,
	}, nil
}

// IssueAPIKey mints a new API key for an existing merchant. The merchant
// need not be active — auth rejects suspended merchants at request time,
// and operations may legitimately pre-issue credentials.
func (s *AdminService) IssueAPIKey(ctx context.Context, merchantID string, in IssueAPIKeyInput) (IssueAPIKeyResult, error) {
	if strings.TrimSpace(merchantID) == "" {
		return IssueAPIKeyResult{}, fmt.Errorf("%w: merchant_id is required", ErrValidation)
	}
	keyType, err := parseKeyType(in.KeyType)
	if err != nil {
		return IssueAPIKeyResult{}, err
	}
	// Existence check first: without it an unknown merchant would surface
	// as a foreign-key violation deep in the insert instead of a 404.
	if _, err := s.repo.FindMerchantByID(ctx, merchantID); err != nil {
		return IssueAPIKeyResult{}, fmt.Errorf("service: issue api key: %w", err)
	}
	generated, err := GenerateAPIKey(keyType)
	if err != nil {
		return IssueAPIKeyResult{}, fmt.Errorf("service: issue api key: %w", err)
	}

	apiKey, err := s.repo.CreateAPIKey(ctx, merchantID,
		postgres.NewAPIKeyParams{
			Prefix: generated.Prefix,
			Hash:   generated.Hash,
			Type:   generated.Type,
		},
		in.RevokeExisting,
	)
	if err != nil {
		return IssueAPIKeyResult{}, fmt.Errorf("service: issue api key: %w", err)
	}

	s.logger.InfoContext(ctx, "api key issued via admin api",
		"merchant_id", merchantID, "key_id", apiKey.ID, "key_type", string(keyType), "revoke_existing", in.RevokeExisting)

	return IssueAPIKeyResult{APIKey: apiKey, Plaintext: generated.Plaintext}, nil
}

// GetMerchant returns a merchant profile for admin inspection. Callers must
// not expose the returned WebhookSecret to merchants API consumers.
func (s *AdminService) GetMerchant(ctx context.Context, merchantID string) (domain.Merchant, error) {
	if strings.TrimSpace(merchantID) == "" {
		return domain.Merchant{}, fmt.Errorf("%w: merchant_id is required", ErrValidation)
	}
	merchant, err := s.repo.FindMerchantByID(ctx, merchantID)
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("service: get merchant: %w", err)
	}
	return merchant, nil
}

// UpdateMerchantStatus sets a merchant's lifecycle state (active/suspended).
// A suspended merchant keeps its keys, accounts, and transaction history —
// only auth changes: the Bearer middleware rejects keys belonging to a
// suspended merchant, so no new charges can be initialized.
func (s *AdminService) UpdateMerchantStatus(ctx context.Context, merchantID string, status domain.MerchantStatus) (domain.Merchant, error) {
	if strings.TrimSpace(merchantID) == "" {
		return domain.Merchant{}, fmt.Errorf("%w: merchant_id is required", ErrValidation)
	}
	if status != domain.MerchantActive && status != domain.MerchantSuspended {
		return domain.Merchant{}, fmt.Errorf("%w: status must be active or suspended", ErrValidation)
	}
	// Existence check first so an unknown merchant returns 404, not a
	// no-op update that looks like success.
	if _, err := s.repo.FindMerchantByID(ctx, merchantID); err != nil {
		return domain.Merchant{}, fmt.Errorf("service: update merchant status: %w", err)
	}
	merchant, err := s.repo.UpdateMerchantStatus(ctx, merchantID, status)
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("service: update merchant status: %w", err)
	}

	s.logger.InfoContext(ctx, "merchant status updated via admin api",
		"merchant_id", merchant.ID, "status", string(status))

	return merchant, nil
}

func parseKeyType(raw string) (domain.APIKeyType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(domain.APIKeyTest):
		return domain.APIKeyTest, nil
	case string(domain.APIKeyLive):
		return domain.APIKeyLive, nil
	default:
		return "", fmt.Errorf("%w: key_type must be test or live", ErrValidation)
	}
}

func validWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
