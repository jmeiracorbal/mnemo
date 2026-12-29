package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	goevents "github.com/jmeiracorbal/go-events"
	goeventsnats "github.com/jmeiracorbal/go-events/adapters/nats"
	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/db/recovery"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/sessionreaper"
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
	memory, err := store.New(testStoreConfig(t, root))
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
	observations, err := observationsInSession(context.Background(), memory, "mnemo-protocol-project-alpha")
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
	memory, err := store.New(testStoreConfig(t, root))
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
		observations, err := observationsInSession(context.Background(), memory, sessionID)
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
	memory, err = store.New(testStoreConfig(t, root))
	if err != nil {
		t.Fatal(err)
	}
	api, _ := startProtocolController(t, root, memory, cfg)
	recovered, err := api.Create(ctx, request.RequestID, input)
	if err != nil {
		t.Fatalf("retry after missing response: %v", err)
	}
	observations, err := observationsInSession(context.Background(), memory, sessionID)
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
			AgentID: "codex", SourceKindID: store.SourceMCP,
			ToolID: "mem_save", MCPClientID: "codex",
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
	rows, err := observationsInSession(context.Background(), memory, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].SyncID != ref.SyncID {
		t.Fatalf("MCP session attribution lost: %+v", rows)
	}
	if rows[0].Provenance == nil || rows[0].Provenance.AgentID != "codex" ||
		rows[0].Provenance.SourceKindID != store.SourceMCP ||
		rows[0].Provenance.ToolID != "mem_save" {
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
			AgentID: "opencode", NativeID: nativeID,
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
			AgentID: "opencode", NativeID: nativeID, OccurredAt: time.Now().UTC(),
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
			observations, err := observationsInSession(context.Background(), memory, id)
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
			storeConfig := testStoreConfig(t, root)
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
				rows, err := observationsInSession(context.Background(), memory, "mnemo-protocol-"+project)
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

func TestPublicConcurrentTransportSessionsAcrossConsolidation(t *testing.T) {
	_, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	const source, destination = "transport-source", "transport-destination"
	const shared, independent = "shared-instance", "independent-instance"
	directory := t.TempDir()
	input := func(project, instance string) protocol.SessionResolveInput {
		return protocol.SessionResolveInput{
			ProjectID: project, Directory: directory,
			InstanceID: instance, PID: os.Getpid(),
		}
	}

	// All calls have independent logical command identities. Reusing the
	// same request ID would only test command replay, not session uniqueness.
	resolveBatch := func(prefix string, inputs []protocol.SessionResolveInput) string {
		t.Helper()
		type outcome struct {
			id string
			err error
		}
		start := make(chan struct{})
		ready := make(chan struct{}, len(inputs))
		results := make(chan outcome, len(inputs))
		for i, resolve := range inputs {
			requestID := fmt.Sprintf("%s-%d", prefix, i)
			go func() {
				ready <- struct{}{}
				<-start
				id, err := api.ResolveSession(ctx, requestID, resolve)
				results <- outcome{id: id, err: err}
			}()
		}
		for range inputs {
			<-ready
		}
		close(start)
		var sessionID string
		for range inputs {
			result := <-results
			if result.err != nil || result.id == "" {
				t.Errorf("resolve %s: %q (%v)", prefix, result.id, result.err)
				continue
			}
			if sessionID == "" {
				sessionID = result.id
			} else if result.id != sessionID {
				t.Errorf("multiple sessions for %s: %q and %q", prefix, sessionID, result.id)
			}
		}
		if t.Failed() {
			t.FailNow()
		}
		return sessionID
	}

	resolve := func(requestID string, request protocol.SessionResolveInput) string {
		t.Helper()
		id, err := api.ResolveSession(ctx, requestID, request)
		if err != nil || id == "" {
			t.Fatalf("resolve %s: %q (%v)", requestID, id, err)
		}
		return id
	}

	firstInput := input(source, shared)
	first := resolveBatch("initial", []protocol.SessionResolveInput{
		firstInput, firstInput, firstInput, firstInput,
	})
	otherProject := resolve("other-project", input(destination, shared))
	otherInstance := resolve("other-instance", input(source, independent))
	if first == otherProject || first == otherInstance || otherProject == otherInstance {
		t.Fatal("different ownership identities shared a transport-only session")
	}

	pair := protocol.ProjectPairInput{From: source, To: destination}
	var coded *protocol.Error
	if _, err := api.MergeProjects(ctx, "conflicting-merge", pair); !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("consolidation of conflicting open sessions: %v", err)
	}
	if err := api.CloseSession(ctx, "close-shared", protocol.SessionCloseInput{InstanceID: shared}); err != nil {
		t.Fatal(err)
	}
	merged, err := api.MergeProjects(ctx, "merge-closed", pair)
	if err != nil || !merged.Merged {
		t.Fatalf("consolidation after closure: %+v (%v)", merged, err)
	}

	// Both namespaces now address the same owner. Replaying a committed
	// command must still return its original, closed session.
	if replay := resolve("initial-0", firstInput); replay != first {
		t.Fatalf("original outcome changed after close and merge: %q != %q", replay, first)
	}
	current := resolveBatch("consolidated", []protocol.SessionResolveInput{
		input(source, shared), input(destination, shared),
		input(source, shared), input(destination, shared),
	})
	if current == first || current == otherProject || current == otherInstance {
		t.Fatal("new transport lifetime reused another session")
	}
	if replay := resolve("consolidated-0", input(source, shared)); replay != current {
		t.Fatalf("new outcome changed on replay: %q != %q", replay, current)
	}
	if kept := resolve("independent-after-merge", input(destination, independent)); kept != otherInstance {
		t.Fatalf("independent session lost during consolidation: %q != %q", kept, otherInstance)
	}

	// Read all persisted sessions through the public controller contract.
	// Matching returned IDs alone would not detect an unreferenced duplicate.
	archive, err := api.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantClosed := map[string]bool{
		first: true, otherProject: true, otherInstance: false, current: false,
	}
	if len(archive.Sessions) != len(wantClosed) {
		t.Fatalf("unexpected persisted sessions: %+v", archive.Sessions)
	}
	for _, session := range archive.Sessions {
		closed, ok := wantClosed[session.SessionID]
		if !ok || session.ProjectID != destination || session.IsDeleted || (session.EndedAt != nil) != closed {
			t.Fatalf("unexpected session ownership or lifecycle: %+v", session)
		}
		delete(wantClosed, session.SessionID)
	}
	if len(wantClosed) != 0 {
		t.Fatalf("missing persisted sessions: %+v", wantClosed)
	}
}

func TestPublicMCPInstanceInventory(t *testing.T) {
	_, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var lifecycle sessionreaper.SessionLifecycle = api

	type owner struct {
		InstanceID string
		PID        int
	}
	check := func(want map[owner]bool) {
		t.Helper()
		instances, err := lifecycle.ListOpenMCPInstances(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(instances) != len(want) {
			t.Fatalf("transport inventory = %+v, want %+v", instances, want)
		}
		for _, instance := range instances {
			key := owner{InstanceID: instance.InstanceID, PID: instance.PID}
			if !want[key] || instance.CloseRequestID == "" || len(instance.ObservedTokens) == 0 {
				t.Fatalf("unexpected or duplicated instance: %+v", instance)
			}
			delete(want, key)
		}
	}
	check(map[owner]bool{})
	dir := t.TempDir()
	inputs := []protocol.SessionResolveInput{
		{ProjectID: "alpha", Directory: dir, InstanceID: "shared", PID: 100},
		{ProjectID: "beta", Directory: dir, InstanceID: "shared", PID: 100},
		{ProjectID: "alpha", Directory: dir, InstanceID: "other", PID: 200},
		{ProjectID: "alpha", Directory: dir, AgentID: "external", NativeID: "native-only"},
	}
	for i, input := range inputs {
		if _, err := api.ResolveSession(ctx, fmt.Sprintf("inventory-%d", i), input); err != nil {
			t.Fatal(err)
		}
	}
	check(map[owner]bool{
		{InstanceID: "shared", PID: 100}: true,
		{InstanceID: "other", PID: 200}: true,
	})
	if err := lifecycle.CloseSession(ctx, "inventory-close", protocol.SessionCloseInput{InstanceID: "shared"}); err != nil {
		t.Fatal(err)
	}
	check(map[owner]bool{{InstanceID: "other", PID: 200}: true})
}

func TestOrphanCleanupUsesControllerLifecycleContract(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	dir := t.TempDir()
	inputs := []struct {
		input protocol.SessionResolveInput
		open bool
	}{
		{protocol.SessionResolveInput{ProjectID: "alpha", Directory: dir, InstanceID: "live", PID: 100}, true},
		{protocol.SessionResolveInput{ProjectID: "alpha", Directory: dir, InstanceID: "dead", PID: 200}, false},
		{protocol.SessionResolveInput{ProjectID: "beta", Directory: dir, InstanceID: "dead", PID: 200}, false},
		{protocol.SessionResolveInput{ProjectID: "gamma", Directory: dir, InstanceID: "dead", PID: 100}, true},
		{protocol.SessionResolveInput{ProjectID: "alpha", Directory: dir, InstanceID: "unknown", PID: 0}, true},
		{protocol.SessionResolveInput{ProjectID: "alpha", Directory: dir, AgentID: "external", NativeID: "native-only"}, true},
	}
	want := make(map[string]bool)
	for i, entry := range inputs {
		id, err := api.ResolveSession(ctx, fmt.Sprintf("reaper-resolve-%d", i), entry.input)
		if err != nil {
			t.Fatal(err)
		}
		want[id] = entry.open
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		sessionreaper.Reaper{
			Lifecycle: api,
			Alive: func(pid int) bool { return pid == 100 },
			Interval: time.Hour,
			Log: io.Discard,
		}.Run(runCtx)
	}()
	defer func() { stop(); <-done }()
	for {
		instances, err := api.ListOpenMCPInstances(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dead := false
		for _, instance := range instances {
			if instance.PID == 200 {
				dead = true
			}
		}
		if !dead {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("orphaned instance was not closed through controller")
		case <-time.After(20*time.Millisecond):
		}
	}
	for id, open := range want {
		session, err := memory.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (session.EndedAt == nil) != open {
			t.Fatalf("session %s open = %v, want %v", id, session.EndedAt == nil, open)
		}
	}
}

func TestGuardedMCPClosureRecoveryAndConcurrency(t *testing.T) {
	root := t.TempDir()
	storeConfig := testStoreConfig(t, root)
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
	memory := openMemory()
	cfg := events.Config{Port: freePort(t), DataDir: filepath.Join(root, "events")}
	api, stop := startProtocolController(t, root, memory, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	const instance = "guarded-owner"
	resolve := func(id, project string, pid int) string {
		t.Helper()
		session, err := api.ResolveSession(ctx, id, protocol.SessionResolveInput{
			ProjectID: project, Directory: dir, InstanceID: instance, PID: pid,
		})
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	inventory := func(pid int) protocol.MCPInstance {
		t.Helper()
		instances, err := api.ListOpenMCPInstances(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, owner := range instances {
			if owner.InstanceID == instance && owner.PID == pid {
				return owner
			}
		}
		t.Fatalf("missing inventory for PID %d: %+v", pid, instances)
		return protocol.MCPInstance{}
	}
	assertOpen := func(id string, want bool) {
		t.Helper()
		session, err := memory.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (session.EndedAt == nil) != want {
			t.Fatalf("session %s open = %v, want %v", id, session.EndedAt == nil, want)
		}
	}
	guarded := func(owner protocol.MCPInstance) protocol.SessionCloseInput {
		return protocol.SessionCloseInput{
			InstanceID: owner.InstanceID, ExpectedPID: &owner.PID, ObservedTokens: owner.ObservedTokens,
		}
	}
	first := resolve("guarded-first", "alpha", 100)
	second := resolve("guarded-second", "beta", 100)
	observed := inventory(100)
	repeated := inventory(100)
	if len(observed.ObservedTokens) != 2 || observed.CloseRequestID == "" ||
		observed.CloseRequestID != repeated.CloseRequestID ||
		!slices.Equal(observed.ObservedTokens, repeated.ObservedTokens) {
		t.Fatalf("unstable ownership inventory: %+v / %+v", observed, repeated)
	}
	for _, token := range observed.ObservedTokens {
		if token == first || token == second {
			t.Fatal("inventory exposed session identity instead of an opaque token")
		}
	}
	// The guarded command must not close newly created sessions, even if
	// the same instance and PID own them by the time the command applies.
	third := resolve("guarded-third", "gamma", 100)
	other := resolve("guarded-other-pid", "delta", 200)
	changed := inventory(100)
	if changed.CloseRequestID == observed.CloseRequestID || len(changed.ObservedTokens) != 3 {
		t.Fatalf("changed ownership set retained its request ID: %+v", changed)
	}
	var coded *protocol.Error
	if err := api.CloseSession(ctx, "invalid-guarded-request", guarded(observed)); !errors.As(err, &coded) || coded.Code != protocol.CodeInvalidRequest {
		t.Fatalf("mismatched guarded command ID: %v", err)
	}
	assertOpen(first, true)

	marker := filepath.Join(root, "upgrade.maintenance")
	if err := os.WriteFile(marker, []byte("release transaction"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := api.ListOpenMCPInstances(ctx); !errors.As(err, &coded) || coded.Code != protocol.CodeUnavailable {
		t.Fatalf("maintenance allowed inventory query: %v", err)
	}
	// Publish a closure during maintenance with no reply subscriber.
	// Its durable delivery must remain pending, rather than close sessions
	// before the release boundary or disappear when the service restarts.
	request, err := protocol.NewRequest(protocol.OperationSessionClose, observed.CloseRequestID, guarded(observed))
	if err != nil {
		t.Fatal(err)
	}
	command, err := events.NewCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	command.Reply = nats.NewInbox()
	raw, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	bus, err := goeventsnats.New(ctx, goeventsnats.Config{URL: cfg.URL(), Stream: "MNEMO_COMMANDS"}, nats.Timeout(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	publishErr := bus.Publish(ctx, goevents.Event{ID: command.ID, Topic: "mnemo.commands", Data: raw})
	if err := errors.Join(publishErr, bus.Close()); err != nil {
		t.Fatal(err)
	}
	progress := func() (uint64, uint64) {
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
		stream, err := js.StreamInfo("MNEMO_COMMANDS")
		if err != nil {
			t.Fatal(err)
		}
		consumer, err := js.ConsumerInfo("MNEMO_COMMANDS", "mnemo-controller-commands")
		if err != nil {
			t.Fatal(err)
		}
		return stream.State.LastSeq, consumer.AckFloor.Stream
	}
	sequence, ack := progress()
	if ack >= sequence {
		t.Fatal("maintenance acknowledged the guarded command")
	}
	assertOpen(first, true)
	assertOpen(second, true)
	stop()
	if err := memory.Close(); err != nil {
		t.Fatal(err)
	}
	memory = openMemory()
	api, stop = startProtocolController(t, root, memory, cfg)
	last, ack := progress()
	if last < sequence || ack >= sequence {
		t.Fatal("restart lost or acknowledged fenced work")
	}
	assertOpen(first, true)
	assertOpen(second, true)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	for {
		_, ack := progress()
		if ack >= sequence {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("guarded closure did not recover")
		case <-time.After(30*time.Millisecond):
		}
	}
	assertOpen(first, false)
	assertOpen(second, false)
	assertOpen(third, true)
	assertOpen(other, true)
	// Replay the committed command through the public client after the
	// original reply was lost. Its outcome cannot close an unobserved row.
	if err := api.CloseSession(ctx, observed.CloseRequestID, guarded(observed)); err != nil {
		t.Fatal(err)
	}
	assertOpen(third, true)
	assertOpen(other, true)

	remaining := inventory(100)
	if len(remaining.ObservedTokens) != 1 || remaining.CloseRequestID == observed.CloseRequestID {
		t.Fatalf("remaining ownership set: %+v", remaining)
	}
	// Ordinary disconnect and orphan detection race on the same transport.
	// Both commands must complete and replay without mutating successors.
	begin := make(chan struct{})
	results := make(chan error, 2)
	normal := protocol.SessionCloseInput{InstanceID: instance}
	go func() {
		<-begin
		results <- api.CloseSession(ctx, remaining.CloseRequestID, guarded(remaining))
	}()
	go func() {
		<-begin
		results <- api.CloseSession(ctx, "guarded-normal-close", normal)
	}()
	close(begin)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	assertOpen(third, false)
	assertOpen(other, false)
	successor := resolve("guarded-successor", "gamma", 100)
	if successor == third {
		t.Fatal("closed session was reopened")
	}
	stop()
	if err := memory.Close(); err != nil {
		t.Fatal(err)
	}
	memory = openMemory()
	api, _ = startProtocolController(t, root, memory, cfg)
	if err := api.CloseSession(ctx, remaining.CloseRequestID, guarded(remaining)); err != nil {
		t.Fatal(err)
	}
	if err := api.CloseSession(ctx, "guarded-normal-close", normal); err != nil {
		t.Fatal(err)
	}
	assertOpen(successor, true)
	current := inventory(100)
	if current.CloseRequestID == remaining.CloseRequestID {
		t.Fatal("successor reused the retired closure identity")
	}
	if err := api.CloseSession(ctx, current.CloseRequestID, guarded(current)); err != nil {
		t.Fatal(err)
	}
	assertOpen(successor, false)
}
