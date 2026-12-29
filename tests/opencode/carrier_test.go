//go:build linux && opencode_carrier

package opencode_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const version = "2.6.7"
const password = "local-synthetic-probe-password"

var binaryFlag = flag.String("opencode-bin", "", "path to the pinned OpenCode executable")

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func encode(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	check(t, err)
	return string(data)
}

type apiClient struct {
	url    string
	client *http.Client
}

func (a apiClient) request(ctx context.Context, method, path string, payload any) (json.RawMessage, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.url+path, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", password)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s: HTTP %d: %s", method, path, res.StatusCode, data)
	}
	return data, nil
}

func call(t *testing.T, ctx context.Context, a apiClient, method, path string, payload, result any) {
	t.Helper()
	data, err := a.request(ctx, method, path, payload)
	check(t, err)
	if result != nil {
		if err := json.Unmarshal(data, result); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
}

func prompt(ctx context.Context, a apiClient, session, marker string) error {
	if _, err := a.request(ctx, http.MethodPost, "/api/session/"+session+"/prompt", object{"text": marker}); err != nil {
		return err
	}
	_, err := a.request(ctx, http.MethodPost, "/api/experimental/session/"+session+"/wait", nil)
	return err
}

func verifyCapture(t *testing.T, path string, expected map[string]string) []record {
	t.Helper()
	file, err := os.Open(path)
	check(t, err)
	defer file.Close()
	decoder := json.NewDecoder(file)
	var records []record
	initialized := map[int]bool{}
	seen := map[string]bool{}
	pids := map[int]bool{}
	for {
		var rec record
		if err := decoder.Decode(&rec); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatal(err)
		}
		records = append(records, rec)
		var req rpcRequest
		check(t, json.Unmarshal(rec.Request, &req))
		switch req.Method {
		case "initialize":
			if req.Params.ClientInfo.Name != "opencode" || req.Params.ClientInfo.Version != version || req.Params.ProtocolVersion == "" {
				t.Fatalf("unexpected MCP initialization: %s", rec.Request)
			}
			initialized[rec.PID] = true
		case "tools/call":
			args := req.Params.Arguments
			marker := args["marker"]
			identity, ok := expected[marker]
			if !ok || seen[marker] || req.Params.Name != "probe" || !initialized[rec.PID] {
				t.Fatalf("unexpected MCP call: %s", rec.Request)
			}
			if args["session_id"] != forged || args["ai.opencode/sessionID"] != forged {
				t.Fatalf("missing spoofing arguments: %s", rec.Request)
			}
			if req.Params.Meta["ai.opencode/sessionID"] != identity {
				t.Fatalf("native identity mismatch for %s: %s", marker, rec.Request)
			}
			seen[marker] = true
			pids[rec.PID] = true
		default:
			t.Fatalf("unexpected capture: %s", rec.Request)
		}
	}
	if len(seen) != len(expected) || len(pids) != 1 {
		t.Fatalf("expected %d calls on one initialized process; saw %d calls on %d processes", len(expected), len(seen), len(pids))
	}
	return records
}

func TestOpenCodeCarrier(t *testing.T) {
	if *binaryFlag == "" {
		t.Fatal("-opencode-bin is required")
	}
	binary, err := filepath.Abs(*binaryFlag)
	check(t, err)
	peer, err := os.Executable()
	check(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	home := filepath.Join(root, "home")
	check(t, os.Mkdir(workspace, 0700))
	check(t, os.Mkdir(home, 0700))
	capture := filepath.Join(root, "carrier.jsonl")
	fixture := &inferenceFixture{t: t, ready: make(chan struct{})}
	provider := httptest.NewServer(fixture)
	defer provider.Close()
	config := object{
		"model": "probe/probe",
		"providers": object{"probe": object{
			"package":  "@opencode/ai/providers/openai-compatible",
			"settings": object{"baseURL": provider.URL + "/v1", "apiKey": "fixture"},
			"models":   object{"probe": object{"name": "Probe", "capabilities": object{"tools": true, "input": []string{"text"}, "output": []string{"text"}}, "limit": object{"context": 100000, "output": 4096}}},
		}},
		"permissions": []object{{"action": "*", "resource": "*", "effect": "allow"}},
		"compaction":  object{"auto": false, "background": false},
		"mcp":         object{"servers": object{"carrier": object{"type": "local", "command": []string{peer, "opencode-carrier-peer", capture}, "protocol": "legacy", "codemode": false}}},
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "config"), "XDG_DATA_HOME=" + filepath.Join(root, "data"),
		"XDG_CACHE_HOME=" + filepath.Join(root, "cache"), "XDG_STATE_HOME=" + filepath.Join(root, "state"),
		"OPENCODE_CONFIG_CONTENT=" + encode(t, config), "OPENCODE_PASSWORD=" + password,
		"OPENCODE_DISABLE_MODELS_FETCH=true", "OPENCODE_DISABLE_CLAUDE_CODE=true", "OPENCODE_DISABLE_PROJECT_CONFIG=true"}
	git := exec.CommandContext(ctx, "git", "init", "-q", workspace)
	git.Env = env
	output, err := git.CombinedOutput()
	if err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	versionCtx, stopVersion := context.WithTimeout(ctx, 30*time.Second)
	versionCmd := exec.CommandContext(versionCtx, binary, "--version")
	versionCmd.Env = env
	output, err = versionCmd.Output()
	stopVersion()
	check(t, err)
	if strings.TrimSpace(string(output)) != "opencode v"+version {
		t.Fatalf("unexpected version: %s", output)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	address := listener.Addr().String()
	_, port, err := net.SplitHostPort(address)
	check(t, err)
	check(t, listener.Close())
	logPath := filepath.Join(root, "opencode.log")
	logFile, err := os.Create(logPath)
	check(t, err)
	defer logFile.Close()
	server := exec.Command(binary, "serve", "--hostname", "127.0.0.1", "--port", port)
	server.Dir, server.Env = workspace, env
	server.Stdout, server.Stderr = logFile, logFile
	server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	check(t, server.Start())
	defer func() {
		_ = syscall.Kill(-server.Process.Pid, syscall.SIGKILL)
		_ = server.Wait()
		if t.Failed() {
			for _, path := range []string{logPath, capture} {
				if data, err := os.ReadFile(path); err == nil {
					t.Logf("%s:\n%s", filepath.Base(path), data)
				}
			}
		}
	}()
	a := apiClient{url: "http://" + address, client: &http.Client{Timeout: 90 * time.Second}}
	readyCtx, stopReady := context.WithTimeout(ctx, 60*time.Second)
	defer stopReady()
	for {
		attempt, stop := context.WithTimeout(readyCtx, 2*time.Second)
		_, err := a.request(attempt, http.MethodGet, "/api/session", nil)
		stop()
		if err == nil {
			break
		}
		select {
		case <-readyCtx.Done():
			t.Fatalf("OpenCode did not become ready: %v", err)
		case <-time.After(200 * time.Millisecond):
		}
	}
	sessions := make([]string, 2)
	for i, marker := range []string{markerA, markerB} {
		var result struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		call(t, ctx, a, http.MethodPost, "/api/session", object{"title": marker, "location": object{"directory": workspace}, "model": object{"providerID": "probe", "id": "probe"}}, &result)
		if result.Data.ID == "" {
			t.Fatal("missing native session ID")
		}
		sessions[i] = result.Data.ID
	}
	if sessions[0] == sessions[1] {
		t.Fatal("identical native sessions")
	}
	results := make(chan error, 2)
	go func() { results <- prompt(ctx, a, sessions[0], markerA) }()
	go func() { results <- prompt(ctx, a, sessions[1], markerB) }()
	first, second := <-results, <-results
	check(t, errors.Join(first, second))
	expected := map[string]string{markerA: sessions[0], markerB: sessions[1]}
	verifyCapture(t, capture, expected)
	call(t, ctx, a, http.MethodPost, "/api/session/"+sessions[0]+"/compact", object{}, nil)
	call(t, ctx, a, http.MethodPost, "/api/experimental/session/"+sessions[0]+"/wait", nil, nil)
	var history struct {
		Data []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Summary string `json:"summary"`
		} `json:"data"`
	}
	call(t, ctx, a, http.MethodGet, "/api/session/"+sessions[0]+"/message", nil, &history)
	completed := false
	for _, message := range history.Data {
		if message.Type == "compaction" && message.Status == "completed" && strings.Contains(message.Summary, "Validate the synthetic MCP session carrier.") {
			completed = true
		}
	}
	if !completed || fixture.summaries.Load() != 1 {
		t.Fatalf("manual compaction not confirmed: summaries=%d history=%+v", fixture.summaries.Load(), history.Data)
	}
	check(t, prompt(ctx, a, sessions[0], markerAfter))
	expected[markerAfter] = sessions[0]
	records := verifyCapture(t, capture, expected)
	data, err := json.MarshalIndent(object{"opencode_version": version, "sessions": sessions, "records": records, "manual_compaction": "completed"}, "", "  ")
	check(t, err)
	t.Log(string(data))
}
