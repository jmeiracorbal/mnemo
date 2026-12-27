// Package protocol defines Mnemo's stable public memory contract.
//
// Version "mnemo/1" names the domain protocol and its incompatible major
// revision. It is unrelated to release versions, the "mnemo://" resource
// scheme, and the transport used by the controller.
package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Version is the first public Mnemo protocol version. Compatible additions
// keep this identifier; breaking changes require a new major version.
const Version = "mnemo/1"

// Operation names belong to the public Mnemo domain and must not be confused
// with controller-internal action strings.
type Operation string

// Request is a transport-independent protocol envelope. RequestID is assigned
// once by the caller for each logical mutation and MUST be reused for all
// retries, including after a lost reply or timeout. A different mutation must
// use a different ID. The controller must reject reusing an ID with different
// content rather than returning the result of an unrelated mutation.
type Request struct {
	Version   string          `json:"version"`
	Operation Operation       `json:"operation"`
	RequestID string          `json:"request_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// NewRequest builds the public envelope; it deliberately does not generate a
// new request ID on every send or retry.
func NewRequest(operation Operation, requestID string, payload any) (Request, error) {
	request := Request{Version: Version, Operation: operation, RequestID: requestID}
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return Request{}, &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf("encode payload: %v", err)}
		}
		request.Payload = encoded
	}
	if err := request.Validate(); err != nil {
		return Request{}, err
	}
	return request, nil
}

func (r Request) Validate() error {
	if r.Version != Version {
		return &Error{Code: CodeUnsupportedVersion, Message: fmt.Sprintf("unsupported Mnemo protocol version %q", r.Version)}
	}
	spec, ok := r.Operation.Spec()
	if !ok {
		return &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf("unsupported operation %q", r.Operation)}
	}
	if spec.Kind == KindEvent {
		return &Error{Code: CodeInvalidRequest, Message: "event.publish requires the durable event envelope"}
	}
	if spec.Kind == KindCommand && strings.TrimSpace(r.RequestID) == "" {
		return &Error{Code: CodeInvalidRequest, Message: "mutation requires a stable request_id"}
	}
	if len(r.Payload) > 0 && !json.Valid(r.Payload) {
		return &Error{Code: CodeInvalidRequest, Message: "payload must contain valid JSON"}
	}
	if spec.RequiresPayload && (len(r.Payload) == 0 || string(r.Payload) == "null") {
		return &Error{Code: CodeInvalidRequest, Message: "operation requires a payload"}
	}
	return nil
}

// Response does not contain internal action names or SQLite identifiers.
type Response struct {
	Version   string          `json:"version"`
	RequestID string          `json:"request_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// ErrorCode is a stable, machine-readable error category.
type ErrorCode string

const (
	CodeInvalidRequest     ErrorCode = "invalid_request"
	CodeInvalidReference   ErrorCode = "invalid_reference"
	CodeUnsupportedVersion ErrorCode = "unsupported_version"
	CodeNotFound           ErrorCode = "not_found"
	CodeProjectMismatch    ErrorCode = "project_mismatch"
	CodeConflict           ErrorCode = "conflict"
	CodeUnavailable        ErrorCode = "unavailable"
	CodeInternal           ErrorCode = "internal"
	CodeCanceled           ErrorCode = "canceled"
	CodeDeadlineExceeded   ErrorCode = "deadline_exceeded"
	CodeContentTooLarge    ErrorCode = "content_too_large"
	CodePrivacyRestricted  ErrorCode = "privacy_restricted"
	CodeInvalidContent     ErrorCode = "invalid_content"
)

// ConflictReason distinguishes conflict classes without changing the existing
// conflict error code in mnemo/1.
type ConflictReason string

const (
	ConflictIdentityExists ConflictReason = "identity_exists"
	ConflictStaleRevision ConflictReason = "stale_revision"
	ConflictRequestIDReuse ConflictReason = "request_id_reuse"
)

// Error represents a public protocol failure, without leaking store details.
type Error struct {
	Code    ErrorCode `json:"code"`
	Reason ConflictReason `json:"reason,omitempty"`
	Message string    `json:"message"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Reason != "" {
		return string(e.Code) + " (" + string(e.Reason) + "): " + e.Message
	}
	return string(e.Code) + ": " + e.Message
}

// Is preserves cancellation semantics across the protocol boundary.
func (e *Error) Is(target error) bool {
	return e != nil && ((e.Code == CodeCanceled && target == context.Canceled) ||
		(e.Code == CodeDeadlineExceeded && target == context.DeadlineExceeded))
}

// HealthOutput reports the controller's readiness without exposing transport.
type HealthOutput struct {
	Ready bool `json:"ready"`
}

// ObservationGetInput uses a stable resource reference, never a local row ID.
type ObservationGetInput struct {
	Ref ResourceRef `json:"ref"`
}

// Observation is the public view of a stored Mnemo memory.
type Observation struct {
	Extensions Extensions `json:"extensions,omitempty"`
	Ref            ResourceRef `json:"ref"`
	SessionID      string      `json:"session_id,omitempty"`
	Type           string      `json:"type"`
	Title          string      `json:"title"`
	Content        string      `json:"content"`
	ToolName       string      `json:"tool_name,omitempty"`
	Scope          string      `json:"scope,omitempty"`
	TopicKey       string      `json:"topic_key,omitempty"`
	Tags           []string    `json:"tags,omitempty"`
	RevisionCount  int         `json:"revision_count,omitempty"`
	DuplicateCount int         `json:"duplicate_count,omitempty"`
	CreatedAt      string      `json:"created_at,omitempty"`
	UpdatedAt      string      `json:"updated_at,omitempty"`
}

type ObservationGetOutput struct {
	Observation Observation `json:"observation"`
}

// Provenance describes the source of a memory without tying the public
// protocol to MCP, a particular agent, or an orchestration harness.
type Provenance struct {
	AgentID          string `json:"agent_id,omitempty"`
	SourceKindID     string `json:"source_kind_id,omitempty"`
	ToolID           string `json:"tool_id,omitempty"`
	ModelID          string `json:"model_id,omitempty"`
	ModelProvider    string `json:"model_provider,omitempty"`
	MCPClientID      string `json:"mcp_client_id,omitempty"`
	MCPClientName    string `json:"mcp_client_name,omitempty"`
	MCPClientVersion string `json:"mcp_client_version,omitempty"`
	MCPTransport     string `json:"mcp_transport,omitempty"`
}

// ObservationCreateMode distinguishes ordinary memory consolidation from a
// new observation that must not update or reuse an existing identity.
type ObservationCreateMode string

const (
	CreateConsolidate ObservationCreateMode = "consolidate"
	CreateStrict ObservationCreateMode = "strict"
)

// ObservationCreateInput uses the real Mnemo project identity. SessionID is
// optional for standalone callers; MCP adapters pass the already resolved
// Mnemo session so memory attribution and provenance remain intact.
// No SQLite row ID, transport detail, or harness identity is exposed.
type ObservationCreateInput struct {
	WriteMode ObservationWriteMode `json:"write_mode,omitempty"`
	ContentFormat ObservationContentFormat `json:"content_format,omitempty"`
	Mode ObservationCreateMode `json:"mode,omitempty"`
	Extensions Extensions `json:"extensions,omitempty"`
	ProjectID  string     `json:"project_id"`
	SessionID  string     `json:"session_id,omitempty"`
	Type       string     `json:"type"`
	Title      string     `json:"title"`
	Content    string     `json:"content"`
	Scope      string     `json:"scope,omitempty"`
	TopicKey   string     `json:"topic_key,omitempty"`
	Tags       []string   `json:"tags,omitempty"`
	Provenance Provenance `json:"provenance,omitempty"`
}

func (i ObservationCreateInput) Validate() error {
	switch i.Mode {
	case "", CreateConsolidate, CreateStrict:
	default:
		return &Error{Code: CodeInvalidRequest, Message: "creation mode must be consolidate or strict"}
	}
	if i.Mode == CreateStrict && i.Scope != "" && i.Scope != "project" && i.Scope != "personal" {
		return &Error{Code: CodeInvalidRequest, Message: "strict creation requires a valid scope"}
	}
	if !validResourceToken(i.ProjectID) {
		return &Error{Code: CodeInvalidRequest, Message: "invalid project_id"}
	}
	if strings.TrimSpace(i.Type) == "" || strings.TrimSpace(i.Title) == "" || strings.TrimSpace(i.Content) == "" {
		return &Error{Code: CodeInvalidRequest, Message: "type, title and content are required"}
	}
	return ValidateObservationWrite(i.WriteMode, i.ContentFormat, &i.Title, &i.Content)
}

type ObservationCreateOutput struct {
	Ref ResourceRef `json:"ref"`
}
