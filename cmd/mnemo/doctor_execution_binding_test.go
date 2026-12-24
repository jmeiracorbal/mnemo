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
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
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
	raw, err := seed.ApplyCommand("seed-delivery", payload)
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
	foreign, err := seed.ResolveMCPInstanceSession("foreign-project", home, "foreign-instance", os.Getpid())
	if err != nil {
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
	if check.Status != "error" || check.Details["repairable"] != "1" || check.Fix == "" {
		t.Fatalf("diagnosis: %+v", check)
	}
	var out bytes.Buffer
	if err := fixDoctorReport(before, opts, &out); err != nil {
		t.Fatalf("doctor repair: %v (%s)", err, out.String())
	}
	if !strings.Contains(out.String(), "repaired 1 execution bindings") {
		t.Fatalf("doctor did not report repair: %s", out.String())
	}
	after := doctor.BuildReport(toDoctorOptions(opts))
	assertCheckStatus(t, after, "execution_bindings", "ok")
	api, err := client.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := api.ResolveSession(ctx, "verify-binding", input)
	if err != nil || sessionID != resolved.SessionID {
		t.Fatalf("resolved session = %q, want %q (%v)", sessionID, resolved.SessionID, err)
	}
	out.Reset()
	if err := fixDoctorReport(after, opts, &out); err != nil || !strings.Contains(out.String(), "nothing to repair") {
		t.Fatalf("second repair: %v (%s)", err, out.String())
	}
}
