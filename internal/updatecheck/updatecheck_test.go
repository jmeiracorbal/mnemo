package updatecheck

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		candidate string
		current   string
		want      bool
	}{
		{"v0.34.0", "v0.33.2", true},
		{"0.33.3", "0.33.2", true},
		{"0.33.2", "0.33.2", false},
		{"0.32.9", "0.33.2", false},
		{"v1.0.0-alpha.2", "v1.0.0-alpha.1", true},
		{"v1.0.0-alpha.1", "v1.0.0-alpha.2", false},
		{"v1.0.0", "v1.0.0-alpha.2", true},
		{"v1.0.0-alpha.2", "v1.0.0", false},
		{"dev", "0.33.2", false},
	}
	for _, tc := range cases {
		if got := IsNewer(tc.candidate, tc.current); got != tc.want {
			t.Fatalf("IsNewer(%q, %q) = %v, want %v", tc.candidate, tc.current, got, tc.want)
		}
	}
}

func TestCheckFetchesAndCachesLatestRelease(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v0.34.0","html_url":"https://example.test/release"}`)),
		}, nil
	})}
	now := time.Date(2026, 8, 29, 10, 0, 0, 0, time.UTC)
	home := t.TempDir()
	result, err := Check(context.Background(), Options{CurrentVersion: "v0.33.2", HomeDir: home, Endpoint: "https://example.test/latest", Client: client, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("check update: %v", err)
	}
	if !result.UpdateAvailable || result.LatestVersion != "0.34.0" || calls != 1 {
		t.Fatalf("unexpected result=%+v calls=%d", result, calls)
	}
	result, err = Check(context.Background(), Options{CurrentVersion: "v0.33.2", HomeDir: home, Endpoint: "https://example.test/latest", Client: client, Now: func() time.Time { return now.Add(time.Hour) }})
	if err != nil {
		t.Fatalf("cached check update: %v", err)
	}
	if !result.UpdateAvailable || calls != 1 {
		t.Fatalf("expected cached result without another call, result=%+v calls=%d", result, calls)
	}
	if _, err := os.Stat(filepath.Join(home, ".mnemo", "update-check.json")); err != nil {
		t.Fatalf("cache file missing: %v", err)
	}
}

func TestCheckSkipsDevVersion(t *testing.T) {
	result, err := Check(context.Background(), Options{CurrentVersion: "dev", HomeDir: t.TempDir()})
	if err != nil {
		t.Fatalf("dev check: %v", err)
	}
	if result.Checked || result.UpdateAvailable {
		t.Fatalf("dev version should not check: %+v", result)
	}
}

func TestShouldCheckSkipsMachineAndAgentPaths(t *testing.T) {
	fakeTTY := os.Stderr
	getenv := func(key string) string { return "" }
	if ShouldCheck("dev", []string{"save"}, fakeTTY, getenv) {
		t.Fatal("dev should skip")
	}
	if ShouldCheck("0.33.2", []string{"mcp"}, fakeTTY, getenv) {
		t.Fatal("mcp should skip")
	}
	if ShouldCheck("0.33.2", []string{"doctor", "--json"}, fakeTTY, getenv) {
		t.Fatal("json output should skip")
	}
	if ShouldCheck("0.33.2", []string{"update"}, fakeTTY, getenv) {
		t.Fatal("update command handles its own checks")
	}
	agentEnv := func(key string) string {
		if key == "MNEMO_SOURCE" {
			return "hook"
		}
		return ""
	}
	if ShouldCheck("0.33.2", []string{"save"}, fakeTTY, agentEnv) {
		t.Fatal("hook source should skip")
	}
}

func TestProjectIDCommandSkipsUpdateCheck(t *testing.T) {
	if !commandSkipsUpdateCheck([]string{"projects", "id", "/workspace"}) {
		t.Fatal("project identity lookup must not trigger an update check")
	}
}

func TestCommandSkipsUpdateCheckForHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}, {"save", "--help"}} {
		if !commandSkipsUpdateCheck(args) {
			t.Fatalf("expected update check to skip %v", args)
		}
	}
}

func TestCheckPrereleasePicksNewestFromList(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		body := `[{"tag_name":"v1.0.0-alpha.1","html_url":"https://example.test/alpha1"},{"tag_name":"v0.39.0","html_url":"https://example.test/stable"},{"tag_name":"v1.0.0-alpha.2","html_url":"https://example.test/alpha2"}]`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}
	now := time.Date(2026, 9, 17, 10, 0, 0, 0, time.UTC)
	result, err := Check(context.Background(), Options{
		CurrentVersion: "v1.0.0-alpha.1",
		HomeDir:        t.TempDir(),
		Endpoint:       "https://example.test/releases",
		Client:         client,
		Now:            func() time.Time { return now },
		Prerelease:     true,
	})
	if err != nil {
		t.Fatalf("check update: %v", err)
	}
	if !result.UpdateAvailable || result.LatestVersion != "1.0.0-alpha.2" || result.URL != "https://example.test/alpha2" {
		t.Fatalf("expected alpha.2 update available, got: %+v", result)
	}
}

func TestCheckPrereleaseCachesWithSeparateFile(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		body := `[{"tag_name":"v1.0.0-alpha.1","html_url":"https://example.test/alpha"}]`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})}
	now := time.Date(2026, 9, 17, 10, 0, 0, 0, time.UTC)
	home := t.TempDir()
	_, err := Check(context.Background(), Options{
		CurrentVersion: "v0.39.0",
		HomeDir:        home,
		Endpoint:       "https://example.test/releases",
		Client:         client,
		Now:            func() time.Time { return now },
		Prerelease:     true,
	})
	if err != nil {
		t.Fatalf("check update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".mnemo", "update-check-prerelease.json")); err != nil {
		t.Fatalf("prerelease cache file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".mnemo", "update-check.json")); err == nil {
		t.Fatal("stable cache file should not be written for prerelease check")
	}
}

func TestWriteNoticeSeparatesUpdateCommandFromAgentGuidance(t *testing.T) {
	var out bytes.Buffer
	WriteNotice(&out, "v0.33.1", Result{LatestVersion: "0.34.0", URL: "https://example.test/release"})
	text := out.String()
	if !strings.Contains(text, "run 'mnemo update'") {
		t.Fatalf("notice should point to first-class update command: %q", text)
	}
	if strings.Contains(text, "curl -sSfL") {
		t.Fatalf("notice should not delegate confirmation/install to a curl snippet: %q", text)
	}
}
