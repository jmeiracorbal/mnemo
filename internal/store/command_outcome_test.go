package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// A durable command that can never succeed must receive a typed outcome. An
// terminal domain error is recorded, not retried as an infrastructure failure.
func TestBindExecutionCommandsThatCannotSucceedReceiveAnOutcome(t *testing.T) {
	memory, _, _ := newProtocolFixture(t)
	cases := []struct {
		name  string
		input protocol.SessionBindExecutionInput
		code  protocol.ErrorCode
	}{
		{"session that no longer exists", protocol.SessionBindExecutionInput{
			ProjectID: "bind-project", AgentID: string(agents.AgentCursor),
			NativeID: "cursor-conversation", SessionID: "mcp-missing"}, protocol.CodeNotFound},
		{"agent without an adapter", protocol.SessionBindExecutionInput{
			ProjectID: "bind-project", AgentID: "no-such-agent",
			NativeID: "conversation", SessionID: "mcp-any"}, protocol.CodeInvalidRequest},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			request, err := json.Marshal(protocol.Request{
				Version: protocol.Version, Operation: protocol.OperationSessionBindExecution,
				RequestID: "bind-outcome-" + string(rune('a'+i)), Payload: payload,
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := memory.ApplyCommand(context.Background(), protocol.NewDeliveryIdentity("command-"+string(rune('a'+i)), request), request)
			if err != nil {
				t.Fatalf("command would be redelivered forever: %v", err)
			}
			var response protocol.Response
			if err := json.Unmarshal(raw, &response); err != nil {
				t.Fatal(err)
			}
			if response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("outcome = %+v, want error code %s", response.Error, tc.code)
			}
		})
	}
}

// Invalid merge commands must record terminal outcomes, including inputs
// that only become invalid after normalization.
func TestInvalidProjectMergeCommandsReceiveAnOutcome(t *testing.T) {
	memory, _, _ := newProtocolFixture(t)
	if err := memory.EnsureProject(context.Background(), "existing-project", "Existing"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		input protocol.ProjectPairInput
		code protocol.ErrorCode
	}{
		{"missing source", protocol.ProjectPairInput{From: "missing", To: "existing-project"}, protocol.CodeNotFound},
		{"missing destination", protocol.ProjectPairInput{From: "existing-project", To: "missing"}, protocol.CodeNotFound},
		{"blank source", protocol.ProjectPairInput{From: " ", To: "existing-project"}, protocol.CodeInvalidRequest},
		{"blank destination", protocol.ProjectPairInput{From: "existing-project", To: " "}, protocol.CodeInvalidRequest},
		{"same after normalization", protocol.ProjectPairInput{From: " existing-project", To: "existing-project "}, protocol.CodeInvalidRequest},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := protocol.NewRequest(protocol.OperationProjectMerge, "merge-outcome-"+string(rune('a'+i)), tc.input)
			if err != nil {
				t.Fatal(err)
			}
			payload, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := memory.ApplyCommand(context.Background(), protocol.NewDeliveryIdentity("command-merge-"+string(rune('a'+i)), payload), payload)
			if err != nil {
				t.Fatalf("command would be redelivered forever: %v", err)
			}
			var response protocol.Response
			if err := json.Unmarshal(raw, &response); err != nil {
				t.Fatal(err)
			}
			if response.Error == nil || response.Error.Code != tc.code {
				t.Fatalf("outcome = %+v, want %s", response.Error, tc.code)
			}
			replay, err := memory.ApplyCommand(context.Background(), protocol.NewDeliveryIdentity("replay-merge-"+string(rune('a'+i)), payload), payload)
			if err != nil || string(replay) != string(raw) {
				t.Fatalf("domain outcome was not durable: %s (%v)", replay, err)
			}
		})
	}
}
