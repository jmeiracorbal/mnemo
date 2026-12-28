package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func acquireSQLiteWriteLock(t *testing.T, dataDir string) func() {
	t.Helper()
	dbPath := filepath.Join(dataDir, "memory.db")
	blocker, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout%3d5000")
	if err != nil {
		t.Fatalf("open blocker sqlite db: %v", err)
	}
	conn, err := blocker.Conn(context.Background())
	if err != nil {
		_ = blocker.Close()
		t.Fatalf("acquire blocker sqlite conn: %v", err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		_ = blocker.Close()
		t.Fatalf("begin immediate write lock: %v", err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
			_ = conn.Close()
			_ = blocker.Close()
		})
	}
	t.Cleanup(release)
	return release
}

func freeStoreTestPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func TestStoreSQLiteCancellationAndTransactionRollback(t *testing.T) {
	t.Run("aborts in-flight SQLite command when context expires during lock contention", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		sessionID, err := s.ResolveMCPInstanceSession(ctx, "project-ctx", t.TempDir(), "inst-ctx", 1)
		if err != nil {
			t.Fatal(err)
		}

		cmdReq, err := protocol.NewRequest(protocol.OperationObservationCreate, "req-blocked-write", protocol.ObservationCreateInput{
			SessionID: sessionID, ProjectID: "project-ctx", Type: "manual",
			Title: "Blocked Write", Content: "Should be aborted by SQLite context cancellation",
		})
		if err != nil {
			t.Fatal(err)
		}
		rawCmd, err := json.Marshal(cmdReq)
		if err != nil {
			t.Fatal(err)
		}

		releaseLock := acquireSQLiteWriteLock(t, s.DataDir())

		// Let opCtx expire while ApplyCommand is blocked on SQLite's write lock,
		// then release the lock shortly after so SQLite wakes up and must abort
		// instead of committing the write.
		opCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		go func() {
			<-opCtx.Done()
			time.Sleep(50 * time.Millisecond)
			releaseLock()
		}()

		start := time.Now()
		_, err = s.ApplyCommand(opCtx, protocol.NewDeliveryIdentity("cmd-blocked-write", rawCmd), rawCmd)
		elapsed := time.Since(start)
		releaseLock()

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ApplyCommand under write lock = %v, want context.DeadlineExceeded (elapsed=%v)", err, elapsed)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("ApplyCommand took %v, expected abort well before 5s busy_timeout", elapsed)
		}

		results, err := s.Search(ctx, "Blocked Write", SearchOptions{Project: "project-ctx"})
		if err != nil {
			t.Fatalf("Search after canceled write: %v", err)
		}
		if len(results) != 0 {
			t.Fatalf("found %d observations after canceled write, want 0", len(results))
		}
		if _, err := s.q.GetProcessedMCPCommandResult(ctx, protocol.Version+":req-blocked-write"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("processed command claim survived canceled write: err=%v, want sql.ErrNoRows", err)
		}
	})

	t.Run("rolls back partial SQLite transaction on mid-transaction cancellation", func(t *testing.T) {
		s := newTestStore(t)
		ctx := context.Background()
		sessionID, err := s.ResolveMCPInstanceSession(ctx, "project-rollback", t.TempDir(), "inst-rb", 1)
		if err != nil {
			t.Fatal(err)
		}

		txCtx, cancel := context.WithCancel(ctx)
		err = s.withWriteTransaction(txCtx, func(tx WriteTransaction) error {
			q := tx.writeQueries()
			if _, err := q.ClaimProcessedMCPCommand(txCtx, dbgen.ClaimProcessedMCPCommandParams{
				ID: protocol.Version + ":req-rollback", Action: protocol.Version, RequestHash: "hash-rb",
			}); err != nil {
				return err
			}
			syncID, err := newSyncID(s.entropy, "obs")
			if err != nil {
				return err
			}
			obsID, err := q.InsertObservation(txCtx, dbgen.InsertObservationParams{
				SyncID: sqlNullString(syncID), SessionID: sessionID,
				Type: "manual", Title: "Uncommitted", Content: "Must roll back",
				Scope: "project", NormalizedHash: sqlNullString(hashNormalized("Must roll back")),
			})
			if err != nil {
				return err
			}
			if _, err := q.GetLiveObservation(txCtx, obsID); err != nil {
				return fmt.Errorf("row missing inside transaction: %w", err)
			}
			cancel()
			return q.InsertObservationTag(txCtx, dbgen.InsertObservationTagParams{
				ObservationID: obsID, Tag: "rollback-tag",
			})
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("withWriteTransaction mid-transaction cancel = %v, want context.Canceled", err)
		}

		results, err := s.Search(ctx, "Uncommitted", SearchOptions{Project: "project-rollback"})
		if err != nil {
			t.Fatalf("Search after rollback: %v", err)
		}
		if len(results) != 0 {
			t.Fatalf("got %d observations after transaction rollback, want 0", len(results))
		}
		if _, err := s.q.GetProcessedMCPCommandResult(ctx, protocol.Version+":req-rollback"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("processed command claim survived rollback: err=%v, want sql.ErrNoRows", err)
		}
	})

	t.Run("rejects pre-canceled and nil contexts across protocol and durable entrypoints", func(t *testing.T) {
		s := newTestStore(t)
		canceled, cancel := context.WithCancel(context.Background())
		cancel()

		searchReq, err := protocol.NewRequest(protocol.OperationStatsGet, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		rawSearch, err := json.Marshal(searchReq)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ExecuteProtocolRequest(nil, rawSearch); err == nil { //nolint:staticcheck // intentionally testing nil context rejection
			t.Fatal("ExecuteProtocolRequest(nil) succeeded, want error")
		}
		if _, err := s.ExecuteProtocolRequest(canceled, rawSearch); !errors.Is(err, context.Canceled) {
			t.Fatalf("ExecuteProtocolRequest(canceled) = %v, want context.Canceled", err)
		}

		cmdReq, err := protocol.NewRequest(protocol.OperationSessionClose, "req-pre-cancel", protocol.SessionCloseInput{
			InstanceID: "inst-pre-cancel",
		})
		if err != nil {
			t.Fatal(err)
		}
		rawCmd, err := json.Marshal(cmdReq)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyCommand(nil, protocol.NewDeliveryIdentity("cmd-nil", rawCmd), rawCmd); err == nil { //nolint:staticcheck // intentionally testing nil context rejection
			t.Fatal("ApplyCommand(nil) succeeded, want error")
		}
		if _, err := s.ApplyCommand(canceled, protocol.NewDeliveryIdentity("cmd-pre-cancel", rawCmd), rawCmd); !errors.Is(err, context.Canceled) {
			t.Fatalf("ApplyCommand(canceled) = %v, want context.Canceled", err)
		}
		event, err := protocol.NewEvent(protocol.EventExecutionStarted, "project-ctx", "exec-1", protocol.ExecutionStartedPayload{Directory: "/tmp"})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ApplyDurableEvent(canceled, testEventIdentity(t, event), event); !errors.Is(err, context.Canceled) {
			t.Fatalf("ApplyDurableEvent(canceled) = %v, want context.Canceled", err)
		}
	})
}

func TestDurableCommandLifecycleAndRecovery(t *testing.T) {
	t.Run("accepted durable command commits despite caller cancellation", func(t *testing.T) {
		root := t.TempDir()
		port := freeStoreTestPort(t)
		if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n", port)), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := events.LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		memory, err := New(testStoreConfig(t, root))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = memory.Close() }()

		controller, err := events.NewController(cfg, memory)
		if err != nil {
			t.Fatal(err)
		}
		runCtx, stopRun := context.WithCancel(context.Background())
		runDone := make(chan error, 1)
		go func() { runDone <- controller.Run(runCtx) }()
		defer func() {
			stopRun()
			if runErr := <-runDone; runErr != nil {
				t.Errorf("controller Run error = %v", runErr)
			}
			controller.Close()
		}()
		select {
		case <-controller.Ready():
		case <-time.After(5 * time.Second):
			t.Fatal("controller did not become ready")
		}

		// Hold a real SQLite write lock so JetStream accepts the command while
		// ApplyCommand blocks in SQLite.
		releaseLock := acquireSQLiteWriteLock(t, root)

		createReq, err := protocol.NewRequest(protocol.OperationObservationCreate, "req-caller-cancel-1", protocol.ObservationCreateInput{
			ProjectID: "project-durable", Type: "decision",
			Title: "Durable After Caller Cancel", Content: "Must commit after caller gives up",
		})
		if err != nil {
			t.Fatal(err)
		}

		callerCtx, cancelCaller := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancelCaller()
		var resp protocol.Response
		err = events.Call(callerCtx, cfg, createReq, &resp)
		if !errors.Is(err, context.DeadlineExceeded) {
			releaseLock()
			t.Fatalf("events.Call error = %v, want context.DeadlineExceeded", err)
		}

		// Release SQLite lock: controller must finish committing the accepted command.
		releaseLock()

		deadline := time.Now().Add(5 * time.Second)
		for {
			results, err := memory.Search(context.Background(), "Durable After Caller Cancel", SearchOptions{Project: "project-durable"})
			if err == nil && len(results) == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("accepted durable command did not commit after caller cancellation (results=%d, err=%v)", len(results), err)
			}
			time.Sleep(25 * time.Millisecond)
		}

		// Retrying with the same request_id must return the committed outcome idempotently.
		var retryResp protocol.Response
		retryCtx, cancelRetry := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelRetry()
		if err := events.Call(retryCtx, cfg, createReq, &retryResp); err != nil {
			t.Fatalf("idempotent retry failed: %v", err)
		}
		if retryResp.Error != nil {
			t.Fatalf("idempotent retry protocol error: %v", retryResp.Error)
		}
		results, err := memory.Search(context.Background(), "Durable After Caller Cancel", SearchOptions{Project: "project-durable"})
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 {
			t.Fatalf("got %d observations after idempotent retry, want 1", len(results))
		}
	})

	t.Run("rolled-back durable command stays unacknowledged and recovers on next controller generation", func(t *testing.T) {
		root := t.TempDir()
		port := freeStoreTestPort(t)
		if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n", port)), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := events.LoadConfig(root)
		if err != nil {
			t.Fatal(err)
		}

		// Generation 1: abort the SQLite commit of the durable command so withWriteTransaction
		// rolls back both the observation and the processed_mcp_commands claim,
		// and JetStream NAKs the delivery for recovery.
		memory1, err := New(testStoreConfig(t, root))
		if err != nil {
			t.Fatal(err)
		}
		commitAborted := make(chan struct{}, 1)
		memory1.hooks.commit = func(_ *sql.Tx) error {
			select {
			case commitAborted <- struct{}{}:
			default:
			}
			return context.Canceled
		}

		controller1, err := events.NewController(cfg, memory1)
		if err != nil {
			_ = memory1.Close()
			t.Fatal(err)
		}
		runCtx1, stopRun1 := context.WithCancel(context.Background())
		runDone1 := make(chan error, 1)
		go func() { runDone1 <- controller1.Run(runCtx1) }()
		select {
		case <-controller1.Ready():
		case <-time.After(5 * time.Second):
			stopRun1()
			if runErr := <-runDone1; runErr != nil {
				t.Errorf("controller 1 Run error = %v", runErr)
			}
			controller1.Close()
			_ = memory1.Close()
			t.Fatal("controller 1 did not become ready")
		}

		createReq, err := protocol.NewRequest(protocol.OperationObservationCreate, "req-recover-1", protocol.ObservationCreateInput{
			ProjectID: "project-recover", Type: "decision",
			Title: "Recovered Durable Command", Content: "Must survive rollback and controller restart",
		})
		if err != nil {
			t.Fatal(err)
		}

		callerCtx, cancelCaller := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancelCaller()
		var resp protocol.Response
		err = events.Call(callerCtx, cfg, createReq, &resp)
		if !errors.Is(err, context.DeadlineExceeded) {
			stopRun1()
			if runErr := <-runDone1; runErr != nil {
				t.Errorf("controller 1 Run error = %v", runErr)
			}
			controller1.Close()
			_ = memory1.Close()
			t.Fatalf("events.Call error = %v, want context.DeadlineExceeded", err)
		}

		select {
		case <-commitAborted:
		case <-time.After(3 * time.Second):
			stopRun1()
			if runErr := <-runDone1; runErr != nil {
				t.Errorf("controller 1 Run error = %v", runErr)
			}
			controller1.Close()
			_ = memory1.Close()
			t.Fatal("controller 1 never attempted to commit durable command")
		}
		// Allow go-events to deliver the NAK before shutting down generation 1.
		time.Sleep(100 * time.Millisecond)

		stopRun1()
		if runErr := <-runDone1; runErr != nil {
			controller1.Close()
			_ = memory1.Close()
			t.Fatalf("controller 1 Run error = %v", runErr)
		}
		controller1.Close()
		if err := memory1.Close(); err != nil {
			t.Fatalf("close memory 1: %v", err)
		}

		// Verify generation 1 rolled back both the observation and command claim.
		memory2, err := New(testStoreConfig(t, root))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = memory2.Close() }()
		beforeRecovery, err := memory2.Search(context.Background(), "Recovered Durable Command", SearchOptions{Project: "project-recover"})
		if err != nil {
			t.Fatal(err)
		}
		if len(beforeRecovery) != 0 {
			t.Fatalf("found %d observations before recovery, want 0", len(beforeRecovery))
		}
		if _, err := memory2.q.GetProcessedMCPCommandResult(context.Background(), protocol.Version+":req-recover-1"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("processed command claim survived rollback: err=%v, want sql.ErrNoRows", err)
		}

		// Generation 2: restart controller against same JetStream + SQLite store.
		controller2, err := events.NewController(cfg, memory2)
		if err != nil {
			t.Fatal(err)
		}
		runCtx2, stopRun2 := context.WithCancel(context.Background())
		runDone2 := make(chan error, 1)
		go func() { runDone2 <- controller2.Run(runCtx2) }()
		defer func() {
			stopRun2()
			if runErr := <-runDone2; runErr != nil {
				t.Errorf("controller 2 Run error = %v", runErr)
			}
			controller2.Close()
		}()
		select {
		case <-controller2.Ready():
		case <-time.After(5 * time.Second):
			t.Fatal("controller 2 did not become ready")
		}

		deadline := time.Now().Add(8 * time.Second)
		for {
			results, err := memory2.Search(context.Background(), "Recovered Durable Command", SearchOptions{Project: "project-recover"})
			if err == nil && len(results) == 1 {
				break
			}
			if time.Now().After(deadline) {
				complete, pe, pc, rerr := controller2.RecoveryProgress()
				t.Fatalf("controller 2 did not recover durable command from JetStream (results=%d, err=%v, recovery complete=%v pe=%d pc=%d rerr=%v)", len(results), err, complete, pe, pc, rerr)
			}
			time.Sleep(50 * time.Millisecond)
		}

		// Verify idempotency record was also committed during recovery.
		var retryResp protocol.Response
		retryCtx, cancelRetry := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelRetry()
		if err := events.Call(retryCtx, cfg, createReq, &retryResp); err != nil {
			t.Fatalf("retry after recovery failed: %v", err)
		}
		if retryResp.Error != nil {
			t.Fatalf("retry after recovery returned protocol error: %v", retryResp.Error)
		}
		afterRetry, err := memory2.Search(context.Background(), "Recovered Durable Command", SearchOptions{Project: "project-recover"})
		if err != nil {
			t.Fatal(err)
		}
		if len(afterRetry) != 1 {
			t.Fatalf("got %d observations after retry, want 1", len(afterRetry))
		}
	})
}

func TestReadAndWriteTransactionCapabilities(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	sessionID := newTestSession(t, s, "snapshot-permissions", "project")

	// Assert the concrete query and domain method sets, not an error returned
	// by a write implementation that is still reachable from a read view.
	type mutation interface {
		AddObservation(context.Context, AddObservationParams) (int64, error)
	}
	checkRead := func(owner *readStore) {
		t.Helper()
		_, err := withReadTransaction(ctx, owner, func(reader *readStore) (struct{}, error) {
			if reader.snapshot == nil {
				t.Fatal("snapshot has no transaction")
			}
			if owner.snapshot != nil && reader.snapshot != owner.snapshot {
				t.Fatal("snapshot opened a second transaction")
			}
			if _, ok := any(reader).(mutation); ok {
				t.Fatal("read domain exposes mutation methods")
			}
			if _, ok := any(reader.snapshot).(Transaction); ok {
				t.Fatal("read domain exposes transaction lifecycle capability")
			}
			if _, ok := any(reader.snapshot).(WriteTransaction); ok {
				t.Fatal("read snapshot exposes write transaction capability")
			}
			if _, ok := any(reader.q).(dbgen.Querier); ok {
				t.Fatal("read snapshot exposes unrestricted SQL queries")
			}
			if _, err := reader.Stats(ctx); err != nil {
				return struct{}{}, err
			}
			return withReadTransaction(ctx, reader, func(nested *readStore) (struct{}, error) {
				if nested.snapshot != reader.snapshot {
					t.Fatal("nested read opened a second transaction")
				}
				return struct{}{}, nil
			})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	checkRead(&s.readStore)
	if err := s.withWriteTransaction(ctx, func(tx WriteTransaction) error {
		if _, ok := any(tx).(Transaction); ok {
			t.Fatal("write capability exposes transaction completion")
		}
		type rawSQL interface {
			exec(context.Context, string, ...any) (sql.Result, error)
		}
		if _, ok := any(tx).(rawSQL); ok {
			t.Fatal("write capability exposes arbitrary transaction SQL")
		}
		writer := s.transactionStore(tx)
		checkRead(&writer.readStore)
		_, err := writer.AddObservation(ctx, AddObservationParams{
			SessionID: sessionID, Project: "project", Type: "note",
			Title: "authorized write", Content: "the command retains its write capability",
		})
		if err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.SessionObservations(ctx, sessionID, 10)
	if err != nil || len(rows) != 1 || rows[0].Title != "authorized write" {
		t.Fatalf("unexpected committed observations: %+v (%v)", rows, err)
	}
}
