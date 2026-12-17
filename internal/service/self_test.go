package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"paywave/internal/domain"
	"paywave/internal/store/postgres"
)

// fakeSelfRepo implements SelfRepository for tests.
type fakeSelfRepo struct {
	merchant       domain.Merchant
	merchantFound  bool
	webhookURL     *string
	updateErr      bool
	rotateErr      bool
	rotateCalls    int
	lastRotateRev  bool
	lastWebhookURL *string
}

func (f *fakeSelfRepo) FindMerchantByID(_ context.Context, id string) (domain.Merchant, error) {
	if !f.merchantFound || f.merchant.ID != id {
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by id: %w", domain.ErrNotFound)
	}
	return f.merchant, nil
}

func (f *fakeSelfRepo) CreateAPIKey(_ context.Context, merchantID string, params postgres.NewAPIKeyParams, revokeExisting bool) (domain.APIKey, error) {
	f.rotateCalls++
	f.lastRotateRev = revokeExisting
	if f.rotateErr {
		return domain.APIKey{}, fmt.Errorf("postgres: create api key: db down")
	}
	return domain.APIKey{
		ID:         "key-new",
		MerchantID: merchantID,
		KeyPrefix:  params.Prefix,
		KeyType:    params.Type,
	}, nil
}

func (f *fakeSelfRepo) UpdateWebhookURL(_ context.Context, id string, webhookURL *string) (domain.Merchant, error) {
	if !f.merchantFound || f.merchant.ID != id {
		return domain.Merchant{}, fmt.Errorf("postgres: update webhook url: %w", domain.ErrNotFound)
	}
	if f.updateErr {
		return domain.Merchant{}, fmt.Errorf("postgres: update webhook url: db down")
	}
	f.lastWebhookURL = webhookURL
	m := f.merchant
	if webhookURL != nil && *webhookURL != "" {
		m.WebhookURL = webhookURL
	} else {
		m.WebhookURL = nil
	}
	return m, nil
}

func TestSelfGetProfile(t *testing.T) {
	merchant := domain.Merchant{ID: "m-1", BusinessName: "Ada Ventures", Email: "ada@example.ng"}
	repo := &fakeSelfRepo{merchant: merchant, merchantFound: true}
	svc := NewSelfService(repo, nil)

	got, err := svc.GetProfile(context.Background(), "m-1")
	if err != nil || got.ID != "m-1" {
		t.Fatalf("GetProfile = %+v, %v; want merchant, nil", got, err)
	}
	// Webhook secret must not be leaked.
	if got.WebhookSecret != nil {
		t.Error("webhook secret leaked in profile")
	}

	if _, err := svc.GetProfile(context.Background(), "unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetProfile(unknown) error = %v, want ErrNotFound", err)
	}
}

func TestSelfRotateAPIKey(t *testing.T) {
	merchant := domain.Merchant{ID: "m-1", Status: domain.MerchantActive}
	repo := &fakeSelfRepo{merchant: merchant, merchantFound: true}
	svc := NewSelfService(repo, nil)

	result, err := svc.RotateAPIKey(context.Background(), "m-1")
	if err != nil {
		t.Fatalf("RotateAPIKey: %v", err)
	}
	if !strings.HasPrefix(result.Plaintext, "sk_test_") {
		t.Errorf("plaintext = %q, want sk_test_ prefix", result.Plaintext)
	}
	if !repo.lastRotateRev {
		t.Error("revoke_existing should be true for rotation")
	}
	if repo.rotateCalls != 1 {
		t.Errorf("rotate calls = %d, want 1", repo.rotateCalls)
	}

	// Unknown merchant.
	if _, err := svc.RotateAPIKey(context.Background(), "unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("RotateAPIKey(unknown) error = %v, want ErrNotFound", err)
	}
	if repo.rotateCalls != 1 {
		t.Errorf("rotate calls after unknown = %d, want 1 (no call)", repo.rotateCalls)
	}
}

func TestSelfUpdateWebhookURL(t *testing.T) {
	merchant := domain.Merchant{ID: "m-1"}
	repo := &fakeSelfRepo{merchant: merchant, merchantFound: true}
	svc := NewSelfService(repo, nil)

	url := "https://example.ng/webhooks"
	got, err := svc.UpdateWebhookURL(context.Background(), "m-1", &url)
	if err != nil || got.WebhookURL == nil || *got.WebhookURL != url {
		t.Fatalf("UpdateWebhookURL = %+v, %v; want url set, nil", got, err)
	}

	// Clear the webhook URL.
	empty := ""
	got, err = svc.UpdateWebhookURL(context.Background(), "m-1", &empty)
	if err != nil || got.WebhookURL != nil {
		t.Fatalf("UpdateWebhookURL(empty) = %+v, %v; want nil, nil", got, err)
	}

	// Unknown merchant.
	if _, err := svc.UpdateWebhookURL(context.Background(), "unknown", &url); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("UpdateWebhookURL(unknown) error = %v, want ErrNotFound", err)
	}
}

func (f *fakeSelfRepo) FindPayableAccount(_ context.Context, merchantID string) (string, error) {
	if !f.merchantFound || f.merchant.ID != merchantID {
		return "", fmt.Errorf("postgres: find payable account: %w", domain.ErrNotFound)
	}
	return "acct-payable-" + merchantID, nil
}

func (f *fakeSelfRepo) AccountBalance(_ context.Context, accountID string) (int64, error) {
	return 150000, nil
}

func (f *fakeSelfRepo) TransactionStats(_ context.Context, merchantID string) (map[string]int64, int64, int64, error) {
	if !f.merchantFound || f.merchant.ID != merchantID {
		return nil, 0, 0, fmt.Errorf("postgres: transaction stats: %w", domain.ErrNotFound)
	}
	return map[string]int64{"success": 1, "pending": 2}, 250000, 3750, nil
}

func (f *fakeSelfRepo) ListWebhookDeliveriesByMerchant(_ context.Context, merchantID string, limit, offset int) ([]domain.WebhookDelivery, error) {
	if !f.merchantFound || f.merchant.ID != merchantID {
		return nil, fmt.Errorf("postgres: list webhook deliveries: %w", domain.ErrNotFound)
	}
	return []domain.WebhookDelivery{
		{ID: "d-1", MerchantID: merchantID, EventType: "charge.success", Endpoint: "https://example.ng/hooks", Status: domain.WebhookDeliverySuccess, Attempts: 1},
	}, nil
}
