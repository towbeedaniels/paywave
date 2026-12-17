// Command api is the Paywave HTTP API entrypoint and the application's
// single composition root: config, logger, connection pools, handlers and
// router are wired here and injected into constructors. Nothing else in the
// codebase constructs its own infrastructure.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"paywave/internal/config"
	"paywave/internal/handlers"
	"paywave/internal/httpx"
	"paywave/internal/middleware"
	"paywave/internal/payment/sandbox"
	"paywave/internal/service"
	"paywave/internal/store/postgres"
	"paywave/internal/store/redis"
	"paywave/internal/worker"
)

func main() {
	if err := run(context.Background()); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).
			Error("api exited", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := newLogger(cfg.Env)
	slog.SetDefault(logger)

	// Fail fast on infrastructure: boot only when Postgres and Redis answer.
	startupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(startupCtx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("startup: %w", err)
	}
	defer pool.Close()

	rdb := redis.NewClient(cfg.RedisAddr)
	defer func() { _ = rdb.Close() }()
	if err := redis.Ping(startupCtx, rdb); err != nil {
		return fmt.Errorf("startup: %w", err)
	}

	repo := postgres.NewRepository(pool)

	// Sandbox BaaS provider (real adapters replace this here later).
	// Fails fast without BANK_WEBHOOK_SECRET: an API that cannot verify
	// bank webhooks must not boot.
	provider, err := sandbox.New(cfg.BankWebhookSecret)
	if err != nil {
		return fmt.Errorf("startup: %w", err)
	}

	// Asynq client for enqueue-on-commit; the worker reconciler covers
	// any enqueue lost here (DB outbox is the source of truth).
	dispatcher := worker.NewDispatcher(cfg.RedisAddr)
	defer func() { _ = dispatcher.Close() }()

	chargeService := service.NewChargeService(repo, provider, redis.NewIdempotencyStore(rdb), dispatcher, logger)
	charges := handlers.NewChargeHandler(chargeService, logger)
	bankCredits := handlers.NewBankWebhookHandler(
		service.NewBankWebhookService(repo, provider, dispatcher, logger), logger)
	authMiddleware := middleware.Authenticate(repo, logger)

	// Merchant onboarding behind the shared admin credential (disabled with
	// 503 until ADMIN_API_KEY is configured).
	admin := handlers.NewAdminHandler(service.NewAdminService(repo, logger), logger)
	adminMiddleware := middleware.AdminAuthenticate(cfg.AdminAPIKey, logger)
	if cfg.AdminAPIKey == "" {
		logger.Warn("admin api disabled: ADMIN_API_KEY is not set")
	}

	// Merchant self-serve behind Bearer API-key auth.
	self := handlers.NewSelfHandler(service.NewSelfService(repo, logger), logger)

	health := handlers.NewHealthHandler(pool, redis.NewPinger(rdb), cfg.ReadinessTimeout)

	router := chi.NewRouter()
	router.Use(chimiddleware.RequestID)
	router.Use(middleware.RequestLogger(logger))
	router.Use(chimiddleware.Recoverer)
	// CORS for merchant dashboards on other origins (dev: localhost:3000).
	router.Use(middleware.CORS(cfg.CORSAllowedOrigins))
	router.Get("/healthz", health.Liveness)
	router.Get("/readyz", health.Readiness)
	router.Post("/internal/webhooks/bank", bankCredits.ProcessBankWebhook)
	router.Route("/v1", func(r chi.Router) {
		r.Route("/admin", func(r chi.Router) {
			r.Use(adminMiddleware)
			r.Post("/merchants", admin.CreateMerchant)
			r.Post("/merchants/{merchant_id}/api-keys", admin.IssueAPIKey)
			r.Get("/merchants/{merchant_id}", admin.GetMerchant)
			r.Patch("/merchants/{merchant_id}/status", admin.UpdateMerchantStatus)
		})
		r.Group(func(r chi.Router) {
			r.Use(authMiddleware)
			r.Post("/charges/initialize", charges.Initialize)
			r.Get("/transactions", charges.ListTransactions)
			r.Get("/transactions/{reference}", charges.GetTransaction)
			r.Post("/charges/{reference}/capture", charges.CaptureCardCharge)
			r.Post("/charges/{reference}/refund", charges.Refund)
			r.Get("/me", self.GetProfile)
			r.Get("/me/summary", self.GetSummary)
			r.Get("/me/webhook-deliveries", self.ListWebhookDeliveries)
			r.Post("/me/api-keys", self.RotateAPIKey)
			r.Patch("/me/webhook-url", self.UpdateWebhookURL)
		})
	})
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, http.StatusNotFound, "route not found")
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, http.StatusMethodNotAllowed, "method not allowed")
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancelShutdown()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		// ListenAndServe returns ErrServerClosed once Shutdown completes.
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		logger.Info("api stopped")
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	}
}

func newLogger(env string) *slog.Logger {
	level := slog.LevelInfo
	if env == "local" || env == "development" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}
