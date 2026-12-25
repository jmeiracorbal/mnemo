// Package requestauth authenticates a single request between two Mnemo
// components that share a key on the same host. It is agent- and
// transport-neutral: callers decide what the claims mean.
//
// The key provides integrity and origin for requests produced by Mnemo's own
// code. It does not isolate privileges: any process that can read the key file
// can sign. Do not treat it as protection against a process running with the
// same operating-system user.
package requestauth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// KeyFilename is the key file inside the Mnemo data directory.
const KeyFilename = "request-auth.key"

const keyBytes = 32

// ErrKeyMissing reports that the key has not been provisioned. There is no
// implicit generation or unsigned alternative: setup creates the key.
var ErrKeyMissing = errors.New("request authentication key is not provisioned; run mnemo setup refresh")

// KeyPath returns the key file path for an absolute data directory.
func KeyPath(dataDir string) (string, error) {
	if !filepath.IsAbs(dataDir) {
		return "", errors.New("request authentication data directory must be absolute")
	}
	return filepath.Join(dataDir, KeyFilename), nil
}

// EnsureKey provisions the key if it is absent and validates it otherwise.
// It is idempotent and safe to call concurrently from several processes.
func EnsureKey(dataDir string) (keyPath string, retErr error) {
	path, err := KeyPath(dataDir)
	if err != nil {
		return "", err
	}
	if _, err := LoadKey(dataDir); err == nil {
		return path, nil
	} else if !errors.Is(err, ErrKeyMissing) {
		return "", err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate request authentication key: %w", err)
	}
	// Publish atomically: the complete key is written to a private temporary
	// file and linked to its final name, which fails if another process got
	// there first. A reader never observes a partial key.
	tmp, err := os.CreateTemp(dataDir, ".request-auth-*.tmp")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.Remove(tmp.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			keyPath = ""
			retErr = errors.Join(retErr, fmt.Errorf("remove temporary request authentication key: %w", err))
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if _, err := tmp.WriteString(hex.EncodeToString(raw) + "\n"); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			// Another process provisioned it first: validate and use that one.
			if _, loadErr := LoadKey(dataDir); loadErr != nil {
				return "", loadErr
			}
			return path, nil
		}
		return "", err
	}
	return path, nil
}

// LoadKey reads and validates the key. A missing file is ErrKeyMissing; a key
// readable by other users or malformed is rejected rather than repaired.
func LoadKey(dataDir string) ([]byte, error) {
	path, err := KeyPath(dataDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrKeyMissing
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("request authentication key %s is not a regular file", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("request authentication key %s must not be accessible by other users", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(content)))
	if err != nil || len(raw) != keyBytes {
		return nil, fmt.Errorf("request authentication key %s is malformed", path)
	}
	return raw, nil
}
