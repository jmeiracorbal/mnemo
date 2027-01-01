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

func setProvenanceFlag(filter *protocol.ProvenanceFilter, name, value string) (bool, error) {
	for _, flag := range provenanceFlags(filter) {
		if flag.name != name {
			continue
		}
		if value == "" || *flag.target != "" {
			return true, fmt.Errorf("--%s requires a single nonempty identity", name)
		}
		*flag.target = value
		return true, nil
	}
	return false, nil
}
