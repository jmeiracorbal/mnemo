package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
	goevents "github.com/jmeiracorbal/go-events"
	goeventsnats "github.com/jmeiracorbal/go-events/adapters/nats"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func lifecycleTestPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { t.Fatal(err) }
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil { t.Fatal(err) }
	return port
}

func TestControllerLifecycleRestartsAndRetainsDurableMemory(t *testing.T) {
	root := t.TempDir()
	port := lifecycleTestPort(t)
	path := filepath.Join(root, "config.toml")
	write := func(port int, extra string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(fmt.Sprintf("[events]\nport = %d\n%s", port, extra)), 0600); err != nil { t.Fatal(err) }
	}
	const schema = "[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\nindexed = true\n" +
		"[[extensions.inventory]]\nversion = 2\n[extensions.inventory.fields.status]\nkind = \"string\"\nindexed = true\n"
	write(port, "")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	done := make(chan error, 1)
	controllerConfig := testStoreConfig(t, root)
	go func() { done <- runControllerLifecycle(ctx, controllerConfig) }()
	defer func() {
		cancel()
		select {
		case err := <-done: if err != nil { t.Errorf("controller lifecycle: %v", err) }
		case <-time.After(10*time.Second): t.Error("controller did not stop")
		}
	}()
	first, err := waitControllerGeneration(ctx, root, "")
	if err != nil { t.Fatal(err) }
	api, err := client.New(root)
	if err != nil { t.Fatal(err) }
	input := protocol.ObservationCreateInput{ProjectID: "lifecycle", Type: "decision", Title: "Persisted", Content: "Retain the same observation across controller generations"}
	ref, err := api.Create(ctx, "lifecycle-write", input)
	if err != nil { t.Fatal(err) }

	write(port, "# formatting only\n")
	time.Sleep(3 * configurationPollInterval)
	state, err := events.ReadControllerState(root)
	if err != nil || state.Generation != first.Generation { t.Fatalf("formatting restarted controller: %+v %v", state, err) }

	write(port, "[[extensions.inventory]]\nversion = 0\n")
	waitInvalid := func(generation string) {
		t.Helper()
		for {
			state, err := events.ReadControllerState(root)
			if err != nil { t.Fatal(err) }
			if state.Configuration == events.ConfigurationInvalid {
				if state.Generation != generation { t.Fatal("invalid configuration restarted controller") }
				return
			}
			select {
			case <-ctx.Done(): t.Fatal("invalid configuration was not reported")
			case <-time.After(50*time.Millisecond):
			}
		}
	}
	waitInvalid(first.Generation)
	if _, err := api.Get(ctx, ref); err != nil { t.Fatalf("invalid TOML interrupted active client: %v", err) }

	newPort := lifecycleTestPort(t)
	for newPort == port { newPort = lifecycleTestPort(t) }
	write(newPort, schema)
	second, err := waitControllerGeneration(ctx, root, first.Generation)
	if err != nil { t.Fatal(err) }
	if second.Port != newPort || second.AppliedFingerprint == first.AppliedFingerprint { t.Fatalf("configuration not applied: %+v", second) }
	schemas, err := api.ListExtensionSchemas(ctx)
	if err != nil || len(schemas) != 2 || schemas[0].Namespace != "inventory" || schemas[0].Version != 1 || schemas[1].Version != 2 { t.Fatalf("extension registry: %+v %v", schemas, err) }
	retry, err := api.Create(ctx, "lifecycle-write", input)
	if err != nil || retry != ref { t.Fatalf("request identity was not retained: %v %v", retry, err) }

	write(newPort, "[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"integer\"\nindexed = true\n")
	waitInvalid(second.Generation)
	if err := events.RequestLifecycle(ctx, root, second, events.ActionRestart); err == nil { t.Fatal("manual restart accepted incompatible schema") }
	if _, err := api.Get(ctx, ref); err != nil { t.Fatal(err) }

	write(newPort, schema+"[[extensions.inventory]]\nversion = 4\n[extensions.inventory.fields.status]\nkind = \"string\"\nindexed = true\n")
	waitInvalid(second.Generation)
	if _, err := api.Get(ctx, ref); err != nil { t.Fatal(err) }

	write(newPort, schema)
	if err := events.RequestLifecycle(ctx, root, second, events.ActionRestart); err != nil { t.Fatal(err) }
	third, err := waitControllerGeneration(ctx, root, second.Generation)
	if err != nil { t.Fatal(err) }
	if third.AppliedFingerprint != second.AppliedFingerprint { t.Fatal("manual restart changed active configuration") }
	if _, err := api.Get(ctx, ref); err != nil { t.Fatal(err) }
	if err := events.CheckUpgradeReady(ctx, third.ConnectionConfig(root)); err != nil { t.Fatalf("durable consumers did not recover: %v", err) }
}

func TestControllerGenerationRecoversUnacknowledgedDurableWork(t *testing.T) {
	root := t.TempDir()
	port := lifecycleTestPort(t)
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n", port)), 0600); err != nil { t.Fatal(err) }
	cfg, err := events.LoadConfig(root)
	if err != nil { t.Fatal(err) }
	memory, err := store.New(testStoreConfig(t, root))
	if err != nil { t.Fatal(err) }
	seed, err := events.NewController(cfg, memory)
	if err != nil { _ = memory.Close(); t.Fatal(err) }
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	first := seed.State()
	input := protocol.ObservationCreateInput{ProjectID:"recovery", Type:"note", Title:"Pending", Content:"Persisted before the next generation"}
	request, err := protocol.NewRequest(protocol.OperationObservationCreate, "pending-write", input)
	if err != nil { seed.Close(); _ = memory.Close(); t.Fatal(err) }
	command, err := events.NewCommand(request)
	if err != nil { seed.Close(); _ = memory.Close(); t.Fatal(err) }
	encoded, err := json.Marshal(command)
	if err != nil { seed.Close(); _ = memory.Close(); t.Fatal(err) }
	bus, err := goeventsnats.New(ctx, goeventsnats.Config{URL:cfg.URL(), Stream:"MNEMO_COMMANDS"})
	if err != nil { seed.Close(); _ = memory.Close(); t.Fatal(err) }
	err = bus.Publish(ctx, goevents.Event{ID:command.ID, Topic:"mnemo.commands", Data:encoded})
	closeErr := bus.Close()
	if err != nil || closeErr != nil { seed.Close(); _ = memory.Close(); t.Fatalf("persist command: %v %v", err, closeErr) }
	event, err := protocol.NewEvent(protocol.EventHealthProbe, "recovery", "pending-event", struct{}{})
	if err != nil { seed.Close(); _ = memory.Close(); t.Fatal(err) }
	if err := events.Publish(ctx, cfg, event); err != nil { seed.Close(); _ = memory.Close(); t.Fatal(err) }
	seed.Close()
	if err := memory.Close(); err != nil { t.Fatal(err) }

	done := make(chan error, 1)
	controllerConfig := testStoreConfig(t, root)
	go func() { done <- runControllerLifecycle(ctx, controllerConfig) }()
	defer func() {
		cancel()
		select {
		case err := <-done: if err != nil { t.Errorf("controller lifecycle: %v", err) }
		case <-time.After(10*time.Second): t.Error("controller did not stop")
		}
	}()
	recovered, err := waitControllerGeneration(ctx, root, first.Generation)
	if err != nil { t.Fatal(err) }
	if err := events.CheckUpgradeReady(ctx, recovered.ConnectionConfig(root)); err != nil { t.Fatal(err) }
	api, err := client.New(root)
	if err != nil { t.Fatal(err) }
	matches, err := api.Search(ctx, protocol.ObservationSearchInput{ProjectID:"recovery", Query:"Persisted before the next generation"})
	if err != nil || len(matches) != 1 { t.Fatalf("pending command not recovered exactly once: %+v %v", matches, err) }
	ref, err := api.Create(ctx, "pending-write", input)
	if err != nil || ref != matches[0].Observation.Ref { t.Fatalf("durable request identity lost: %v %v", ref, err) }
}

func testStoreConfig(t testing.TB, dataDir string) store.Config {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = dataDir
	return cfg
}
