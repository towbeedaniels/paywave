package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"paywave/internal/domain"
	"paywave/internal/store/postgres"
)

// SelfRepository is the persistence port for merchant self-serve operations.
type SelfRepository interface {
	FindMerchantByID(ctx context.Context, id string) (domain.Merchant, error)
	CreateAPIKey(ctx context.Context, merchantID string, params postgres.NewAPIKeyParams, revokeExisting bool) (domain.APIKey, error)
	UpdateWebhookURL(ctx context.Context, id string, webhookURL *string) (domain.Merchant, error)
}

// SelfService powers merchant self-serve: profile lookup, API key rotation,
// and webhook URL updates — all scoped to the authenticated merchant's own
// account.
type SelfService struct {
	repo   SelfRepository
	logger *slog.Logger
}

// NewSelfService wires the self-serve use case.
func NewSelfService(repo SelfRepository, logger *slog.Logger) *SelfService {
	if logger == nil {
		logger = slog.Default()
	}
	return &SelfService{repo: repo, logger: logger}
}

// GetProfile returns the merchant's own profile. The webhook secret is
// omitted: self-serve profiles are for inspection, not credential retrieval.
func (s *SelfService) GetProfile(ctx context.Context, merchantID string) (domain.Merchant, error) {
	if strings.TrimSpace(merchantID) == "" {
		return domain.Merchant{}, fmt.Errorf("%w: merchant_id is required", ErrValidation)
	}
	merchant, err := s.repo.FindMerchantByID(ctx, merchantID)
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("service: get profile: %w", err)
	}
	return merchant, nil
}

// RotateAPIKey mints a new API key for the authenticated merchant and
// revokes all other non-expiring keys in the same operation. The plaintext
// key is shown once and never stored or logged.
func (s *SelfService) RotateAPIKey(ctx context.Context, merchantID string) (IssueAPIKeyResult, error) {
	if strings.TrimSpace(merchantID) == "" {
		return IssueAPIKeyResult{}, fmt.Errorf("%w: merchant_id is required", ErrValidation)
	}
	// Existence check first.
	if _, err := s.repo.FindMerchantByID(ctx, merchantID); err != nil {
		return IssueAPIKeyResult{}, fmt.Errorf("service: rotate api key: %w", err)
	}
	generated, err := GenerateAPIKey(domain.APIKeyTest)
	if err != nil {
		return IssueAPIKeyResult{}, fmt.Errorf("service: rotate api key: %w", err)
	}

	apiKey, err := s.repo.CreateAPIKey(ctx, merchantID,
		postgres.NewAPIKeyParams{
			Prefix: generated.Prefix,
			Hash:   generated.Hash,
			Type:   generated.Type,
		},
		true, // revokeExisting: old key stops working
	)
	if err != nil {
		return IssueAPIKeyResult{}, fmt.Errorf("service: rotate api key: %w", err)
	}

	s.logger.InfoContext(ctx, "api key rotated via self-serve",
		"merchant_id", merchantID, "key_id", apiKey.ID)

	return IssueAPIKeyResult{APIKey: apiKey, Plaintext: generated.Plaintext}, nil
}

// UpdateWebhookURL updates the merchant's outbound webhook URL. Empty clears
// it.
func (s *SelfService) UpdateWebhookURL(ctx context.Context, merchantID string, webhookURL *string) (domain.Merchant, error) {
	if strings.TrimSpace(merchantID) == "" {
		return domain.Merchant{}, fmt.Errorf("%w: merchant_id is required", ErrValidation)
	}
	merchant, err := s.repo.UpdateWebhookURL(ctx, merchantID, webhookURL)
	if err != nil {
		return domain.Merchant{}, fmt.Errorf("service: update webhook url: %w", err)
	}
	return merchant, nil
}
