package events

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigurationFingerprintUsesNormalizedTOML(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	read := func(body string) Config {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil { t.Fatal(err) }
		cfg, err := LoadConfig(root)
		if err != nil { t.Fatal(err) }
		return cfg
	}
	first := read("[events]\nport = 4222\n[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\nindexed = true\n")
	second := read("# comment\n[events]\nport=4222\n[[extensions.inventory]]\nversion=1\n[extensions.inventory.fields.status]\nindexed=true\nkind=\"string\"\n")
	if first.Fingerprint() != second.Fingerprint() { t.Fatal("semantic fingerprint changed") }
	third := read("[events]\nport=4223\n[[extensions.inventory]]\nversion=1\n[extensions.inventory.fields.status]\nindexed=true\nkind=\"string\"\n")
	if third.Fingerprint() == first.Fingerprint() { t.Fatal("port change was not detected") }
	v1 := "[[extensions.inventory]]\nversion = 1\n[extensions.inventory.fields.status]\nkind = \"string\"\nindexed = true\n"
	v2 := "[[extensions.inventory]]\nversion = 2\n[extensions.inventory.fields.status]\nkind = \"string\"\nindexed = true\n"
	chain := read("[events]\nport = 4222\n" + v1 + v2)
	reordered := read("[events]\nport = 4222\n" + v2 + v1)
	if chain.Fingerprint() != reordered.Fingerprint() {
		t.Fatal("version ordering changed semantic fingerprint")
	}
	if chain.Fingerprint() == first.Fingerprint() {
		t.Fatal("new schema version did not change fingerprint")
	}
}
