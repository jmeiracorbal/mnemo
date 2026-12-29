package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Preserve the namespace and byte encoding of all existing execution keys.
const executionNamespace = "mnemo.execution.v1"

// ExecutionIdentity is the canonical identity of an agent execution.
// NativeID is supplied explicitly by an integration, never inferred from
// workspace paths, process IDs, or a previous tool invocation.
type ExecutionIdentity struct {
	Agent     string
	Project   string
	NativeID  string
	Execution string
}

// NewExecutionIdentity derives the stable execution key from explicit identities.
// Agent identity is a domain value, not a lookup in a runtime adapter registry.
func NewExecutionIdentity(agent, project, nativeID string) (ExecutionIdentity, error) {
	if strings.TrimSpace(agent) == "" {
		return ExecutionIdentity{}, errors.New("agent id must not be empty")
	}
	if strings.ContainsRune(agent, 0) || strings.ContainsRune(project, 0) || strings.ContainsRune(nativeID, 0) {
		return ExecutionIdentity{}, errors.New("execution identity must not contain NUL separators")
	}
	if strings.TrimSpace(project) == "" {
		return ExecutionIdentity{}, errors.New("project id must not be empty")
	}
	if strings.TrimSpace(nativeID) == "" {
		return ExecutionIdentity{}, fmt.Errorf("%s native execution id must not be empty", agent)
	}
	h := sha256.New()
	_, _ = h.Write([]byte(executionNamespace))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(agent))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(project))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(nativeID))
	return ExecutionIdentity{Agent: agent, Project: project, NativeID: nativeID, Execution: hex.EncodeToString(h.Sum(nil))}, nil
}
