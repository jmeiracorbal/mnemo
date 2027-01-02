package toolargs

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestCreateAndUpdateContracts(t *testing.T) {
	content := " {\n  \"quantity\": 10\n}\n "
	args := map[string]any{
		"title": " Snapshot ", "content": content, "mode": "strict", "write_mode": "exact",
		"content_format": "json", "request_id": "create-1",
		"extensions": `{"inventory":{"version":2,"fields":{"quantity":9007199254740993}}}`,
	}
	created, id, err := Create(args, "stock")
	if err != nil || id != "create-1" || created.Mode != protocol.CreateStrict ||
		created.WriteMode != protocol.WriteExact || created.Content != content || created.Title != " Snapshot " ||
		created.ContentFormat != protocol.ContentJSON || string(created.Extensions["inventory"].Fields["quantity"]) != "9007199254740993" {
		t.Fatalf("create arguments: %+v %q %v", created, id, err)
	}
	args = map[string]any{
		"ref": "mnemo://stock/observations/obs-1", "content": content, "write_mode": "exact",
		"content_format": "json", "expected_revision": float64(4), "request_id": "update-1",
		"extensions": "{}", "tags": "",
	}
	updated, id, err := Update(args)
	if err != nil || id != "update-1" || updated.ExpectedRevision == nil || *updated.ExpectedRevision != 4 ||
		updated.Changes.Content == nil || *updated.Changes.Content != content ||
		updated.Changes.Extensions == nil || len(*updated.Changes.Extensions) != 0 ||
		updated.Changes.Tags == nil || *updated.Changes.Tags == nil || len(*updated.Changes.Tags) != 0 {
		t.Fatalf("update arguments: %+v %q %v", updated, id, err)
	}
	raw, err := json.Marshal(updated)
	if err != nil { t.Fatal(err) }
	var decoded protocol.ObservationUpdateInput
	if err := json.Unmarshal(raw, &decoded); err != nil { t.Fatal(err) }
	if !reflect.DeepEqual(decoded, updated) { t.Fatalf("patch changed over wire: %s", raw) }
	delete(args, "request_id")
	if _, _, err := Update(args); err == nil { t.Fatal("exact update without stable identity accepted") }
	args["request_id"] = "update-1"
	args["expected_revision"] = 1.5
	if _, _, err := Update(args); err == nil { t.Fatal("fractional revision accepted") }
}

func TestSearchAndListPreserveTypedFilters(t *testing.T) {
	raw := `[{"namespace":"inventory","field":"quantity","operator":"gte","value":9007199254740993}]`
	search, err := Search(map[string]any{"project": "stock", "extension_filters": raw, "limit": float64(5)})
	if err != nil || search.ProjectID != "stock" || search.Limit != 5 ||
		len(search.ExtensionFilters) != 1 || string(search.ExtensionFilters[0].Value) != "9007199254740993" {
		t.Fatalf("search: %+v %v", search, err)
	}
	list, err := List(map[string]any{"input": `{"project_id":"stock","limit":5,"cursor":"cursor","extension_filters":`+raw+`}`})
	if err != nil || list.ProjectID != "stock" || list.Limit != 5 || list.Cursor != "cursor" ||
		!reflect.DeepEqual(list.ExtensionFilters, search.ExtensionFilters) {
		t.Fatalf("list: %+v %v", list, err)
	}
	for _, invalid := range []any{"null", "{}", 1} {
		if _, err := Search(map[string]any{"project": "stock", "extension_filters": invalid}); err == nil {
			t.Fatalf("accepted invalid search filter: %v", invalid)
		}
	}
	if _, err := List(map[string]any{"input": `{"unknown":true}`}); err == nil {
		t.Fatal("accepted unknown list input")
	}
}

func TestOptionalRequestIDsRemainUnassignedByArgumentDecoder(t *testing.T) {
	for _, tc := range []struct {
		name string
		decode func(map[string]any) (string, error)
		args map[string]any
	}{
		{"create", func(args map[string]any) (string, error) {
			_, id, err := Create(args, "project")
			return id, err
		}, map[string]any{"title": "Title", "content": "Content"}},
		{"update", func(args map[string]any) (string, error) {
			_, id, err := Update(args)
			return id, err
		}, map[string]any{"ref": "mnemo://project/observations/obs-1", "title": "Updated"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if id, err := tc.decode(tc.args); err != nil || id != "" {
				t.Fatalf("absent ID assigned by decoder: %q (%v)", id, err)
			}
			tc.args["request_id"] = "explicit-request"
			if id, err := tc.decode(tc.args); err != nil || id != "explicit-request" {
				t.Fatalf("explicit ID changed: %q (%v)", id, err)
			}
			for _, invalid := range []any{"", " ", nil, 1} {
				tc.args["request_id"] = invalid
				if _, err := tc.decode(tc.args); err == nil {
					t.Fatalf("accepted malformed request ID: %v", invalid)
				}
			}
		})
	}
}

func TestProvenanceFilterOnAgentTools(t *testing.T) {
	raw := `{"agent_id":"cursor","source_kind_id":"mcp","tool_id":"mem_save","model_id":"model","mcp_client_id":"client"}`
	search, err := Search(map[string]any{"query":"architecture","provenance":raw})
	if err != nil {
		t.Fatal(err)
	}
	list, err := List(map[string]any{"input":`{"provenance":`+raw+`}`})
	if err != nil {
		t.Fatal(err)
	}
	want := protocol.ProvenanceFilter{AgentID:"cursor",SourceKindID:"mcp",ToolID:"mem_save",ModelID:"model",MCPClientID:"client"}
	if search.Provenance == nil || list.Provenance == nil || *search.Provenance != want || *list.Provenance != want {
		t.Fatalf("filters lost: %+v %+v",search.Provenance,list.Provenance)
	}
	for _, invalid := range []any{float64(1), `{"agent_id":" cursor"}`, `{"agent":"cursor"}`, `{"model_id":1}`, `[]`, `{"agent_id":null}`, `{"source_kind_id":"mcp","source_kind_id":""}`, `{"AGENT_ID":"cursor"}`} {
		if _, err := Search(map[string]any{"provenance":invalid}); err == nil {
			t.Fatalf("accepted invalid provenance: %v",invalid)
		}
		if raw, ok := invalid.(string); ok {
			if _, err := List(map[string]any{"input":`{"provenance":`+raw+`}`}); err == nil {
				t.Fatalf("accepted invalid list provenance: %s",raw)
			}
		}
	}
}
