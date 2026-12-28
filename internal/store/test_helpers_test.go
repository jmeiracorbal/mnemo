package store

import (
	"context"
	"testing"
	"time"
)

func mustDefaultConfig(t testing.TB) Config {
	t.Helper()
	cfg, err := DefaultConfig()
	if err != nil {
		t.Fatalf("DefaultConfig: %v", err)
	}
	return cfg
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.DedupeWindow = time.Hour

	s, err := New(cfg)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() {
		_ = s.Close()
	})
	return s
}

func newTestSession(t *testing.T, s *Store, instanceID, project string) string {
	t.Helper()
	id, err := s.ResolveMCPInstanceSession(context.Background(), project, "/tmp/"+instanceID, instanceID, 0)
	if err != nil {
		t.Fatalf("ResolveMCPInstanceSession(%q): %v", instanceID, err)
	}
	return id
}

func testStoreConfig(t testing.TB, dataDir string) Config {
	t.Helper()
	cfg := mustDefaultConfig(t)
	cfg.DataDir = dataDir
	return cfg
}

func observationsInSession(ctx context.Context, memory *Store, sessionID string) ([]Observation, error) {
	archive, err := memory.Export(ctx)
	if err != nil {
		return nil, err
	}
	var observations []Observation
	for _, observation := range archive.Observations {
		if observation.SessionID == sessionID && !observation.IsDeleted {
			observations = append(observations, observation)
		}
	}
	return observations, nil
}
