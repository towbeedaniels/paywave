package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"paywave/internal/domain"
	"paywave/internal/store/postgres"
)

type fakeAdminRepo struct {
	merchant       domain.Merchant
	merchantFound  bool
	duplicateEmail bool
	updateErr      bool

	createMerchantCalls int
	lastMerchantParams  postgres.CreateMerchantParams
	lastKeyParams       postgres.NewAPIKeyParams

	createKeyCalls int
	lastRevoke     bool

	updateStatusCalls int
	lastStatus        domain.MerchantStatus
	lastUpdateID      string
}

func (f *fakeAdminRepo) CreateMerchantWithAPIKey(_ context.Context, params postgres.CreateMerchantParams, key postgres.NewAPIKeyParams) (domain.Merchant, domain.APIKey, error) {
	f.createMerchantCalls++
	f.lastMerchantParams = params
	f.lastKeyParams = key
	if f.duplicateEmail {
		return domain.Merchant{}, domain.APIKey{}, fmt.Errorf("postgres: insert merchant: %w", domain.ErrMerchantEmailExists)
	}
	m := domain.Merchant{
		ID:           "11111111-1111-4111-8111-111111111111",
		BusinessName: params.BusinessName,
		Email:        strings.ToLower(params.Email),
		FeeBps:       params.FeeBps,
		Status:       domain.MerchantActive,
	}
	if params.WebhookSecret != "" {
		s := params.WebhookSecret
		m.WebhookSecret = &s
	}
	k := domain.APIKey{ID: "key-1", MerchantID: m.ID, KeyPrefix: key.Prefix, KeyType: key.Type}
	return m, k, nil
}

func (f *fakeAdminRepo) CreateAPIKey(_ context.Context, merchantID string, params postgres.NewAPIKeyParams, revokeExisting bool) (domain.APIKey, error) {
	f.createKeyCalls++
	f.lastKeyParams = params
	f.lastRevoke = revokeExisting
	return domain.APIKey{
		ID: "key-2", MerchantID: merchantID, KeyPrefix: params.Prefix, KeyType: params.Type,
	}, nil
}

func (f *fakeAdminRepo) FindMerchantByID(_ context.Context, id string) (domain.Merchant, error) {
	if !f.merchantFound || f.merchant.ID != id {
		return domain.Merchant{}, fmt.Errorf("postgres: merchant by id: %w", domain.ErrNotFound)
	}
	return f.merchant, nil
}

func (f *fakeAdminRepo) UpdateMerchantStatus(_ context.Context, id string, status domain.MerchantStatus) (domain.Merchant, error) {
	f.updateStatusCalls++
	f.lastStatus = status
	f.lastUpdateID = id
	if f.updateErr {
		return domain.Merchant{}, fmt.Errorf("postgres: update merchant status: db down")
	}
	m := f.merchant
	m.Status = status
	m.UpdatedAt = time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	return m, nil
}

func TestCreateMerchantDefaults(t *testing.T) {
	repo := &fakeAdminRepo{merchantFound: true, merchant: domain.Merchant{ID: "11111111-1111-4111-8111-111111111111"}}
	svc := NewAdminService(repo, nil)

	res, err := svc.CreateMerchant(context.Background(), CreateMerchantInput{
		BusinessName: "Ada Ventures",
		Email:        "Ada@Example.ng",
		WebhookURL:   "https://example.ng/hooks",
	})
	if err != nil {
		t.Fatalf("CreateMerchant() error = %v, want nil", err)
	}
	if !strings.HasPrefix(res.APIKeyPlaintext, "sk_test_") {
		t.Errorf("plaintext = %q, want sk_test_ prefix", res.APIKeyPlaintext)
	}
	if !strings.HasPrefix(res.WebhookSecret, "whsec_test_") {
		t.Errorf("webhook secret = %q, want whsec_test_ prefix", res.WebhookSecret)
	}
	if repo.lastMerchantParams.FeeBps != domain.DefaultFeeBps {
		t.Errorf("repo fee = %d, want default %d", repo.lastMerchantParams.FeeBps, domain.DefaultFeeBps)
	}
	if repo.lastMerchantParams.WebhookSecret != res.WebhookSecret {
		t.Errorf("repo webhook secret param differs from returned secret")
	}
	if len(repo.lastKeyParams.Hash) != 64 {
		t.Errorf("stored hash length = %d, want 64 hex chars", len(repo.lastKeyParams.Hash))
	}
	if res.Merchant.Email != "ada@example.ng" {
		t.Errorf("merchant email = %q, want lowercased", res.Merchant.Email)
	}
}

func TestCreateMerchantLiveKeyAndExplicitFee(t *testing.T) {
	repo := &fakeAdminRepo{}
	svc := NewAdminService(repo, nil)
	fee := int64(200)

	res, err := svc.CreateMerchant(context.Background(), CreateMerchantInput{
		BusinessName: "Live Co",
		Email:        "live@example.ng",
		FeeBps:       &fee,
		KeyType:      "live",
	})
	if err != nil {
		t.Fatalf("CreateMerchant() error = %v, want nil", err)
	}
	if !strings.HasPrefix(res.APIKeyPlaintext, "sk_live_") {
		t.Errorf("plaintext = %q, want sk_live_ prefix", res.APIKeyPlaintext)
	}
	if repo.lastKeyParams.Type != domain.APIKeyLive {
		t.Errorf("key type param = %q, want live", repo.lastKeyParams.Type)
	}
	if repo.lastMerchantParams.FeeBps != 200 {
		t.Errorf("repo fee = %d, want 200", repo.lastMerchantParams.FeeBps)
	}
}

func TestCreateMerchantValidation(t *testing.T) {
	negFee := int64(-1)
	bigFee := int64(10001)
	cases := []struct {
		name string
		in   CreateMerchantInput
	}{
		{"missing business", CreateMerchantInput{Email: "a@b.ng"}},
		{"bad email", CreateMerchantInput{BusinessName: "Co", Email: "nope"}},
		{"missing email", CreateMerchantInput{BusinessName: "Co"}},
		{"non-http webhook", CreateMerchantInput{BusinessName: "Co", Email: "a@b.ng", WebhookURL: "ftp://example.ng/hook"}},
		{"webhook without host", CreateMerchantInput{BusinessName: "Co", Email: "a@b.ng", WebhookURL: "https:///hook"}},
		{"negative fee", CreateMerchantInput{BusinessName: "Co", Email: "a@b.ng", FeeBps: &negFee}},
		{"fee too large", CreateMerchantInput{BusinessName: "Co", Email: "a@b.ng", FeeBps: &bigFee}},
		{"bad key type", CreateMerchantInput{BusinessName: "Co", Email: "a@b.ng", KeyType: "prod"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeAdminRepo{}
			svc := NewAdminService(repo, nil)
			if _, err := svc.CreateMerchant(context.Background(), tc.in); !errors.Is(err, ErrValidation) {
				t.Fatalf("CreateMerchant() error = %v, want ErrValidation", err)
			}
			if repo.createMerchantCalls != 0 {
				t.Errorf("repo create calls = %d, want 0 (validation before persistence)", repo.createMerchantCalls)
			}
		})
	}
}

func TestCreateMerchantDuplicateEmail(t *testing.T) {
	repo := &fakeAdminRepo{duplicateEmail: true}
	svc := NewAdminService(repo, nil)

	_, err := svc.CreateMerchant(context.Background(), CreateMerchantInput{
		BusinessName: "Co", Email: "dup@example.ng",
	})
	if !errors.Is(err, domain.ErrMerchantEmailExists) {
		t.Fatalf("CreateMerchant() error = %v, want ErrMerchantEmailExists", err)
	}
}

func TestIssueAPIKey(t *testing.T) {
	merchant := domain.Merchant{ID: "11111111-1111-4111-8111-111111111111", Status: domain.MerchantActive}
	repo := &fakeAdminRepo{merchant: merchant, merchantFound: true}
	svc := NewAdminService(repo, nil)

	res, err := svc.IssueAPIKey(context.Background(), merchant.ID, IssueAPIKeyInput{RevokeExisting: true})
	if err != nil {
		t.Fatalf("IssueAPIKey() error = %v, want nil", err)
	}
	if !strings.HasPrefix(res.Plaintext, "sk_test_") {
		t.Errorf("plaintext = %q, want sk_test_ prefix", res.Plaintext)
	}
	if !repo.lastRevoke {
		t.Errorf("revoke_existing not passed through to repo")
	}
	if repo.lastKeyParams.Type != domain.APIKeyTest {
		t.Errorf("key type = %q, want test default", repo.lastKeyParams.Type)
	}
}

func TestIssueAPIKeyUnknownMerchant(t *testing.T) {
	repo := &fakeAdminRepo{merchantFound: false}
	svc := NewAdminService(repo, nil)

	_, err := svc.IssueAPIKey(context.Background(), "22222222-2222-4222-8222-222222222222", IssueAPIKeyInput{})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("IssueAPIKey() error = %v, want ErrNotFound", err)
	}
	if repo.createKeyCalls != 0 {
		t.Errorf("repo create key calls = %d, want 0 for unknown merchant", repo.createKeyCalls)
	}
}

func TestGetMerchant(t *testing.T) {
	merchant := domain.Merchant{ID: "11111111-1111-4111-8111-111111111111", Email: "a@b.ng"}
	repo := &fakeAdminRepo{merchant: merchant, merchantFound: true}
	svc := NewAdminService(repo, nil)

	got, err := svc.GetMerchant(context.Background(), merchant.ID)
	if err != nil || got.ID != merchant.ID {
		t.Fatalf("GetMerchant() = %+v, %v; want merchant, nil", got, err)
	}
	if _, err := svc.GetMerchant(context.Background(), "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetMerchant(unknown) error = %v, want ErrNotFound", err)
	}
}

func TestUpdateMerchantStatus(t *testing.T) {
	merchant := domain.Merchant{
		ID:            "11111111-1111-4111-8111-111111111111",
		Status:        domain.MerchantActive,
		WebhookSecret: ptrString("whsec_test_secret"),
	}
	repo := &fakeAdminRepo{merchant: merchant, merchantFound: true}
	svc := NewAdminService(repo, nil)

	got, err := svc.UpdateMerchantStatus(context.Background(), merchant.ID, domain.MerchantSuspended)
	if err != nil {
		t.Fatalf("UpdateMerchantStatus(suspend) error = %v, want nil", err)
	}
	if got.Status != domain.MerchantSuspended {
		t.Errorf("status = %q, want suspended", got.Status)
	}
	if repo.updateStatusCalls != 1 || repo.lastUpdateID != merchant.ID || repo.lastStatus != domain.MerchantSuspended {
		t.Errorf("repo call: calls=%d id=%q status=%q", repo.updateStatusCalls, repo.lastUpdateID, repo.lastStatus)
	}

	// Reactivate.
	got, err = svc.UpdateMerchantStatus(context.Background(), merchant.ID, domain.MerchantActive)
	if err != nil || got.Status != domain.MerchantActive {
		t.Fatalf("UpdateMerchantStatus(reactivate) = %+v, %v; want active, nil", got, err)
	}
}

func TestUpdateMerchantStatusValidation(t *testing.T) {
	repo := &fakeAdminRepo{merchantFound: true}
	svc := NewAdminService(repo, nil)

	_, err := svc.UpdateMerchantStatus(context.Background(), "", domain.MerchantSuspended)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("empty id error = %v, want ErrValidation", err)
	}
	_, err = svc.UpdateMerchantStatus(context.Background(), "m-1", domain.MerchantStatus("frozen"))
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("bad status error = %v, want ErrValidation", err)
	}
	if repo.updateStatusCalls != 0 {
		t.Errorf("repo update calls = %d, want 0 (validation before persistence)", repo.updateStatusCalls)
	}
}

func TestUpdateMerchantStatusUnknownMerchant(t *testing.T) {
	repo := &fakeAdminRepo{merchantFound: false}
	svc := NewAdminService(repo, nil)

	_, err := svc.UpdateMerchantStatus(context.Background(), "22222222-2222-4222-8222-222222222222", domain.MerchantSuspended)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown merchant error = %v, want ErrNotFound", err)
	}
	if repo.updateStatusCalls != 0 {
		t.Errorf("repo update calls = %d, want 0 for unknown merchant", repo.updateStatusCalls)
	}
}

func TestUpdateMerchantStatusRepoError(t *testing.T) {
	repo := &fakeAdminRepo{merchant: domain.Merchant{ID: "m-1"}, merchantFound: true, updateErr: true}
	svc := NewAdminService(repo, nil)

	_, err := svc.UpdateMerchantStatus(context.Background(), "m-1", domain.MerchantSuspended)
	if !strings.Contains(err.Error(), "db down") {
		t.Fatalf("repo error not propagated: %v", err)
	}
	if repo.updateStatusCalls != 1 {
		t.Errorf("repo update calls = %d, want 1", repo.updateStatusCalls)
	}
}

func ptrString(s string) *string { return &s }
