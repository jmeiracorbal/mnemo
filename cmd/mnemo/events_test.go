package main

import "testing"

func TestEventFlagsPreserveExplicitProjectAndDirectory(t *testing.T) {
	values, err := eventFlagValues([]string{"--project", " project ", "--directory", "/workspace "})
	if err != nil {
		t.Fatal(err)
	}
	if values["project"] != " project " || values["directory"] != "/workspace " {
		t.Fatalf("explicit arguments changed: %+v", values)
	}
	if _, err := eventFlagValues([]string{"--project", "", "--project", "other"}); err == nil {
		t.Fatal("duplicate empty project accepted")
	}
}
