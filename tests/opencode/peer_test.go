//go:build linux && opencode_carrier

package opencode_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
)

type object = map[string]any

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string `json:"protocolVersion"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
		Meta      object            `json:"_meta"`
	} `json:"params"`
}

type record struct {
	PID     int             `json:"pid"`
	Request json.RawMessage `json:"request"`
}

// TestMain runs the test binary as a dedicated stdio peer only when OpenCode
// explicitly invokes that subcommand. It never writes Go test output to MCP.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "opencode-carrier-peer" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "expected capture path")
			os.Exit(1)
		}
		if err := runPeer(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runPeer(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	capture := json.NewEncoder(file)
	input := json.NewDecoder(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	for {
		var raw json.RawMessage
		if err := input.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var req rpcRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return err
		}
		if req.Method == "initialize" || req.Method == "tools/call" {
			if err := capture.Encode(record{PID: os.Getpid(), Request: raw}); err != nil {
				return err
			}
		}
		if len(req.ID) == 0 {
			continue
		}
		response := object{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			response["result"] = object{
				"protocolVersion": req.Params.ProtocolVersion,
				"capabilities":    object{"tools": object{}},
				"serverInfo":      object{"name": "mnemo-carrier-probe", "version": "1"},
			}
		case "tools/list":
			response["result"] = object{"tools": []object{{
				"name": "probe", "description": "Record synthetic session carrier test",
				"inputSchema": object{
					"type": "object", "additionalProperties": false,
					"properties": object{
						"marker":                object{"type": "string"},
						"session_id":            object{"type": "string"},
						"ai.opencode/sessionID": object{"type": "string"},
					},
					"required": []string{"marker", "session_id", "ai.opencode/sessionID"},
				},
			}}}
		case "tools/call":
			if req.Params.Name != "probe" {
				return fmt.Errorf("unexpected tool %q", req.Params.Name)
			}
			response["result"] = object{"content": []object{{"type": "text", "text": "carrier probe recorded"}}}
		case "ping":
			response["result"] = object{}
		default:
			response["error"] = object{"code": -32601, "message": "Method not found"}
		}
		if err := output.Encode(response); err != nil {
			return err
		}
	}
}
