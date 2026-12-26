package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	"github.com/jmeiracorbal/mnemo/v2/internal/doctor"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
)

func TestParseDoctorArgs(t *testing.T) {
	opts, err := parseDoctorArgs([]string{"--json", "--agent=codex", "--path=/repo", "--home=/home/test", "--data-dir=/data"})
	if err != nil {
		t.Fatalf("parse doctor args: %v", err)
	}
	if !opts.JSON || opts.Agent != "codex" || opts.Path != "/repo" || opts.Home != "/home/test" || opts.DataDir != "/data" {
		t.Fatalf("unexpected options: %+v", opts)
	}
}

func TestParseDoctorArgsRejectsUnknown(t *testing.T) {
	if _, err := parseDoctorArgs([]string{"--bogus"}); err == nil {
		t.Fatal("expected unknown argument error")
	}
}

func TestBuildDoctorReportChecksCodexGlobalInstall(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	dataDir := t.TempDir()

	if err := projectmarker.EnsureMarkerWithID(project, "project-123"); err != nil {
		t.Fatalf("marker: %v", err)
	}
	if _, err := agentinit.Refresh(home, "/bin/mnemo", "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}
	appendCodexHookTrustForStatus(t, home)

	report := doctor.BuildReport(doctor.Options{Agent: "codex", Path: project, Home: home, DataDir: dataDir})

	assertCheckStatus(t, report, "project_marker", "ok")
	assertCheckStatus(t, report, "global_instructions.codex", "ok")
	assertCheckStatus(t, report, "mcp_config.codex", "ok")
	assertCheckStatus(t, report, "runtime_files.codex", "ok")
}

func TestBuildDoctorReportWarnsWhenProjectMarkerMissing(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	report := doctor.BuildReport(doctor.Options{Agent: "codex", Path: project, Home: home, DataDir: t.TempDir()})
	assertCheckStatus(t, report, "project_marker", "warning")
}

func TestBuildDoctorReportWarnsOnCompetingMemory(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	if err := projectmarker.EnsureMarkerWithID(project, "project-123"); err != nil {
		t.Fatalf("marker: %v", err)
	}
	writeFile(t, filepath.Join(project, "MEMORY.md"), "# native memory\n")

	report := doctor.BuildReport(doctor.Options{Agent: "codex", Path: project, Home: home, DataDir: t.TempDir()})
	assertCheckStatus(t, report, "competing_memory", "warning")
}

func assertCheckStatus(t *testing.T, report doctor.Report, id, want string) {
	t.Helper()
	for _, check := range report.Checks {
		if check.ID == id {
			if check.Status != want {
				t.Fatalf("check %s status = %q, want %q (message: %s)", id, check.Status, want, check.Message)
			}
			return
		}
	}
	t.Fatalf("check %s not found in %+v", id, report.Checks)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
}
