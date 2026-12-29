package protocol

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
)

const (
	EventExecutionStarted     = "execution.started"
	EventExecutionClosed      = "execution.closed"
	EventSessionCompacted     = "session.compacted"
	EventAgentToolResult      = "agent.tool_result"
	EventWorkspaceFileChanged = "workspace.file_changed"
	EventGitCommitCreated     = "git.commit_created"
	EventHealthProbe          = "controller.health_probe"
)

// Event is Mnemo's canonical durable domain event. Broker envelopes never
// define its semantics or own its execution identity.
type Event struct {
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	ProjectID    string          `json:"project_id"`
	ExecutionKey string          `json:"execution_key,omitempty"`
	AgentID      string          `json:"agent_id,omitempty"`
	NativeID     string          `json:"native_id,omitempty"`
	Payload      json.RawMessage `json:"payload"`
	OccurredAt   time.Time       `json:"occurred_at"`
}

func NewEvent(eventType, project, executionKey string, payload any) (Event, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Event{}, err
	}
	event := Event{ID: uuid.NewString(), Type: eventType, ProjectID: project, ExecutionKey: executionKey, Payload: encoded, OccurredAt: time.Now().UTC()}
	return event, event.Validate()
}

// Validate checks the structural envelope before publication. A successful
// publish confirms transport acceptance, not application of the event.
// The receiver resolves identity and decodes the event-specific payload.
func (e Event) Validate() error {
	if strings.TrimSpace(e.ID) == "" || strings.TrimSpace(e.Type) == "" || !validResourceToken(e.ProjectID) {
		return &Error{Code: CodeInvalidRequest, Message: "event id, type and Mnemo project_id are required"}
	}
	if strings.TrimSpace(e.ExecutionKey) == "" && (strings.TrimSpace(e.AgentID) == "" || strings.TrimSpace(e.NativeID) == "") {
		return &Error{Code: CodeInvalidRequest, Message: "event execution_key or agent_id and native_id are required"}
	}
	if !json.Valid(e.Payload) || e.OccurredAt.IsZero() {
		return &Error{Code: CodeInvalidRequest, Message: "event payload and occurred_at must be valid"}
	}
	return nil
}

// ResolveExecutionKey validates the event contract and resolves its canonical
// execution key. A supplied key may stand alone; if native identity is also
// supplied, both native fields are required and the supplied key must agree.
// The original event and encoded delivery remain unchanged.
func (e Event) ResolveExecutionKey() (string, *DeliveryFault) {
	invalid := func(reason DeliveryReason, cause error) (string, *DeliveryFault) {
		return "", &DeliveryFault{Class: DeliveryPermanent, Reason: reason, Cause: cause}
	}
	if err := e.Validate(); err != nil {
		return invalid(ReasonInvalidEvent, err)
	}
	if e.AgentID == "" && e.NativeID == "" {
		return e.ExecutionKey, nil
	}
	identity, err := domain.NewExecutionIdentity(e.AgentID, e.ProjectID, e.NativeID)
	if err != nil {
		return invalid(ReasonInvalidEvent, &Error{Code: CodeInvalidRequest, Message: "invalid native execution identity"})
	}
	if e.ExecutionKey != "" && e.ExecutionKey != identity.Execution {
		return invalid(ReasonIdentityMismatch, &Error{Code: CodeInvalidRequest, Message: "execution identity does not match supplied key"})
	}
	return identity.Execution, nil
}

type ExecutionStartedPayload struct {
	Directory string `json:"directory"`
}
type AgentToolResultPayload struct {
	Tool string `json:"tool"`
}
type WorkspaceFileChangedPayload struct {
	Path   string `json:"path"`
	Action string `json:"action"`
}
type GitCommitCreatedPayload struct {
	Hash    string `json:"hash"`
	Message string `json:"message"`
}

// DecodePayload validates a fact independently of mutable persistence state.
// The decoded payload is then used directly by the transaction that applies it.
func (e Event) DecodePayload() (any, error) {
	var invalid = &DeliveryFault{Class: DeliveryPermanent, Reason: ReasonInvalidEventPayload, Cause: &Error{Code: CodeInvalidRequest, Message: "invalid event payload"}}
	switch e.Type {
	case EventExecutionStarted:
		var p ExecutionStartedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil || strings.TrimSpace(p.Directory) == "" {
			return nil, invalid
		}
		return p, nil
	case EventAgentToolResult:
		var p AgentToolResultPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil || strings.TrimSpace(p.Tool) == "" {
			return nil, invalid
		}
		return p, nil
	case EventWorkspaceFileChanged:
		var p WorkspaceFileChangedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil || strings.TrimSpace(p.Path) == "" || strings.TrimSpace(p.Action) == "" {
			return nil, invalid
		}
		return p, nil
	case EventGitCommitCreated:
		var p GitCommitCreatedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil || strings.TrimSpace(p.Hash) == "" || strings.TrimSpace(p.Message) == "" {
			return nil, invalid
		}
		return p, nil
	case EventExecutionClosed, EventSessionCompacted:
		if !json.Valid(e.Payload) {
			return nil, invalid
		}
		return nil, nil
	default:
		return nil, &DeliveryFault{Class: DeliveryPermanent, Reason: ReasonUnsupportedEvent, Cause: &Error{Code: CodeInvalidRequest, Message: "unsupported durable event type"}}
	}
}
