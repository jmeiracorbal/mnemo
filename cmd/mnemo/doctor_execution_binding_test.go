package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/internal/doctor"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/nats-io/nats.go"
)

func TestDoctorFixRepairsExecutionBindingsThroughController(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataDir := filepath.Join(home, ".mnemo")
	cfg := store.FallbackConfig(dataDir)
	seed, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = seed.Close() }()
	input := protocol.SessionResolveInput{
		ProjectID: "local-project", AgentID: string(agents.AgentPi),
		NativeID: "native-doctor", Directory: home,
	}
	request, err := protocol.NewRequest(protocol.OperationSessionResolve, "seed-native", input)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := seed.ApplyCommand(context.Background(), protocol.NewDeliveryIdentity("seed-delivery", payload), payload)
	if err != nil {
		t.Fatal(err)
	}
	var response protocol.Response
	if err := json.Unmarshal(raw, &response); err != nil || response.Error != nil {
		t.Fatalf("seed resolve: %s (%v)", raw, err)
	}
	var resolved protocol.SessionResolveOutput
	if err := json.Unmarshal(response.Payload, &resolved); err != nil {
		t.Fatal(err)
	}
	foreign, err := seed.ResolveMCPInstanceSession(context.Background(), "foreign-project", home, "foreign-instance", os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	foreign2, err := seed.ResolveMCPInstanceSession(context.Background(), "foreign-project", home, "foreign-instance-2", os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.AddObservation(context.Background(), store.AddObservationParams{
		SessionID: foreign2, Project: "foreign-project", Type: "manual", Title: "Valid foreign memory", Content: "preserve",
	}); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	identity, err := agents.NewIdentity(agents.AgentPi, input.ProjectID, input.NativeID)
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce a legacy invalid binding in the offline test fixture.
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := dbgen.New(db).BindExecutionSessionKey(context.Background(), dbgen.BindExecutionSessionKeyParams{
		Project: input.ProjectID, ExecutionKey: identity.Execution, SessionID: foreign,
	}); err != nil {
		t.Fatal(err)
	}
	const retiredKey = "ambiguous-native-execution"
	if err := dbgen.New(db).BindExecutionSessionKey(context.Background(), dbgen.BindExecutionSessionKeyParams{
		Project: input.ProjectID, ExecutionKey: retiredKey, SessionID: foreign2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n", lifecycleTestPort(t))), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runControllerLifecycle(ctx, cfg) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("controller lifecycle: %v", err)
			}
		case <-time.After(10*time.Second):
			t.Error("controller did not stop")
		}
	}()
	if _, err := waitControllerGeneration(ctx, dataDir, ""); err != nil {
		t.Fatal(err)
	}
	opts := doctorOptions{Agent: "all", Path: home, Home: home, DataDir: dataDir}
	before := doctor.BuildReport(toDoctorOptions(opts))
	check := checkByID(before, "execution_bindings")
	repairable := 0
	for _, problem := range check.ExecutionBindings {
		if problem.RepairSessionID != "" && !problem.OrphanSession {
			repairable++
		}
	}
	if check.Status != "error" || repairable != 1 || check.Fix == "" {
		t.Fatalf("diagnosis: %+v", check)
	}
	eventCfg, err := events.LoadActiveConfig(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	event, err := protocol.NewEvent(protocol.EventWorkspaceFileChanged, input.ProjectID, retiredKey, map[string]string{"path": "pending.go", "action": "modified"})
	if err != nil {
		t.Fatal(err)
	}
	if err := events.Publish(ctx, eventCfg, event); err != nil {
		t.Fatal(err)
	}
	rejected, err := protocol.NewEvent(protocol.EventWorkspaceFileChanged, input.ProjectID, retiredKey, map[string]string{"private": "PRIVATE-DELIVERY-PAYLOAD"})
	if err != nil {
		t.Fatal(err)
	}
	if err := events.Publish(ctx, eventCfg, rejected); err != nil {
		t.Fatal(err)
	}
	api, err := client.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for {
		result, err := api.CheckDeliveryFailures(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if result.Dependency == 1 && result.Permanent == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("delivery dispositions were not recorded")
		case <-time.After(25 * time.Millisecond):
		}
	}
	before = doctor.BuildReport(toDoctorOptions(opts))
	deliveries := checkByID(before, "durable_deliveries")
	if deliveries.Status != "error" || deliveries.Fix != "" || deliveries.DeliveryFailures == nil {
		t.Fatalf("delivery diagnosis: %+v", deliveries)
	}
	details := deliveries.DeliveryFailures.Details
	if len(details) != 2 || details[0].DeliveryID != event.ID ||
		details[0].Reason != protocol.ReasonInvalidExecution ||
		details[0].Attempts < 1 || details[0].ProjectID != input.ProjectID ||
		details[1].DeliveryID != rejected.ID || details[1].Reason != protocol.ReasonInvalidEventPayload {
		t.Fatalf("incorrect delivery diagnostics: %+v", details)
	}
	encodedReport, err := json.Marshal(before)
	if err != nil || strings.Contains(string(encodedReport), "PRIVATE-DELIVERY-PAYLOAD") {
		t.Fatalf("unsafe diagnostic output (%v)", err)
	}

	var out bytes.Buffer
	if err := fixDoctorReport(before, opts, strings.NewReader("2\nDELETE\n"), &out); err != nil {
		t.Fatalf("doctor repair: %v (%s)", err, out.String())
	}
	if !strings.Contains(out.String(), "repaired 1 execution bindings") {
		t.Fatalf("doctor did not report repair: %s", out.String())
	}
	if !strings.Contains(out.String(), "retired 1") {
		t.Fatalf("doctor did not retire the unresolved execution: %s", out.String())
	}
	nc, err := nats.Connect(eventCfg.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := js.ConsumerInfo("MNEMO_EVENTS", "mnemo-controller", nats.Context(ctx))
		if err != nil {
			t.Fatal(err)
		}
		if info.AckFloor.Stream >= 2 && info.NumAckPending == 0 && info.NumPending == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("retired execution event did not drain")
		case <-ticker.C:
		}
	}
	after := doctor.BuildReport(toDoctorOptions(opts))
	assertCheckStatus(t, after, "execution_bindings", "ok")
	history := checkByID(after, "durable_deliveries")
	if history.Status != "warning" || history.Fix != "" || history.DeliveryFailures == nil ||
		history.DeliveryFailures.Dependency != 0 || history.DeliveryFailures.Transient != 0 ||
		history.DeliveryFailures.Permanent != 1 {
		t.Fatalf("permanent history or pending delivery not preserved correctly: %+v", history)
	}
	sessionID, err := api.ResolveSession(ctx, "verify-binding", input)
	if err != nil || sessionID != resolved.SessionID {
		t.Fatalf("resolved session = %q, want %q (%v)", sessionID, resolved.SessionID, err)
	}
	foreignCount, err := api.SessionObservationCount(ctx, foreign2)
	if err != nil || foreignCount != 1 {
		t.Fatalf("foreign memory affected: %d (%v)", foreignCount, err)
	}
	out.Reset()
	if err := fixDoctorReport(after, opts, nil, &out); err != nil || !strings.Contains(out.String(), "no automatic delivery repair") {
		t.Fatalf("second repair: %v (%s)", err, out.String())
	}
}
