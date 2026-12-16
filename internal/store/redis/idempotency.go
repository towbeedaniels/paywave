package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"paywave/internal/domain"
)

const (
	// Processing claims expire quickly: a crashed request must not block
	// the key forever. Completed records are the 24h replay window.
	processingTTL = 60 * time.Second
	completedTTL  = 24 * time.Hour
)

// IdempotencyStore is the Redis-backed implementation of the service
// layer's idempotency port. Keys are scoped per merchant so one
// merchant's key can never replay another's charge.
type IdempotencyStore struct {
	client *goredis.Client
}

// NewIdempotencyStore wraps a go-redis client.
func NewIdempotencyStore(client *goredis.Client) *IdempotencyStore {
	return &IdempotencyStore{client: client}
}

func idempotencyKey(merchantID, key string) string {
	return "paywave:idempotency:" + merchantID + ":" + key
}

// Claim attempts to take ownership of an idempotency key. claimed=true
// means the caller now owns the processing slot and must Complete or
// Release it. claimed=false returns the existing record (processing or
// completed) for the caller to interpret.
func (s *IdempotencyStore) Claim(ctx context.Context, merchantID, key, fingerprint string) (record *domain.IdempotencyRecord, claimed bool, err error) {
	pending, err := json.Marshal(domain.IdempotencyRecord{
		State:       domain.IdempotencyProcessing,
		Fingerprint: fingerprint,
	})
	if err != nil {
		return nil, false, fmt.Errorf("redis idempotency: marshal claim: %w", err)
	}

	ok, err := s.client.SetNX(ctx, idempotencyKey(merchantID, key), pending, processingTTL).Result()
	if err != nil {
		return nil, false, fmt.Errorf("redis idempotency: claim: %w", err)
	}
	if ok {
		return &domain.IdempotencyRecord{State: domain.IdempotencyProcessing, Fingerprint: fingerprint}, true, nil
	}

	// Lost the race (or a replay): read whatever is stored now.
	raw, err := s.client.Get(ctx, idempotencyKey(merchantID, key)).Bytes()
	if errors.Is(err, goredis.Nil) {
		// The previous claim expired between SetNX and Get; report a
		// synthetic processing record so the caller answers 409 and the
		// client retries rather than double-charging.
		return &domain.IdempotencyRecord{State: domain.IdempotencyProcessing, Fingerprint: fingerprint}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("redis idempotency: read claim: %w", err)
	}
	var existing domain.IdempotencyRecord
	if err := json.Unmarshal(raw, &existing); err != nil {
		return nil, false, fmt.Errorf("redis idempotency: decode claim: %w", err)
	}
	return &existing, false, nil
}

// Complete marks a claimed key completed with the transaction reference
// it produced, for the full replay window.
func (s *IdempotencyStore) Complete(ctx context.Context, merchantID, key, fingerprint, reference string) error {
	done, err := json.Marshal(domain.IdempotencyRecord{
		State:       domain.IdempotencyCompleted,
		Fingerprint: fingerprint,
		Reference:   reference,
	})
	if err != nil {
		return fmt.Errorf("redis idempotency: marshal completion: %w", err)
	}
	if err := s.client.Set(ctx, idempotencyKey(merchantID, key), done, completedTTL).Err(); err != nil {
		return fmt.Errorf("redis idempotency: complete: %w", err)
	}
	return nil
}

// Release frees a processing claim after a failed attempt so the client
// can retry with the same key. A fingerprint mismatch means the slot may
// have been reclaimed by someone else; leave it alone then.
func (s *IdempotencyStore) Release(ctx context.Context, merchantID, key, fingerprint string) error {
	raw, err := s.client.Get(ctx, idempotencyKey(merchantID, key)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("redis idempotency: read before release: %w", err)
	}
	var current domain.IdempotencyRecord
	if err := json.Unmarshal(raw, &current); err != nil {
		return fmt.Errorf("redis idempotency: decode before release: %w", err)
	}
	if current.State != domain.IdempotencyProcessing || current.Fingerprint != fingerprint {
		return nil
	}
	if err := s.client.Del(ctx, idempotencyKey(merchantID, key)).Err(); err != nil {
		return fmt.Errorf("redis idempotency: release: %w", err)
	}
	return nil
}
