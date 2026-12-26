package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/native"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// Exercise the real native dispatcher and controller, rather than only testing
// argument conversion. The Pi extension supplies these same arguments.
func TestNativeObservationContracts(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".mnemo")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	const project = "native-contract"
	writeFile(t, filepath.Join(workspace, ".mnemo"), `{"id":"native-contract"}`)
	const schema = `[[extensions.inventory]]
version = 1
[extensions.inventory.fields.quantity]
kind = "integer"
indexed = true
[[extensions.inventory]]
version = 2
[extensions.inventory.fields.quantity]
kind = "integer"
indexed = true
`
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(fmt.Sprintf("[events]\nport = %d\n%s", lifecycleTestPort(t), schema)), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runControllerLifecycle(ctx, store.FallbackConfig(root)) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil { t.Errorf("controller lifecycle: %v", err) }
		case <-time.After(10*time.Second):
			t.Error("controller did not stop")
		}
	}()
	if _, err := waitControllerGeneration(ctx, root, ""); err != nil { t.Fatal(err) }
	api, err := client.New(root)
	if err != nil { t.Fatal(err) }
	invoke := func(tool string, args map[string]any) (string, error) {
		return native.Invoke(ctx, api, project, workspace, "pi", "native-session", tool, args)
	}
	assertCode := func(err error, code protocol.ErrorCode, reason protocol.ConflictReason) {
		t.Helper()
		var typed *protocol.Error
		if !errors.As(err, &typed) || typed.Code != code || typed.Reason != reason {
			t.Fatalf("expected %s/%s, got %v", code, reason, err)
		}
	}
	content := " {\r\n \"quantity\": 10\r\n}\n "
	save := map[string]any{
		"title": " Snapshot ", "content": content, "type": "asset", "topic_key": "item/one",
		"mode": "strict", "write_mode": "exact", "content_format": "json", "request_id": "native-create",
		"tags": "original,local-only", "extensions": `{"inventory":{"version":1,"fields":{"quantity":9007199254740993}}}`,
	}
	result, err := invoke("mem_save", save)
	if err != nil { t.Fatal(err) }
	if replay, err := invoke("mem_save", save); err != nil || replay != result {
		t.Fatalf("native replay changed result: %q %v", replay, err)
	}
	save["request_id"] = "native-conflict"
	_, err = invoke("mem_save", save)
	assertCode(err, protocol.CodeConflict, protocol.ConflictIdentityExists)
	save["request_id"], save["topic_key"], save["extensions"] = "native-second", "item/two", `{"inventory":{"version":2,"fields":{"quantity":9007199254740994}}}`
	if _, err := invoke("mem_save", save); err != nil { t.Fatal(err) }
	rawContext, err := invoke("mem_context", map[string]any{"project": project, "limit": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	var contextText string
	if err := json.Unmarshal([]byte(rawContext), &contextText); err != nil || strings.Count(contextText, "- [asset] **") != 1 {
		t.Fatalf("native context did not honor limit: %s (%v)", rawContext, err)
	}
	if _, err := invoke("mem_context", map[string]any{"project": project, "limit": 1.5}); err == nil {
		t.Fatal("native context accepted a fractional limit")
	}
	foreign, err := api.Create(ctx, "native-foreign", protocol.ObservationCreateInput{
		ProjectID: "foreign-project", Type: "manual", Title: "Foreign memory", Content: "Unchanged",
		Tags: []string{"original", "foreign-only"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Run the actual CLI entry point against the real controller using Pi's
	// serialized wire shape: validated project/directory flags, JSON payload
	// without those two fields. No session is needed for these reads.
	t.Run("native workspace scope", func(t *testing.T) {
		bin, err := os.Executable()
		if err != nil { t.Fatal(err) }
		wire := func(tool string, args map[string]any) (string, error) {
			t.Helper()
			payload, err := json.Marshal(args)
			if err != nil { t.Fatal(err) }
			cmd := exec.CommandContext(ctx, bin, "events", "invoke", "--project", project,
				"--directory", workspace, "--agent", "pi", "--native-id", "scope-reader",
				"--tool", tool, "--payload", string(payload))
			cmd.Dir = workspace
			cmd.Env = append(os.Environ(), "HOME="+home, "MNEMO_TEST_RUN_MAIN=1", "MNEMO_NO_UPDATE_CHECK=1")
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
		read := func(tool string, args map[string]any, want, forbidden string) string {
			t.Helper()
			out, err := wire(tool, args)
			if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, want) || strings.Contains(out, forbidden) {
				t.Fatalf("%s scope: %s (%v); want %q, exclude %q", tool, out, err, want, forbidden)
			}
			return out
		}
		read("mem_context", map[string]any{}, "Snapshot", "Foreign memory")
		read("mem_search", map[string]any{}, "Snapshot", "Foreign memory")
		read("mem_list_tags", map[string]any{}, "local-only", "foreign-only")
		read("mem_tag_stats", map[string]any{}, "local-only", "foreign-only")
		read("mem_related_tags", map[string]any{"tag":"original"}, "local-only", "foreign-only")
		raw := read("mem_list_observations", map[string]any{"input":`{"limit":1}`}, "Snapshot", "Foreign memory")
		var page protocol.ObservationListOutput
		if err := json.Unmarshal([]byte(raw), &page); err != nil || page.TotalCount != 2 || len(page.Observations) != 1 || page.NextCursor == "" {
			t.Fatalf("scoped page: %+v (%v)", page, err)
		}
		read("mem_get_observation", map[string]any{"ref":page.Observations[0].Ref.String()}, "Snapshot", "Foreign memory")
		nextInput, err := json.Marshal(protocol.ObservationListInput{Limit:1, Cursor:page.NextCursor})
		if err != nil { t.Fatal(err) }
		raw = read("mem_list_observations", map[string]any{"input":string(nextInput)}, "Snapshot", "Foreign memory")
		var next protocol.ObservationListOutput
		if err := json.Unmarshal([]byte(raw), &next); err != nil || next.TotalCount != 2 || len(next.Observations) != 1 ||
			next.NextCursor != "" || next.Observations[0].Ref == page.Observations[0].Ref {
			t.Fatalf("scoped continuation: %+v (%v)", next, err)
		}
		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"mem_context", map[string]any{"project":"foreign-project"}},
			{"mem_search", map[string]any{"project":"foreign-project"}},
			{"mem_list_tags", map[string]any{"project":""}},
			{"mem_tag_stats", map[string]any{"project":nil}},
			{"mem_related_tags", map[string]any{"project":"foreign-project", "tag":"original"}},
			{"mem_list_observations", map[string]any{"input":`{"project_id":"foreign-project"}`}},
			{"mem_get_observation", map[string]any{"ref":foreign.String()}},
			{"mem_context", map[string]any{"directory":home}},
		} {
			out, err := wire(tc.tool, tc.args)
			if err == nil || !strings.Contains(out, "validated workspace") && !strings.Contains(out, "validated project") {
				t.Fatalf("%s accepted conflicting metadata: %s (%v)", tc.tool, out, err)
			}
		}
		all, err := api.Search(ctx, protocol.ObservationSearchInput{})
		if err != nil || len(all) != 3 {
			t.Fatalf("administrative search lost installation-wide scope: %+v (%v)", all, err)
		}
		tags, err := api.ListTags(ctx, "")
		if err != nil { t.Fatal(err) }
		foundForeign := false
		for _, tag := range tags {
			foundForeign = foundForeign || tag.Tag == "foreign-only"
		}
		if !foundForeign { t.Fatal("administrative tag listing lost installation-wide scope") }
	})
	_, err = invoke("mem_update", map[string]any{"ref": foreign.String(), "title": "Forbidden"})
	assertCode(err, protocol.CodeProjectMismatch, "")
	const filters = `[{"namespace":"inventory","field":"quantity","operator":"gte","value":9007199254740993}]`
	search, err := invoke("mem_search", map[string]any{"extension_filters": filters})
	if err != nil { t.Fatal(err) }
	var matches []protocol.ObservationMatch
	if err := json.Unmarshal([]byte(search), &matches); err != nil || len(matches) != 2 {
		t.Fatalf("native compatible search: %s %v", search, err)
	}
	list := protocol.ObservationListInput{ProjectID: project, Limit: 1}
	if err := json.Unmarshal([]byte(filters), &list.ExtensionFilters); err != nil { t.Fatal(err) }
	page := func() protocol.ObservationListOutput {
		t.Helper()
		raw, err := json.Marshal(list)
		if err != nil { t.Fatal(err) }
		result, err := invoke("mem_list_observations", map[string]any{"input": string(raw)})
		if err != nil { t.Fatal(err) }
		var out protocol.ObservationListOutput
		if err := json.Unmarshal([]byte(result), &out); err != nil { t.Fatal(err) }
		if out.TotalCount != 2 || len(out.Observations) != 1 { t.Fatalf("native page: %+v", out) }
		return out
	}
	first := page()
	if first.NextCursor == "" { t.Fatal("missing continuation") }
	list.Cursor = first.NextCursor
	second := page()
	if second.NextCursor != "" || second.Observations[0].Ref == first.Observations[0].Ref { t.Fatal("invalid continuation") }
	observation := first.Observations[0]
	if observation.Title != " Snapshot " || observation.Content != content { t.Fatalf("native exact text changed: %+v", observation) }
	changed := " {\n \"quantity\": 20\n}\n "
	update := map[string]any{
		"ref": observation.Ref.String(), "content": changed, "write_mode": "exact", "content_format": "json",
		"expected_revision": float64(observation.RevisionCount), "request_id": "native-update",
		"extensions": "{}", "tags": "",
	}
	result, err = invoke("mem_update", update)
	if err != nil { t.Fatal(err) }
	var updated protocol.Observation
	if err := json.Unmarshal([]byte(result), &updated); err != nil { t.Fatal(err) }
	if updated.Content != changed || updated.RevisionCount != observation.RevisionCount+1 || len(updated.Extensions) != 0 || len(updated.Tags) != 0 {
		t.Fatalf("native update changed contract: %+v", updated)
	}
	read, err := api.Get(ctx, observation.Ref)
	if err != nil || !reflect.DeepEqual(read, updated) { t.Fatalf("native update differs from client read: %+v %v", read, err) }
	update["request_id"] = "native-stale"
	_, err = invoke("mem_update", update)
	assertCode(err, protocol.CodeConflict, protocol.ConflictStaleRevision)
	delete(update, "request_id")
	if _, err := invoke("mem_update", update); err == nil { t.Fatal("exact update without stable request ID accepted") }
	if _, err := invoke("mem_merge_tags", map[string]any{"from": "original", "to": "canonical"}); err != nil {
		t.Fatal(err)
	}
	foreignObservation, err := api.Get(ctx, foreign)
	if err != nil || foreignObservation.Title != "Foreign memory" ||
		!reflect.DeepEqual(foreignObservation.Tags, []string{"foreign-only", "original"}) {
		t.Fatalf("native mutation affected another project: %+v (%v)", foreignObservation, err)
	}
}
