package protocol

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestProvenanceFilterJSONContract(t *testing.T) {
	valid := map[string]ProvenanceFilter{
		`{}`: {},
		`{"agent_id":"","source_kind_id":""}`: {},
		`{"agent_id":"unknown"}`: {AgentID: "unknown"},
		`{"agent_id":"cursor","source_kind_id":"mcp","tool_id":"mem_save","model_id":"model","mcp_client_id":"client"}`: {
			AgentID: "cursor", SourceKindID: "mcp", ToolID: "mem_save", ModelID: "model", MCPClientID: "client",
		},
	}
	for raw, want := range valid {
		var got ProvenanceFilter
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got != want {
			t.Errorf("decode %s: got %+v (%v), want %+v", raw, got, err, want)
		}
	}
	invalid := []string{
		`null`,
		`[]`,
		`{"agent_id":null}`,
		`{"source_kind_id":null}`,
		`{"tool_id":null}`,
		`{"model_id":null}`,
		`{"mcp_client_id":null}`,
		`{"agent_id":"cursor","agent_id":""}`,
		`{"agent_id":"cursor","agent_id":"cursor"}`,
		`{"agent_id":"cursor","agent_id":null}`,
		`{"Agent_ID":"cursor"}`,
		`{"agent":"cursor"}`,
		`{"agent_id":false}`,
		`{"model_id":1}`,
		`{"tool_id":[]}`,
		`{"mcp_client_id":{}}`,
		`{"agent_id":" cursor"}`,
		`{"agent_id":"cursor\u0000"}`,
	}
	for _, raw := range invalid {
		before := ProvenanceFilter{AgentID: "existing"}
		got := before
		err := json.Unmarshal([]byte(raw), &got)
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != CodeInvalidRequest || got != before {
			t.Errorf("invalid %s: got %+v (%v), want invalid request and unchanged filter", raw, got, err)
		}
	}
}

func TestObservationRequestsRejectMalformedProvenance(t *testing.T) {
	for _, raw := range []string{
		`{"provenance":{"agent_id":null}}`,
		`{"provenance":{"agent_id":"cursor","agent_id":""}}`,
		`{"provenance":{"source_kind_id":null}}`,
	} {
		if _, err := DecodeObservationListInput([]byte(raw)); err == nil {
			t.Errorf("list accepted %s", raw)
		}
		var input ObservationSearchInput
		if err := json.Unmarshal([]byte(raw), &input); err == nil {
			t.Errorf("search accepted %s", raw)
		}
	}
}
