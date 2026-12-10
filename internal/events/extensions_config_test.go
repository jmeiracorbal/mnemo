package events_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestLoadConfigReadsNativeExtensionFields(t *testing.T) {
	root:=t.TempDir()
	path:=filepath.Join(root,"config.toml")
	raw:=`[events]
port = 4222
[[extensions.inventory]]
version = 1
[extensions.inventory.fields.owner]
kind = "reference"
required = true
indexed = true
[extensions.inventory.fields.status]
kind = "string"
indexed = true
`
	if err:=os.WriteFile(path,[]byte(raw),0600);err!=nil { t.Fatal(err) }
	cfg,err:=events.LoadConfig(root)
	if err!=nil { t.Fatal(err) }
	if len(cfg.Extensions)!=1 || cfg.Extensions[0].Namespace!="inventory" ||
		cfg.Extensions[0].Version!=1 ||
		cfg.Extensions[0].Fields["owner"]!=(protocol.ExtensionField{Kind:protocol.FieldReference,Required:true,Indexed:true}) ||
		cfg.Extensions[0].Fields["status"]!=(protocol.ExtensionField{Kind:protocol.FieldString,Indexed:true}) {
		t.Fatalf("invalid extension configuration: %+v",cfg.Extensions)
	}
	if _,err:=events.EnsureConfig(root);err!=nil { t.Fatal(err) }
	data,err:=os.ReadFile(path)
	if err!=nil||string(data)!=raw { t.Fatalf("existing configuration rewritten: %s %v",data,err) }
}

func TestLoadConfigRejectsInvalidExtensionDefinitions(t *testing.T) {
	for _,test:=range []string{
		"[extensions.inventory]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\n",
		"[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\n[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\n",
		"[[extensions.inventory]]\nversion = 0\n[extensions.inventory.fields.status]\nkind = \"string\"\n",
		"[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"unsupported\"\n",
		"[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\nindxed = true\n",
		"[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\nunique = true\n",
	}{
		root:=t.TempDir()
		if err:=os.WriteFile(filepath.Join(root,"config.toml"),[]byte("[events]\nport = 4222\n"+test),0600);err!=nil { t.Fatal(err) }
		if _,err:=events.LoadConfig(root);err==nil { t.Fatalf("invalid extension accepted: %s",test) }
	}
}

func TestLoadConfigOrdersExtensionVersions(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	raw := `[events]
port = 4222
[[extensions.inventory]]
version = 2
[extensions.inventory.fields.status]
kind = "string"
[[extensions.audit]]
version = 1
[extensions.audit.fields.status]
kind = "string"
[[extensions.inventory]]
version = 1
[extensions.inventory.fields.status]
kind = "string"
`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := events.LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Extensions) != 3 || cfg.Extensions[0].Namespace != "audit" ||
		cfg.Extensions[1].Namespace != "inventory" || cfg.Extensions[1].Version != 1 ||
		cfg.Extensions[2].Namespace != "inventory" || cfg.Extensions[2].Version != 2 {
		t.Fatalf("unexpected schema order: %+v", cfg.Extensions)
	}
}
