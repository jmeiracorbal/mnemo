package protocol_test

import (
	"encoding/json"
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
