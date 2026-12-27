package protocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// DeliveryIdentity identifies the original immutable delivery without exposing
// its encoded content or requiring any broker-specific type.
type DeliveryIdentity struct {
	ID          string
	Fingerprint string
}

func NewDeliveryIdentity(id string, data []byte) DeliveryIdentity {
	digest := sha256.Sum256(data)
	return DeliveryIdentity{ID: id, Fingerprint: hex.EncodeToString(digest[:])}
}

type DeliveryKind string

const (
	DeliveryEvent   DeliveryKind = "event"
	DeliveryCommand DeliveryKind = "command"
)

// DeliveryClass is a Mnemo decision, not a broker acknowledgment policy.
type DeliveryClass string

const (
	DeliveryPermanent  DeliveryClass = "permanent"
	DeliveryDependency DeliveryClass = "dependency"
	DeliveryTransient  DeliveryClass = "transient"
)

type DeliveryReason string

const (
	ReasonMalformedEnvelope      DeliveryReason = "malformed_envelope"
	ReasonIdentityMismatch       DeliveryReason = "identity_mismatch"
	ReasonInvalidEvent           DeliveryReason = "invalid_event"
	ReasonInvalidEventPayload    DeliveryReason = "invalid_event_payload"
	ReasonInvalidObservation     DeliveryReason = "invalid_observation"
	ReasonUnsupportedEvent       DeliveryReason = "unsupported_event_type"
	ReasonInvalidCommand         DeliveryReason = "invalid_command"
	ReasonMissingExecution       DeliveryReason = "missing_execution_binding"
	ReasonInvalidExecution       DeliveryReason = "invalid_execution_binding"
	ReasonInactiveProject        DeliveryReason = "inactive_project"
	ReasonProcessingFailed       DeliveryReason = "processing_failed"
)

// DeliveryFault describes an explicit domain decision. Cause is never copied
// into the durable diagnostic record, which contains only safe reason codes.
type DeliveryFault struct {
	Class  DeliveryClass
	Reason DeliveryReason
	Cause  error
}

func (e *DeliveryFault) Error() string { return string(e.Class) + ": " + string(e.Reason) }
func (e *DeliveryFault) Unwrap() error { return e.Cause }

const DeliveryFailureDetailLimit = 100

// DeliveryFailure describes a recorded Mnemo disposition, without exposing
// the original content, arbitrary error text, or broker-specific metadata.
type DeliveryFailure struct {
	Kind           DeliveryKind   `json:"kind"`
	DeliveryID     string         `json:"delivery_id"`
	Fingerprint    string         `json:"fingerprint"`
	Operation      string         `json:"operation"`
	ProjectID      string         `json:"project_id,omitempty"`
	ExecutionKey   string         `json:"execution_key,omitempty"`
	Classification DeliveryClass  `json:"classification"`
	Reason         DeliveryReason `json:"reason"`
	ErrorCode      ErrorCode      `json:"error_code"`
	Attempts       int64          `json:"attempts"`
	FirstSeenAt    string         `json:"first_seen_at"`
	LastSeenAt     string         `json:"last_seen_at"`
}

// DeliveryFailuresCheckOutput is an installation-wide snapshot of recorded
// failures. Pending counts do not measure broker backlog or unconfirmed writes.
// Details prioritizes pending deliveries over permanent rejection history.
type DeliveryFailuresCheckOutput struct {
	Permanent int64             `json:"permanent"`
	Dependency int64            `json:"dependency"`
	Transient int64             `json:"transient"`
	Details []DeliveryFailure   `json:"details"`
	Truncated bool              `json:"truncated"`
}
