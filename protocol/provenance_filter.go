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

// UnmarshalJSON accepts only explicitly named string attributes. Unknown,
// repeated or null attributes must not silently broaden a query.
func (f *ProvenanceFilter) UnmarshalJSON(raw []byte) error {
	data := bytes.TrimSpace(raw)
	if !utf8.Valid(data) || !json.Valid(data) || len(data) == 0 || data[0] != '{' {
		return &Error{Code: CodeInvalidRequest, Message: "expected a provenance filter object"}
	}

	var value ProvenanceFilter
	fields := map[string]*string{
		"agent_id":       &value.AgentID,
		"source_kind_id": &value.SourceKindID,
		"tool_id":        &value.ToolID,
		"model_id":       &value.ModelID,
		"mcp_client_id":  &value.MCPClientID,
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if _, err := decoder.Token(); err != nil {
		return &Error{Code: CodeInvalidRequest, Message: "invalid provenance filter: " + err.Error()}
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return &Error{Code: CodeInvalidRequest, Message: "invalid provenance filter: " + err.Error()}
		}
		name, ok := token.(string)
		if !ok {
			return &Error{Code: CodeInvalidRequest, Message: "invalid provenance filter attribute"}
		}
		field, ok := fields[name]
		if !ok {
			return &Error{Code: CodeInvalidRequest, Message: "unknown or repeated provenance filter attribute: " + name}
		}
		var identity *string
		if err := decoder.Decode(&identity); err != nil || identity == nil {
			return &Error{Code: CodeInvalidRequest, Message: "provenance filter attribute must be a string: " + name}
		}
		*field = *identity
		delete(fields, name)
	}
	if _, err := decoder.Token(); err != nil {
		return &Error{Code: CodeInvalidRequest, Message: "invalid provenance filter: " + err.Error()}
	}
	if err := value.Validate(); err != nil {
		return err
	}
	*f = value
	return nil
}
