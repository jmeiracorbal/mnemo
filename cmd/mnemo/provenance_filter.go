package main

import (
	"fmt"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type provenanceFlag struct {
	name        string
	description string
	target      *string
}

func provenanceFlags(filter *protocol.ProvenanceFilter) []provenanceFlag {
	return []provenanceFlag{
		{"agent", "Exact agent identity", &filter.AgentID},
		{"source", "Exact source kind identity", &filter.SourceKindID},
		{"tool", "Exact tool identity", &filter.ToolID},
		{"model", "Exact model identity", &filter.ModelID},
		{"mcp-client", "Exact MCP client identity", &filter.MCPClientID},
	}
}

func checkedProvenanceFilter(filter *protocol.ProvenanceFilter) (*protocol.ProvenanceFilter, error) {
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	if *filter == (protocol.ProvenanceFilter{}) {
		return nil, nil
	}
	return filter, nil
}

// Set implements pflag.Value and is also used by the search argument parser.
func (flag provenanceFlag) Set(value string) error {
	if value == "" || *flag.target != "" {
		return fmt.Errorf("--%s requires a single nonempty identity", flag.name)
	}
	if err := protocol.ValidateProvenanceIdentities(value); err != nil {
		return err
	}
	*flag.target = value
	return nil
}

func (flag provenanceFlag) String() string { return *flag.target }
func (flag provenanceFlag) Type() string   { return "string" }

func setProvenanceFlag(filter *protocol.ProvenanceFilter, name, value string) (bool, error) {
	for _, flag := range provenanceFlags(filter) {
		if flag.name != name {
			continue
		}
		return true, flag.Set(value)
	}
	return false, nil
}
