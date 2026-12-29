package agentinit

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
)

// SHA-256 of the retired Codex and Cursor asset. Only the exact previously
// shipped file is owned; a missing file permits stale registration cleanup.
const retiredStopHookSHA256 = "2a7d9a21d878ed9c00eadbbdad19d7982dd74e29dd28e42d7f23d72a7def49c5"

func retiredStopHookOwned(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]) == retiredStopHookSHA256, nil
}

func removeRetiredStopHook(path string) (bool, error) {
	owned, err := retiredStopHookOwned(path)
	if err != nil || !owned {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
