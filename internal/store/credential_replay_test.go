package store_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// MCP derives the same write key for a replayed credential. Exercise that
// controller contract using a fixed key across distinct transport instances:
// replay must not duplicate memory or move the original observation.
func TestReplayedWriteDoesNotDuplicateMemory(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const (
		project  = "replay-project"
		nativeID = "cursor-conversation"
		writeKey = "key-derived-from-credential"
	)
	directory := t.TempDir()
	resolve := func(key, instance string) (string, error) {
		return api.ResolveSession(ctx, key, protocol.SessionResolveInput{
			ProjectID: project, Directory: directory, InstanceID: instance, PID: os.Getpid(),
			AgentID: string(agents.AgentCursor), NativeID: nativeID,
		})
	}
	write := func(sessionID string) (protocol.ResourceRef, error) {
		return api.Create(ctx, writeKey, protocol.ObservationCreateInput{
			ProjectID: project, SessionID: sessionID, Type: "decision",
			Title: "Replayed write", Content: "The same credential must produce one memory",
			Provenance: protocol.Provenance{
				AgentID: store.AgentCursor, SourceKindID: store.SourceMCP,
				ToolID: store.ToolMemSave, MCPClientID: store.AgentCursor, MCPTransport: "stdio",
			},
		})
	}
	count := func(sessionID string) int {
		rows, err := memory.SessionObservations(ctx, sessionID, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	original, err := resolve("resolve-a", "instance-a")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := write(original)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("replay while the first process is alive", func(t *testing.T) {
		var coded *protocol.Error
		if _, err := resolve("resolve-b", "instance-b"); !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
			t.Fatalf("a second live process must not take the session: %v", err)
		}
		// The first process itself may retry: same key, same session.
		again, err := write(original)
		if err != nil || again.SyncID != ref.SyncID {
			t.Fatalf("same-process retry = %+v (%v)", again, err)
		}
		if got := count(original); got != 1 {
			t.Fatalf("observations = %d, want 1", got)
		}
	})

	t.Run("replay after the first process closed", func(t *testing.T) {
		if err := api.CloseSession(ctx, "close-a", protocol.SessionCloseInput{InstanceID: "instance-a"}); err != nil {
			t.Fatal(err)
		}
		successor, err := resolve("resolve-b-after-close", "instance-b")
		if err != nil {
			t.Fatalf("successor resolution: %v", err)
		}
		if successor == original {
			t.Fatal("expected a successor session")
		}
		_, writeErr := write(successor)
		var coded *protocol.Error
		if !errors.As(writeErr, &coded) || coded.Code != protocol.CodeConflict || coded.Reason != protocol.ConflictRequestIDReuse {
			t.Fatalf("replayed write must be rejected as request_id_reuse: %v", writeErr)
		}
		if got := count(original); got != 1 {
			t.Fatalf("original session observations = %d, want 1", got)
		}
		if got := count(successor); got != 0 {
			t.Fatalf("replay wrote %d observation(s) into the successor session", got)
		}
	})
}
