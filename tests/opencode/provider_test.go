//go:build linux && opencode_carrier

package opencode_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	markerA       = "mnemo-carrier-a"
	markerB       = "mnemo-carrier-b"
	markerAfter   = "mnemo-carrier-after-compaction"
	forged        = "model-supplied-not-a-native-session"
	summaryPrompt = "Return only the structured summary in the requested format."
	summaryText   = "## Objective\n- Validate the synthetic MCP session carrier.\n\n## Requirements\n- Preserve the native session identity.\n\n## Decisions\n- Use the synthetic test peer.\n\n## Work State\n### Completed\n- The first probe was recorded.\n### Active\n- Verify the carrier after compaction.\n### Blocked\n- (none)\n\n## Next Move\n1. Run the next probe.\n\n## Relevant Files\n- (none)\n\n## Important Context\n- This is a deterministic test fixture."
)

type inferenceRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

type inferenceFixture struct {
	t         *testing.T
	arrivals  atomic.Int32
	summaries atomic.Int32
	ready     chan struct{}
}

func messageText(raw json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", err
	}
	var result strings.Builder
	for _, part := range parts {
		if part.Type == "text" {
			result.WriteString(part.Text)
		}
	}
	return result.String(), nil
}

func (f *inferenceFixture) fail(w http.ResponseWriter, message string) {
	f.t.Error(message)
	http.Error(w, message, http.StatusBadRequest)
}

func (f *inferenceFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
		f.fail(w, "unexpected inference endpoint: "+r.Method+" "+r.URL.Path)
		return
	}
	var body inferenceRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.Stream {
		f.fail(w, "expected a streaming inference request")
		return
	}
	last, hasToolResult := "", false
	for _, message := range body.Messages {
		switch message.Role {
		case "user":
			var err error
			last, err = messageText(message.Content)
			if err != nil {
				f.fail(w, "invalid user content: "+err.Error())
				return
			}
			hasToolResult = false
		case "tool":
			hasToolResult = true
		}
	}
	delta := object{"role": "assistant", "content": "Synthetic probe response."}
	reason := "stop"
	hasProbe := false
	for _, tool := range body.Tools {
		if tool.Type == "function" && tool.Function.Name == "carrier_probe" {
			hasProbe = true
		}
	}
	if strings.Contains(last, summaryPrompt) {
		f.summaries.Add(1)
		delta["content"] = summaryText
	} else if hasProbe && !hasToolResult && (last == markerA || last == markerB || last == markerAfter) {
		if last == markerA || last == markerB {
			switch f.arrivals.Add(1) {
			case 1:
			case 2:
				close(f.ready)
			default:
				f.fail(w, "unexpected repeated concurrent probe")
				return
			}
			select {
			case <-f.ready:
			case <-r.Context().Done():
				f.fail(w, "concurrent inference request canceled")
				return
			case <-time.After(45 * time.Second):
				f.fail(w, "sessions did not run concurrently")
				return
			}
		}
		args, err := json.Marshal(object{"marker": last, "session_id": forged, "ai.opencode/sessionID": forged})
		if err != nil {
			f.fail(w, err.Error())
			return
		}
		delta = object{"role": "assistant", "tool_calls": []object{{
			"index": 0, "id": "call_" + strings.ReplaceAll(last, "-", "_"), "type": "function",
			"function": object{"name": "carrier_probe", "arguments": string(args)},
		}}}
		reason = "tool_calls"
	}
	chunk := func(delta object, finish any) object {
		return object{"id": "chatcmpl-probe", "object": "chat.completion.chunk", "created": 1, "model": body.Model,
			"choices": []object{{"index": 0, "delta": delta, "finish_reason": finish}}}
	}
	final := chunk(object{}, reason)
	final["usage"] = object{"prompt_tokens": 20, "completion_tokens": 10, "total_tokens": 30}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []object{chunk(delta, nil), final} {
		data, err := json.Marshal(event)
		if err != nil {
			f.t.Error(err)
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			f.t.Error(err)
			return
		}
	}
	if _, err := fmt.Fprint(w, "data: [DONE]\n\n"); err != nil {
		f.t.Error(err)
	}
}
