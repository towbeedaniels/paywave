package domain

import "time"

// WebhookDeliveryStatus is the lifecycle state of an outbound merchant
// webhook. Retry policy lives in attempts/next_attempt_at while pending.
type WebhookDeliveryStatus string

const (
	WebhookDeliveryPending WebhookDeliveryStatus = "pending"
	WebhookDeliverySuccess WebhookDeliveryStatus = "success"
	WebhookDeliveryFailed  WebhookDeliveryStatus = "failed"
)

// WebhookDelivery mirrors a webhook_deliveries row. Payload holds the
// exact bytes that were (and will be) sent and signed. WebhookSecret is
// joined from the merchant for the dispatcher and is never persisted on
// the delivery row itself.
type WebhookDelivery struct {
	ID               string
	MerchantID       string
	TransactionID    *string
	EventType        string
	Endpoint         string
	Payload          []byte
	Status           WebhookDeliveryStatus
	Attempts         int
	LastError        *string
	LastResponseCode *int
	LastAttemptAt    *time.Time
	NextAttemptAt    *time.Time
	DeliveredAt      *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time

	WebhookSecret *string
}

// RecordDeliveryAttemptParams is the outcome of one delivery attempt.
type RecordDeliveryAttemptParams struct {
	Status        WebhookDeliveryStatus
	ResponseCode  *int
	Error         string // empty clears last_error
	NextAttemptAt *time.Time
	DeliveredAt   *time.Time
}
