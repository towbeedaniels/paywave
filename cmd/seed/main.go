// Command seed provisions a merchant for local/sandbox use: a merchant row,
// its merchant_payable ledger account, a fresh sk_test_ API key, and (for new
// merchants) a webhook signing secret. There is no merchant onboarding API in
// the MVP — this CLI is it.
//
// The generated API key plaintext and (for a new merchant) the webhook secret
// are printed exactly once, to stdout, for the operator to save. They are
// never logged through slog and must never be committed. Re-running with the
// same email finds the merchant and mints an additional key instead of
// failing on the unique email index.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"paywave/internal/config"
	"paywave/internal/domain"
	"paywave/internal/service"
	"paywave/internal/store/postgres"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	businessName := fs.String("business-name", "Paywave Test Merchant", "merchant business name")
	email := fs.String("email", "test-merchant@example.ng", "merchant contact email (merchant identity on re-runs)")
	webhookURL := fs.String("webhook-url", "https://example.ng/webhooks/paywave", "merchant webhook endpoint URL")
	revokeExisting := fs.Bool("revoke-existing", false, "revoke the merchant's existing keys when issuing a new one (existing-merchant re-runs only)")
	feeBps := fs.Int64("fee-bps", domain.DefaultFeeBps, "gateway fee in basis points (150 = 1.5%; new merchants only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	*email = strings.ToLower(strings.TrimSpace(*email))
	if strings.TrimSpace(*businessName) == "" {
		return fmt.Errorf("-business-name must not be empty")
	}
	if !strings.Contains(*email, "@") {
		return fmt.Errorf("-email %q must look like an email address", *email)
	}
	if *feeBps < 0 || *feeBps > 10000 {
		return fmt.Errorf("-fee-bps %d out of range 0..10000", *feeBps)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	startupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := postgres.NewPool(startupCtx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	repo := postgres.NewRepository(pool)

	generated, err := service.GenerateAPIKey(domain.APIKeyTest)
	if err != nil {
		return err
	}
	keyParams := postgres.NewAPIKeyParams{
		Prefix: generated.Prefix,
		Hash:   generated.Hash,
		Type:   generated.Type,
	}

	merchant, lookupErr := repo.FindMerchantByEmail(ctx, *email)
	if lookupErr != nil && !errors.Is(lookupErr, domain.ErrNotFound) {
		return fmt.Errorf("look up merchant: %w", lookupErr)
	}

	if errors.Is(lookupErr, domain.ErrNotFound) {
		return createMerchant(ctx, repo, *businessName, *email, *feeBps, *webhookURL, generated, keyParams)
	}
	return addKey(ctx, repo, merchant, generated, keyParams, *revokeExisting)
}

func createMerchant(
	ctx context.Context,
	repo *postgres.Repository,
	businessName, email string,
	feeBps int64,
	webhookURL string,
	generated service.GeneratedAPIKey,
	keyParams postgres.NewAPIKeyParams,
) error {
	webhookSecret, err := service.GenerateWebhookSecret()
	if err != nil {
		return err
	}
	merchant, apiKey, err := repo.CreateMerchantWithAPIKey(ctx, postgres.CreateMerchantParams{
		BusinessName:  businessName,
		Email:         email,
		FeeBps:        feeBps,
		WebhookURL:    webhookURL,
		WebhookSecret: webhookSecret,
	}, keyParams)
	if err != nil {
		return fmt.Errorf("create merchant: %w", err)
	}

	fmt.Println("created merchant")
	fmt.Printf("merchant_id:     %s\n", merchant.ID)
	fmt.Printf("email:           %s\n", merchant.Email)
	fmt.Printf("business_name:   %s\n", merchant.BusinessName)
	fmt.Printf("fee_bps:         %d\n", merchant.FeeBps)
	fmt.Printf("webhook_url:     %s\n", deref(merchant.WebhookURL))
	fmt.Printf("account_code:    %s\n", postgres.MerchantPayableCode(merchant.ID))
	fmt.Printf("api_key_id:      %s\n", apiKey.ID)
	fmt.Printf("api_key:         %s\n", generated.Plaintext)
	fmt.Printf("webhook_secret:  %s\n", webhookSecret)
	fmt.Println()
	fmt.Println("Save the api_key and webhook_secret now — the key is shown once (only its hash is stored).")
	return nil
}

func addKey(
	ctx context.Context,
	repo *postgres.Repository,
	merchant domain.Merchant,
	generated service.GeneratedAPIKey,
	keyParams postgres.NewAPIKeyParams,
	revokeExisting bool,
) error {
	apiKey, err := repo.CreateAPIKey(ctx, merchant.ID, keyParams, revokeExisting)
	if err != nil {
		return fmt.Errorf("create api key: %w", err)
	}

	if revokeExisting {
		fmt.Printf("merchant already exists (%s); created a new API key and revoked the previous keys\n", merchant.Email)
	} else {
		fmt.Printf("merchant already exists (%s); created a new API key (previous keys remain valid)\n", merchant.Email)
	}
	fmt.Printf("merchant_id:     %s\n", merchant.ID)
	fmt.Printf("webhook_url:     %s\n", deref(merchant.WebhookURL))
	fmt.Printf("api_key_id:      %s\n", apiKey.ID)
	fmt.Printf("api_key:         %s\n", generated.Plaintext)
	fmt.Println()
	fmt.Println("Save the api_key now — it is shown once (only its hash is stored).")
	return nil
}

func deref(s *string) string {
	if s == nil {
		return "(none)"
	}
	return *s
}
