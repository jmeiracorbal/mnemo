package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ProvenanceFilter matches exact stored catalog identities. Empty fields
// impose no condition; a nonempty filter never matches absent provenance.
type ProvenanceFilter struct {
	AgentID      string `json:"agent_id,omitempty"`
	SourceKindID string `json:"source_kind_id,omitempty"`
	ToolID       string `json:"tool_id,omitempty"`
	ModelID      string `json:"model_id,omitempty"`
	MCPClientID  string `json:"mcp_client_id,omitempty"`
}

// Value gives an omitted filter its unconstrained zero value.
func (f *ProvenanceFilter) Value() ProvenanceFilter {
	if f == nil {
		return ProvenanceFilter{}
	}
	return *f
}

func (f ProvenanceFilter) Validate() error {
	return ValidateProvenanceIdentities(f.AgentID, f.SourceKindID, f.ToolID, f.ModelID, f.MCPClientID)
}

// ValidateProvenanceIdentities validates catalog identities independently of
// the read and write contracts. Empty identities are handled by the caller.
func ValidateProvenanceIdentities(ids ...string) error {
	for _, id := range ids {
		if !utf8.ValidString(id) || strings.TrimSpace(id) != id || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return &Error{Code: CodeInvalidRequest, Message: "invalid provenance identity"}
		}
	}
	return nil
}

// UnmarshalJSON rejects unknown attributes so misspelled filters cannot
// silently broaden a query on any public surface.
func (f *ProvenanceFilter) UnmarshalJSON(raw []byte) error {
	type fields ProvenanceFilter
	var decoded fields
	data := bytes.TrimSpace(raw)
	if !json.Valid(data) || len(data) == 0 || data[0] != '{' {
		return &Error{Code: CodeInvalidRequest, Message: "expected a provenance filter object"}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return &Error{Code: CodeInvalidRequest, Message: "invalid provenance filter: " + err.Error()}
	}
	value := ProvenanceFilter(decoded)
	if err := value.Validate(); err != nil {
		return err
	}
	*f = value
	return nil
}
