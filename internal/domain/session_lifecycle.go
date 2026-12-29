package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
)

// OrphanSessionToken binds the observed session to its transport owner.
// Neither the reaper nor the public inventory needs the underlying session ID.
func OrphanSessionToken(instanceID string, pid int64, sessionID string) (string, error) {
	return orphanFingerprint([]string{"mnemo.orphan.session.v1", instanceID, strconv.FormatInt(pid, 10), sessionID})
}

// OrphanCloseRequestID binds a durable command to its observed owner and tokens.
func OrphanCloseRequestID(instanceID string, pid int64, tokens []string) (string, error) {
	hash, err := orphanFingerprint(append([]string{"mnemo.orphan.close.v1", instanceID, strconv.FormatInt(pid, 10)}, tokens...))
	if err != nil {
		return "", err
	}
	return "mcp-orphan-v1-" + hash, nil
}

func orphanFingerprint(parts []string) (string, error) {
	encoded, err := json.Marshal(parts)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:]), nil
}
