package domain

// Idempotency record states stored in Redis for a merchant-supplied
// Idempotency-Key. A record is claimed in "processing" state before the
// charge work runs, then completed with the resulting transaction
// reference; a replay with the same key and fingerprint returns the
// completed reference instead of creating a second charge.
const (
	IdempotencyProcessing = "processing"
	IdempotencyCompleted  = "completed"
)

// IdempotencyRecord is the value stored under an idempotency key.
type IdempotencyRecord struct {
	State       string `json:"state"`
	Fingerprint string `json:"fingerprint"`
	Reference   string `json:"reference,omitempty"`
}
