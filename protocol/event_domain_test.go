package protocol_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestEventValidationRejectsUnknownIdentity(t *testing.T) {
	event := protocol.Event{
		ID: "event-2", Type: protocol.EventExecutionStarted,
		ProjectID: "project-a", AgentID: "codex",
		Payload: json.RawMessage(`{}`), OccurredAt: time.Now(),
	}
	if err := event.Validate(); err == nil {
		t.Fatal("expected missing native ID to be rejected")
	}
}

func TestEventExecutionIdentityContract(t *testing.T) {
	base := protocol.Event{
		ID: "event", Type: protocol.EventExecutionStarted, ProjectID: "project",
		Payload: json.RawMessage(`{"directory":"/workspace"}`), OccurredAt: time.Now().UTC(),
	}
	native := base
	native.AgentID, native.NativeID = "external-agent", "native"
	key, fault := native.ResolveExecutionKey()
	if fault != nil || len(key) != 64 || native.ExecutionKey != "" {
		t.Fatalf("canonical key = %q (%v), input changed: %+v", key, fault, native)
	}
	for _, tc := range []struct {
		name, agent, native, key string
		want string
		reason protocol.DeliveryReason
	}{
		{name: "native only", agent: native.AgentID, native: native.NativeID, want: key},
		{name: "explicit key only", key: "existing-execution", want: "existing-execution"},
		{name: "matching identities", agent: native.AgentID, native: native.NativeID, key: key, want: key},
		{name: "conflicting key", agent: native.AgentID, native: native.NativeID, key: "different-key", reason: protocol.ReasonIdentityMismatch},
		{name: "missing native id", agent: native.AgentID, key: key, reason: protocol.ReasonInvalidEvent},
		{name: "missing agent id", native: native.NativeID, key: key, reason: protocol.ReasonInvalidEvent},
		{name: "missing identity", reason: protocol.ReasonInvalidEvent},
		{name: "blank native id", agent: native.AgentID, native: " ", key: key, reason: protocol.ReasonInvalidEvent},
		{name: "ambiguous native id", agent: native.AgentID, native: "native\x00id", key: key, reason: protocol.ReasonInvalidEvent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := base
			event.AgentID, event.NativeID, event.ExecutionKey = tc.agent, tc.native, tc.key
			got, fault := event.ResolveExecutionKey()
			if tc.reason == "" {
				if fault != nil || got != tc.want {
					t.Fatalf("resolved key = %q (%v), want %q", got, fault, tc.want)
				}
			} else if fault == nil || fault.Class != protocol.DeliveryPermanent || fault.Reason != tc.reason || got != "" {
				t.Fatalf("invalid identity accepted or misclassified: %q (%v)", got, fault)
			}
			if event.ExecutionKey != tc.key {
				t.Fatal("original event was changed")
			}
		})
	}
	// The domain key still encodes the existing namespace and values.
	if strings.Contains(key, native.NativeID) || strings.Contains(key, native.AgentID) {
		t.Fatal("execution key exposes native identifiers")
	}
}

func TestEventPayloadContract(t *testing.T) {
	for _, tc := range []struct {
		name, typ, payload string
		reason protocol.DeliveryReason
	}{
		{"start", protocol.EventExecutionStarted, `{"directory":"/workspace"}`, ""},
		{"start without directory", protocol.EventExecutionStarted, `{}`, protocol.ReasonInvalidEventPayload},
		{"tool result", protocol.EventAgentToolResult, `{"tool":"read","result":{"value":42}}`, ""},
		{"tool without name", protocol.EventAgentToolResult, `{"tool":""}`, protocol.ReasonInvalidEventPayload},
		{"file change", protocol.EventWorkspaceFileChanged, `{"path":"file.go","action":"modified"}`, ""},
		{"file without action", protocol.EventWorkspaceFileChanged, `{"path":"file.go"}`, protocol.ReasonInvalidEventPayload},
		{"commit", protocol.EventGitCommitCreated, `{"hash":"abc","message":"change"}`, ""},
		{"commit without message", protocol.EventGitCommitCreated, `{"hash":"abc"}`, protocol.ReasonInvalidEventPayload},
		{"close", protocol.EventExecutionClosed, `{}`, ""},
		{"compact", protocol.EventSessionCompacted, `{}`, ""},
		{"unknown fact", "external.agent.delegated", `{}`, protocol.ReasonUnsupportedEvent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := protocol.Event{Type: tc.typ, Payload: json.RawMessage(tc.payload)}
			_, err := event.DecodePayload()
			if tc.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var fault *protocol.DeliveryFault
			if !errors.As(err, &fault) || fault.Class != protocol.DeliveryPermanent || fault.Reason != tc.reason {
				t.Fatalf("incorrect payload disposition: %v", err)
			}
		})
	}
}
