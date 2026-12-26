package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	goevents "github.com/jmeiracorbal/go-events"
	goeventsnats "github.com/jmeiracorbal/go-events/adapters/nats"
	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/db/recovery"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

func newProtocolFixture(t *testing.T) (*store.Store, *client.Client, events.Config) {
	t.Helper()
	return newProtocolFixtureWithConfig(t, "")
}

func newProtocolFixtureWithConfig(t *testing.T, extensionConfig string) (*store.Store, *client.Client, events.Config) {
	t.Helper()
	root := t.TempDir()
	memory, err := store.New(store.FallbackConfig(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memory.Close() })
	port := freePort(t)
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n%s", port, extensionConfig)), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := events.LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	api, _ := startProtocolController(t, root, memory, cfg)
	return memory, api, cfg
}

func startProtocolController(t *testing.T, root string, memory *store.Store, cfg events.Config) (*client.Client, func()) {
	t.Helper()
	controller, err := events.NewController(cfg, memory)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx) }()
	var once sync.Once
	stopController := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("controller: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("controller did not stop")
			}
			controller.Close()
		})
	}
	t.Cleanup(stopController)
	api, err := client.New(root)
	if err != nil {
		t.Fatal(err)
	}
	readyCtx, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	for {
		if err := api.Health(readyCtx); err == nil {
			break
		}
		select {
		case <-readyCtx.Done():
			t.Fatal("public controller never became ready")
		case <-time.After(30 * time.Millisecond):
		}
	}
	return api, stopController
}

func TestPublicProtocolCreateGetRetryConflictAndProjectIsolation(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	input := protocol.ObservationCreateInput{
		ProjectID: "project-alpha", Type: "instruction",
		Title: "Project plan", Content: "Finish implementation and verify its behavior",
		Tags: []string{"architecture"},
	}
	first, err := api.Create(ctx, "request-77", input)
	if err != nil {
		t.Fatal(err)
	}
	if first.String() == "" || first.ProjectID != input.ProjectID {
		t.Fatalf("unexpected resource reference: %+v", first)
	}
	retried, err := api.Create(ctx, "request-77", input)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried != first {
		t.Fatalf("retry created a different observation: %v vs %v", retried, first)
	}
	observation, err := api.Get(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if observation.Content != input.Content || observation.Type != "instruction" {
		t.Fatalf("unexpected observation: %+v", observation)
	}
	input.Content = "different mutation using the same request id"
	_, err = api.Create(ctx, "request-77", input)
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("request ID collision error = %v, want conflict", err)
	}
	observations, err := memory.SessionObservations(context.Background(), "mnemo-protocol-project-alpha", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(observations) != 1 {
		t.Fatalf("retry created %d observations, want one", len(observations))
	}
	_, err = api.Get(ctx, protocol.ResourceRef{ProjectID: "project-beta", SyncID: first.SyncID})
	if !errors.As(err, &coded) || coded.Code != protocol.CodeProjectMismatch {
		t.Fatalf("cross-project lookup error = %v, want project_mismatch", err)
	}
	_, err = api.Get(ctx, protocol.ResourceRef{ProjectID: "project-alpha", SyncID: "obs-missing"})
	if !errors.As(err, &coded) || coded.Code != protocol.CodeNotFound {
		t.Fatalf("missing lookup error = %v, want not_found", err)
	}
}

// Publish a command with no reply subscriber, wait for its SQLite commit,
// then retry through the public client. This exercises a genuinely lost reply
// while the second JetStream delivery uses a distinct transport message ID.
func TestPublicProtocolLostReplyCannotDuplicateCommittedMemory(t *testing.T) {
	root := t.TempDir()
	memory, err := store.New(store.FallbackConfig(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memory.Close() })
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n", freePort(t))), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := events.LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	_, stopController := startProtocolController(t, root, memory, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	input := protocol.ObservationCreateInput{
		ProjectID: "project-lost-reply", Type: "instruction", Mode: protocol.CreateStrict,
		TopicKey: "retained-memory",
		Title: "Retained memory", Content: "A committed observation must survive a lost reply",
	}
	request, err := protocol.NewRequest(protocol.OperationObservationCreate, "request-lost-reply", input)
	if err != nil {
		t.Fatal(err)
	}
	command, err := events.NewCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	command.Reply = nats.NewInbox() // deliberately no subscriber
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	bus, err := goeventsnats.New(ctx, goeventsnats.Config{URL: cfg.URL(), Stream: "MNEMO_COMMANDS"}, nats.Timeout(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if bus != nil {
			_ = bus.Close()
		}
	}()
	if err := bus.Publish(ctx, goevents.Event{ID: command.ID, Topic: "mnemo.commands", Data: encoded}); err != nil {
		t.Fatal(err)
	}
	sessionID := "mnemo-protocol-" + input.ProjectID
	for {
		observations, err := memory.SessionObservations(context.Background(), sessionID, 10)
		if err == nil && len(observations) == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("original command did not commit: %v", ctx.Err())
		case <-time.After(30 * time.Millisecond):
		}
	}
	// Stop the actual controller and reopen the database before retrying.
	if err := bus.Close(); err != nil {
		t.Fatal(err)
	}
	bus = nil
	stopController()
	if err := memory.Close(); err != nil {
		t.Fatal(err)
	}
	memory, err = store.New(store.FallbackConfig(root))
	if err != nil {
		t.Fatal(err)
	}
	api, _ := startProtocolController(t, root, memory, cfg)
	recovered, err := api.Create(ctx, request.RequestID, input)
	if err != nil {
		t.Fatalf("retry after missing response: %v", err)
	}
	observations, err := memory.SessionObservations(context.Background(), sessionID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(observations) != 1 || observations[0].SyncID != recovered.SyncID {
		t.Fatalf("retry replayed mutation or changed identity: %+v, ref=%s", observations, recovered.String())
	}
}

func TestPublicProtocolPreservesActualSessionAndProvenance(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	project := "project-agent-session"
	sessionID, err := memory.ResolveMCPInstanceSession(context.Background(), project, t.TempDir(), "mcp-test", 1)
	if err != nil {
		t.Fatal(err)
	}
	input := protocol.ObservationCreateInput{
		ProjectID: project, SessionID: sessionID,
		Type: "decision", Title: "Keep provenance",
		Content: "The session and source of a memory must survive public creation.",
		Provenance: protocol.Provenance{
			AgentID: store.AgentCodex, SourceKindID: store.SourceMCP,
			ToolID: store.ToolMemSave, MCPClientID: store.AgentCodex,
			MCPTransport: "stdio",
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ref, err := api.Create(ctx, "mcp-session-write", input)
	if err != nil {
		t.Fatal(err)
	}
	if ref.ProjectID != project {
		t.Fatalf("observation stored under incorrect project: %s", ref.String())
	}
	rows, err := memory.SessionObservations(context.Background(), sessionID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].SyncID != ref.SyncID {
		t.Fatalf("MCP session attribution lost: %+v", rows)
	}
	if rows[0].Provenance == nil || rows[0].Provenance.AgentID != store.AgentCodex ||
		rows[0].Provenance.SourceKindID != store.SourceMCP ||
		rows[0].Provenance.ToolID != store.ToolMemSave {
		t.Fatalf("MCP provenance lost: %+v", rows[0].Provenance)
	}
	retrieved, err := api.Get(ctx, ref)
	if err != nil || retrieved.SessionID != sessionID {
		t.Fatalf("public get changed memory session: %+v, %v", retrieved, err)
	}

	wrongSession, err := memory.ResolveMCPInstanceSession(context.Background(), "other-project", t.TempDir(), "other-mcp", 1)
	if err != nil {
		t.Fatal(err)
	}
	input.SessionID = wrongSession
	if _, err := api.Create(ctx, "cross-project-write", input); err == nil {
		t.Fatal("cross-project session accepted")
	}
}

func TestMCPExecutionResolutionIsAtomicAcrossSharedTransport(t *testing.T) {
	memory, api, cfg := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const project = "shared-mcp-project"
	directory := t.TempDir()
	input := func(nativeID, instanceID string) protocol.SessionResolveInput {
		result := protocol.SessionResolveInput{
			ProjectID: project, Directory: directory,
			AgentID: string(agents.AgentOpenCode), NativeID: nativeID,
			InstanceID: instanceID,
		}
		if instanceID != "" {
			result.PID = os.Getpid()
		}
		return result
	}
	// A native lifecycle event may already have established a session.
	// Use the same public native resolution contract to seed it, then
	// attach transport ownership without creating another session.
	first, err := api.ResolveSession(ctx, "native-before-mcp", input("native-a", ""))
	if err != nil {
		t.Fatal(err)
	}
	type resolution struct {
		nativeID string
		sessionID string
		err error
	}
	results := make(chan resolution, 2)
	for _, nativeID := range []string{"native-a", "native-b"} {
		go func(nativeID string) {
			id, err := api.ResolveSession(ctx, "resolve-"+nativeID, input(nativeID, "shared-instance"))
			results <- resolution{nativeID: nativeID, sessionID: id, err: err}
		}(nativeID)
	}
	sessions := map[string]string{}
	for range 2 {
		res := <-results
		if res.err != nil {
			t.Fatal(res.err)
		}
		sessions[res.nativeID] = res.sessionID
	}
	if sessions["native-a"] != first || sessions["native-b"] == "" || sessions["native-b"] == first {
		t.Fatalf("session correlation failed: %+v, original %s", sessions, first)
	}
	for _, nativeID := range []string{"native-a", "native-b", "native-a"} {
		id, err := api.ResolveSession(ctx, "repeat-"+nativeID, input(nativeID, "shared-instance"))
		if err != nil || id != sessions[nativeID] {
			t.Fatalf("repeated resolution %s = %s (%v)", nativeID, id, err)
		}
	}
	// A transport-only caller must not accidentally pick either bound session.
	generic, err := api.ResolveSession(ctx, "generic-session", protocol.SessionResolveInput{
		ProjectID: project, Directory: directory, InstanceID: "shared-instance", PID: os.Getpid(),
	})
	if err != nil || generic == first || generic == sessions["native-b"] {
		t.Fatalf("transport-only session = %q (%v)", generic, err)
	}
	// An unrelated active connection cannot steal an execution.
	var coded *protocol.Error
	if _, err := api.ResolveSession(ctx, "steal", input("native-a", "other-instance")); !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("cross-connection resolution = %v", err)
	}
	// Deliver starts and execution facts after the interleaved commands,
	// including duplicate delivery. The controller must keep both bindings.
	for _, nativeID := range []string{"native-b", "native-a"} {
		event := protocol.Event{
			ID: "start-"+nativeID, Type: protocol.EventExecutionStarted, ProjectID: project,
			AgentID: string(agents.AgentOpenCode), NativeID: nativeID, OccurredAt: time.Now().UTC(),
		}
		event.Payload, err = json.Marshal(map[string]string{"directory": directory})
		if err != nil { t.Fatal(err) }
		if err := events.Publish(ctx, cfg, event); err != nil { t.Fatal(err) }
		event.ID, event.Type = "file-"+nativeID, protocol.EventWorkspaceFileChanged
		event.Payload, err = json.Marshal(map[string]string{"path": nativeID+".go", "action":"modified"})
		if err != nil { t.Fatal(err) }
		for range 2 {
			if err := events.Publish(ctx, cfg, event); err != nil { t.Fatal(err) }
		}
	}
	for {
		complete := true
		for nativeID, id := range sessions {
			observations, err := memory.SessionObservations(context.Background(), id, 10)
			if err != nil { t.Fatal(err) }
			if len(observations) == 0 {
				complete = false
				continue
			}
			if len(observations) != 1 || observations[0].Title != "File modified: "+nativeID+".go" {
				t.Fatalf("crossed execution facts for %s: %+v", nativeID, observations)
			}
		}
		if complete { break }
		select {
		case <-ctx.Done():
			t.Fatal("execution facts not applied")
		case <-time.After(25*time.Millisecond):
		}
	}
	if err := api.CloseSession(ctx, "close-shared", protocol.SessionCloseInput{InstanceID: "shared-instance"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, sessions["native-b"], generic} {
		session, err := memory.GetSession(context.Background(), id)
		if err != nil || session.EndedAt == nil {
			t.Fatalf("transport did not close its session %s: %+v (%v)", id, session, err)
		}
	}
	// Preserve the established connection lifetime: only a new connection
	// can establish a successor to its predecessor's closed MCP session.
	if _, err := api.ResolveSession(ctx, "closed-owner", input("native-a", "shared-instance")); !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("closed owner resolved execution: %v", err)
	}
	successor, err := api.ResolveSession(ctx, "new-owner", input("native-a", "new-instance"))
	if err != nil || successor == first || successor == sessions["native-b"] || successor == generic {
		t.Fatalf("new connection resolution = %s (%v)", successor, err)
	}
	if err := api.CloseSession(ctx, "late-close", protocol.SessionCloseInput{InstanceID: "shared-instance"}); err != nil {
		t.Fatal(err)
	}
	session, err := memory.GetSession(context.Background(), successor)
	if err != nil || session.EndedAt != nil {
		t.Fatalf("old connection closed successor: %+v (%v)", session, err)
	}
}


// Exercise the real persistent broker and SQLite across a fenced controller
// replacement. The rollback case restores the snapshot while the queue is
// untouched, before resuming the previous controller.
func TestUpgradePreservesDurableWorkAcrossCommitAndRollback(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		name := "commit"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			storeConfig := store.FallbackConfig(root)
			storeConfig.AllowUpgradeMaintenance = true
			openMemory := func() *store.Store {
				t.Helper()
				memory, err := store.New(storeConfig)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = memory.Close() })
				return memory
			}
			cfg := events.Config{Port: freePort(t), DataDir: filepath.Join(root, "events")}
			memory := openMemory()
			api, stop := startProtocolController(t, root, memory, cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			committed := protocol.ObservationCreateInput{
				ProjectID: "upgrade-committed", Type: "instruction", Mode: protocol.CreateStrict,
				Title: "Committed before upgrade", Content: "Preserve the committed observation",
			}
			original, err := api.Create(ctx, "upgrade-committed", committed)
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(root, "upgrade.maintenance")
			if err := os.WriteFile(marker, []byte("release transaction"), 0600); err != nil {
				t.Fatal(err)
			}
			pending := protocol.ObservationCreateInput{
				ProjectID: "upgrade-pending", Type: "instruction", Mode: protocol.CreateStrict,
				Title: "Queued during upgrade", Content: "Process this once after the fence opens",
			}
			invalid := protocol.ProjectPairInput{From: "missing-project", To: committed.ProjectID}
			bus, err := goeventsnats.New(ctx, goeventsnats.Config{URL: cfg.URL(), Stream: "MNEMO_COMMANDS"}, nats.Timeout(2*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if bus != nil {
					_ = bus.Close()
				}
			}()
			publish := func(op protocol.Operation, id string, input any) {
				t.Helper()
				request, err := protocol.NewRequest(op, id, input)
				if err != nil {
					t.Fatal(err)
				}
				command, err := events.NewCommand(request)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(command)
				if err != nil {
					t.Fatal(err)
				}
				if err := bus.Publish(ctx, goevents.Event{ID: command.ID, Topic: "mnemo.commands", Data: raw}); err != nil {
					t.Fatal(err)
				}
			}
			publish(protocol.OperationObservationCreate, "upgrade-committed", committed)
			publish(protocol.OperationObservationCreate, "upgrade-pending", pending)
			publish(protocol.OperationProjectMerge, "upgrade-invalid", invalid)
			event, err := protocol.NewEvent(protocol.EventExecutionStarted, "upgrade-event", "upgrade-execution",
				map[string]string{"directory": t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if err := events.Publish(ctx, cfg, event); err != nil {
				t.Fatal(err)
			}

			type durable struct {
				stream, consumer string
				target uint64
			}
			queues := []durable{
				{stream: "MNEMO_COMMANDS", consumer: "mnemo-controller-commands"},
				{stream: "MNEMO_EVENTS", consumer: "mnemo-controller"},
			}
			inspect := func(capture bool, complete bool) bool {
				t.Helper()
				nc, err := nats.Connect(cfg.URL(), nats.Timeout(2*time.Second))
				if err != nil {
					t.Fatal(err)
				}
				defer nc.Close()
				js, err := nc.JetStream(nats.Context(ctx))
				if err != nil {
					t.Fatal(err)
				}
				all := true
				for i := range queues {
					q := &queues[i]
					info, err := js.StreamInfo(q.stream)
					if err != nil {
						t.Fatal(err)
					}
					if capture {
						q.target = info.State.LastSeq
					} else if info.State.LastSeq < q.target {
						t.Fatalf("durable stream %s lost retained deliveries", q.stream)
					}
					consumer, err := js.ConsumerInfo(q.stream, q.consumer)
					if err != nil {
						t.Fatal(err)
					}
					if complete {
						all = all && consumer.AckFloor.Stream >= q.target
					} else if consumer.AckFloor.Stream >= q.target {
						t.Fatalf("fenced %s deliveries were acknowledged", q.stream)
					}
				}
				return all
			}
			inspect(true, false)
			if err := events.CheckUpgradeReady(ctx, cfg); err != nil {
				t.Fatalf("pending durable work blocked preflight: %v", err)
			}
			if err := bus.Close(); err != nil {
				t.Fatal(err)
			}
			bus = nil
			stop()
			if err := memory.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := recovery.Snapshot(ctx, root, "v1.0.0-upgrade-queue-test"); err != nil {
				t.Fatal(err)
			}

			memory = openMemory()
			api, stop = startProtocolController(t, root, memory, cfg)
			if err := events.VerifyUpgrade(ctx, cfg); err != nil {
				t.Fatalf("fenced candidate could not be verified: %v", err)
			}
			inspect(false, false)
			if project, err := memory.GetProjectByID(context.Background(), pending.ProjectID); err != nil || project != nil {
				t.Fatalf("candidate wrote before release commit: %+v (%v)", project, err)
			}
			if rollback {
				stop()
				if err := memory.Close(); err != nil {
					t.Fatal(err)
				}
				if err := recovery.Restore(ctx, root, "v1.0.0-upgrade-queue-test"); err != nil {
					t.Fatal(err)
				}
				memory = openMemory()
				api, _ = startProtocolController(t, root, memory, cfg)
				inspect(false, false)
			}
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			for !inspect(false, true) {
				select {
				case <-ctx.Done():
					t.Fatal("retained deliveries did not recover")
				case <-time.After(30 * time.Millisecond):
				}
			}
			retried, err := api.Create(ctx, "upgrade-committed", committed)
			if err != nil || retried != original {
				t.Fatalf("committed outcome changed: %+v (%v)", retried, err)
			}
			pendingRef, err := api.Create(ctx, "upgrade-pending", pending)
			if err != nil {
				t.Fatal(err)
			}
			for project, ref := range map[string]protocol.ResourceRef{
				committed.ProjectID: original, pending.ProjectID: pendingRef,
			} {
				rows, err := memory.SessionObservations(context.Background(), "mnemo-protocol-"+project, 10)
				if err != nil || len(rows) != 1 || rows[0].SyncID != ref.SyncID {
					t.Fatalf("project %s did not retain exactly one observation: %+v (%v)", project, rows, err)
				}
			}
			var coded *protocol.Error
			if _, err := api.MergeProjects(ctx, "upgrade-invalid", invalid); !errors.As(err, &coded) || coded.Code != protocol.CodeNotFound {
				t.Fatalf("invalid command did not retain a terminal outcome: %v", err)
			}
			if project, err := memory.GetProjectByID(context.Background(), event.ProjectID); err != nil || project == nil {
				t.Fatalf("retained execution event was not applied: %+v (%v)", project, err)
			}
		})
	}
}
