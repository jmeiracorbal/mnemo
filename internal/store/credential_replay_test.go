package store_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// MCP derives the same write key for a replayed credential. Exercise that
// controller contract across distinct transports without a separate resolve.
func TestReplayedWriteDoesNotDuplicateMemoryOrCreateSuccessor(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const (
		project = "replay-project"
		nativeID = "cursor-conversation"
		writeKey = "key-derived-from-credential"
	)
	directory := t.TempDir()
	write := func(key, instance string) (protocol.SessionWriteOutput, error) {
		return api.WriteSession(ctx, key, protocol.SessionWriteInput{
			Session: protocol.SessionResolveInput{
				ProjectID: project, Directory: directory, InstanceID: instance, PID: os.Getpid(),
				AgentID: "cursor", NativeID: nativeID,
			},
			Observation: &protocol.ObservationCreateInput{
				ProjectID: project, Type: "decision", Title: "Replayed write",
				Content: "The same credential must produce one memory", Mode: protocol.CreateStrict,
				Provenance: protocol.Provenance{
					AgentID: "cursor", SourceKindID: store.SourceMCP,
					ToolID: "mem_save", MCPClientID: "cursor", MCPTransport: "stdio",
				},
			},
		})
	}
	checkState := func(sessions, observations int) {
		t.Helper()
		stats, err := api.Stats(ctx)
		if err != nil || stats.TotalSessions != sessions || stats.TotalObservations != observations {
			t.Fatalf("unexpected state: %+v (%v)", stats, err)
		}
	}
	first, err := write(writeKey, "instance-a")
	if err != nil {
		t.Fatal(err)
	}
	ref := first.Observation.Ref
	original, err := api.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	checkState(1, 1)
	for _, closed := range []bool{false, true} {
		if closed {
			if err := api.CloseSession(ctx, "close-a", protocol.SessionCloseInput{InstanceID: "instance-a"}); err != nil {
				t.Fatal(err)
			}
		}
		retried, err := write(writeKey, "instance-a")
		if err != nil || retried.Observation == nil || retried.Observation.Ref != ref {
			t.Fatalf("identical retry after closed=%v: %+v (%v)", closed, retried, err)
		}
		_, err = write(writeKey, "instance-b")
		var coded *protocol.Error
		if !errors.As(err, &coded) || coded.Code != protocol.CodeConflict || coded.Reason != protocol.ConflictRequestIDReuse {
			t.Fatalf("cross-process replay after closed=%v: %v", closed, err)
		}
		checkState(1, 1)
		current, err := api.Get(ctx, ref)
		if err != nil || current.SessionID != original.SessionID {
			t.Fatalf("replay changed original observation: %+v (%v)", current, err)
		}
		session, err := memory.GetSession(ctx, original.SessionID)
		if err != nil || (session.EndedAt != nil) != closed {
			t.Fatalf("replay changed session lifecycle: %+v (%v)", session, err)
		}
		if !closed {
			if _, err := write("distinct-live-write", "instance-b"); !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
				t.Fatalf("second connection stole live execution: %v", err)
			}
			checkState(1, 1)
		}
	}
	instances, err := api.ListOpenMCPInstances(ctx)
	if err != nil || len(instances) != 0 {
		t.Fatalf("replay left an open transport: %+v (%v)", instances, err)
	}
	// A distinct request that fails after successor resolution must also
	// restore the original binding and leave no empty successor.
	_, err = api.WriteSession(ctx, "rejected-successor", protocol.SessionWriteInput{
		Session: protocol.SessionResolveInput{
			ProjectID: project, Directory: directory, InstanceID: "instance-b", PID: os.Getpid(),
			AgentID: "cursor", NativeID: nativeID,
		},
		Prompt: &protocol.PromptCreateInput{ProjectID: project, Content: "<private>unclosed"},
	})
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != protocol.CodePrivacyRestricted {
		t.Fatalf("successor mutation was not rejected: %v", err)
	}
	checkState(1, 1)
	instances, err = api.ListOpenMCPInstances(ctx)
	if err != nil || len(instances) != 0 {
		t.Fatalf("failed write left a successor: %+v (%v)", instances, err)
	}
	// A genuine new request can still establish a legitimate successor.
	// Use different content to avoid strict observation identity collisions.
	successor, err := api.WriteSession(ctx, "new-write", protocol.SessionWriteInput{
		Session: protocol.SessionResolveInput{
			ProjectID: project, Directory: directory, InstanceID: "instance-b", PID: os.Getpid(),
			AgentID: "cursor", NativeID: nativeID,
		},
		Observation: &protocol.ObservationCreateInput{
			ProjectID: project, Type: "decision", Title: "New write", Content: "A new credential represents a new mutation",
			Mode: protocol.CreateStrict,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := api.Get(ctx, successor.Observation.Ref)
	if err != nil || obs.SessionID == original.SessionID {
		t.Fatalf("legitimate successor not established: %+v (%v)", obs, err)
	}
	checkState(2, 2)
}
