package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestConfiguredExtensionsRequireControllerRestart(t *testing.T) {
	root:=t.TempDir()
	memory,err:=store.New(store.FallbackConfig(root))
	if err!=nil { t.Fatal(err) }
	defer func() {
		if err := memory.Close(); err != nil { t.Errorf("close store: %v", err) }
	}()
	port:=freePort(t)
	path:=filepath.Join(root,"config.toml")
	writeConfig:=func(definition string){
		t.Helper()
		if err:=os.WriteFile(path,[]byte(fmt.Sprintf("[events]\nport = %d\n%s",port,definition)),0600);err!=nil { t.Fatal(err) }
	}
	load:=func()events.Config{
		t.Helper()
		cfg,err:=events.LoadConfig(root)
		if err!=nil { t.Fatal(err) }
		return cfg
	}
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	writeConfig("")
	api,stop:=startProtocolController(t,root,memory,load())
	writeConfig(inventoryExtensionConfig)
	schemas,err:=api.ListExtensionSchemas(ctx)
	if err!=nil||len(schemas)!=0 { t.Fatalf("config reloaded without restart: %+v %v",schemas,err) }
	input:=protocol.ObservationCreateInput{ProjectID:"stock",Type:"asset",Title:"Device",Content:"Equipment",
		Extensions:protocol.Extensions{"inventory":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage(`"ABC"`)}}}}
	_,err=api.Create(ctx,"before-restart",input)
	extensionCode(t,err,protocol.CodeInvalidRequest)
	stop()
	api,stop=startProtocolController(t,root,memory,load())
	ref,err:=api.Create(ctx,"after-restart",input)
	if err!=nil { t.Fatal(err) }
	schemas,err=api.ListExtensionSchemas(ctx)
	if err!=nil||len(schemas)!=2 { t.Fatalf("startup did not register schemas: %+v %v",schemas,err) }
	stop()
	// Evolve a namespace while retaining the historical version.
	inventoryV1, _, _ := strings.Cut(inventoryExtensionConfig, "[[extensions.audit]]")
	inventoryV2 := strings.Replace(inventoryV1, "version = 1", "version = 2", 1) +
		"\n[extensions.inventory.fields.location]\nkind = \"string\"\nindexed = true\n"
	v2 := inventoryExtensionConfig + "\n" + inventoryV2
	writeConfig(v2)
	api,stop=startProtocolController(t,root,memory,load())
	schemas,err=api.ListExtensionSchemas(ctx)
	if err!=nil||len(schemas)!=3 { t.Fatalf("schema version not retained: %+v %v",schemas,err) }
	obs,err:=api.Get(ctx,ref)
	if err!=nil||obs.Extensions["inventory"].Version!=1 { t.Fatalf("old memory changed: %+v %v",obs,err) }
	stop()
	// Add a valid namespace and redefine an already registered version.
	// The complete startup transaction must fail, including the new namespace.
	writeConfig("[[extensions.assets]]\nversion = 1\n[extensions.assets.fields.name]\nkind = \"string\"\n"+
		strings.Replace(v2,"kind = \"string\"","kind = \"integer\"",1))
	if controller,err:=events.NewController(load(),memory);err==nil {
		controller.Close()
		t.Fatal("incompatible definition allowed controller startup")
	}
	writeConfig(v2)
	api,stop=startProtocolController(t,root,memory,load())
	schemas,err=api.ListExtensionSchemas(ctx)
	if err!=nil||len(schemas)!=3 { t.Fatalf("failed startup partially registered schemas: %+v %v",schemas,err) }
	stop()
}

func TestExtensionSchemaChainValidationAndAtomicInstall(t *testing.T) {
	memory, err := store.New(store.FallbackConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := memory.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	v1 := protocol.ExtensionSchema{
		Namespace: "inventory", Version: 1,
		Fields: map[string]protocol.ExtensionField{"serial": {Kind: protocol.FieldString, Indexed: true}},
	}
	v2 := protocol.ExtensionSchema{
		Namespace: "inventory", Version: 2,
		Fields: map[string]protocol.ExtensionField{
			"serial": {Kind: protocol.FieldString, Indexed: true},
			"location": {Kind: protocol.FieldString, Indexed: true},
		},
	}
	gap := v2
	gap.Version = 3
	incompatible := v2
	incompatible.Fields = map[string]protocol.ExtensionField{"serial": {Kind: protocol.FieldInteger, Indexed: true}}
	for _, candidate := range [][]protocol.ExtensionSchema{
		{v1, gap}, {v1, incompatible}, {v1, v1},
	} {
		if err := memory.ValidateExtensionSchemas(ctx, candidate); err == nil {
			t.Fatalf("preflight accepted invalid chain: %+v", candidate)
		}
		if err := memory.InstallExtensionSchemas(ctx, candidate); err == nil {
			t.Fatalf("installation accepted invalid chain: %+v", candidate)
		}
	}
	// A changed v1 proves that the failed chains did not partially install v1.
	v1.Fields = map[string]protocol.ExtensionField{"serial": {Kind: protocol.FieldInteger, Indexed: true}}
	v2.Fields = map[string]protocol.ExtensionField{
		"serial": {Kind: protocol.FieldInteger, Indexed: true},
		"location": {Kind: protocol.FieldString, Indexed: true},
	}
	chain := []protocol.ExtensionSchema{v2, v1}
	for i := 0; i < 2; i++ {
		if err := memory.ValidateExtensionSchemas(ctx, chain); err != nil {
			t.Fatal(err)
		}
		if err := memory.InstallExtensionSchemas(ctx, chain); err != nil {
			t.Fatal(err)
		}
	}
	changed := v1
	changed.Fields = map[string]protocol.ExtensionField{"serial": {Kind: protocol.FieldBoolean, Indexed: true}}
	if err := memory.ValidateExtensionSchemas(ctx, []protocol.ExtensionSchema{changed}); err == nil {
		t.Fatal("preflight accepted mutation of a registered definition")
	}
	if err := memory.InstallExtensionSchemas(ctx, []protocol.ExtensionSchema{changed}); err == nil {
		t.Fatal("installation accepted mutation of a registered definition")
	}
}
