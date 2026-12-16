// Command worker is the Paywave webhook dispatcher: an asynq server
// delivering outbound merchant webhooks, plus a reconciler that
// enqueues due pending deliveries from the database outbox. It is the
// second composition root; delivery policy lives in
// internal/service.WebhookDeliveryService.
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

	"paywave/internal/config"
	"paywave/internal/service"
	"paywave/internal/store/postgres"
	"paywave/internal/store/redis"
	"paywave/internal/worker"
)

func main() {
	if err := run(context.Background()); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).
			Error("worker exited", "error", err)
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
	deliverer := service.NewWebhookDeliveryService(repo, &http.Client{Timeout: 5 * time.Second}, logger)

	dispatcher := worker.NewDispatcher(cfg.RedisAddr)
	defer func() { _ = dispatcher.Close() }()

	reconciler := worker.NewReconciler(repo, dispatcher, logger)
	go reconciler.Run(ctx)

	srv := worker.NewServer(cfg.RedisAddr)
	mux := worker.NewServeMux(deliverer, logger)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("worker listening", "redis", cfg.RedisAddr, "env", cfg.Env)
		errCh <- srv.Run(mux)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
		srv.Shutdown()
		if err := <-errCh; err != nil && !errors.Is(err, context.Canceled) {
			// asynq reports its own shutdown; only surface real errors.
			logger.Warn("worker stopped with error", "error", err)
		}
		logger.Info("worker stopped")
		return nil
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	}
}

func newLogger(env string) *slog.Logger {
	level := slog.LevelInfo
	if env == "local" || env == "development" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}
