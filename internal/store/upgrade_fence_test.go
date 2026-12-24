package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExistingStoreRefusesWritesAfterUpgradeFence(t *testing.T) {
	s := newTestStore(t)
	marker := filepath.Join(s.DataDir(), "upgrade.maintenance")
	if err := os.WriteFile(marker, []byte("upgrade"), 0600); err != nil { t.Fatal(err) }
	if err := s.EnsureProject(context.Background(), "project-fenced", "fenced"); err == nil || !strings.Contains(err.Error(), "transaction") {
		t.Fatalf("already-open store acknowledged write during rollback: %v", err)
	}
	if _, err := New(Config{DataDir: s.DataDir()}); err == nil || !strings.Contains(err.Error(), "upgrade transaction") {
		t.Fatalf("new store opened during upgrade: %v", err)
	}
	if err := os.Remove(marker); err != nil { t.Fatal(err) }
	if err := s.EnsureProject(context.Background(), "project-fenced", "fenced"); err != nil { t.Fatalf("write not resumed after commit: %v", err) }
}

func TestCommitRacingWithRecoveryFenceDoesNotAcknowledgeWrite(t *testing.T) {
	s := newTestStore(t)
	marker := filepath.Join(s.DataDir(), "upgrade.maintenance")
	commit := s.hooks.commit
	s.hooks.commit = func(tx *sql.Tx) error {
		if err := commit(tx); err != nil { return err }
		return os.WriteFile(marker, []byte("release"), 0600)
	}
	err := s.EnsureProject(context.Background(), "commit-race", "unacknowledged")
	if err == nil || !strings.Contains(err.Error(), "transaction") {
		t.Fatalf("committed write was acknowledged after the recovery fence: %v", err)
	}
	if err := os.Remove(marker); err != nil { t.Fatal(err) }
	if _, err := s.GetProjectByID(context.Background(), "commit-race"); err != nil {
		t.Fatalf("store must remain valid after rejected acknowledgment: %v", err)
	}
}
