package store

import "context"
import "testing"

func TestTimelineHandlesMissingSessionRecord(t *testing.T) {
	s := newTestStore(t)

	if _, err := s.db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		t.Fatalf("disable fk: %v", err)
	}
	defer func() {
		_, _ = s.db.Exec("PRAGMA foreign_keys = ON")
	}()

	res, err := s.db.Exec(
		`INSERT INTO observations (session_id, type, title, content, scope, normalized_hash, revision_count, duplicate_count, last_seen_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 1, 1, datetime('now'), datetime('now'))`,
		"manual-save", "manual", "orphan", "orphan content", "project", hashNormalized("orphan content"),
	)
	if err != nil {
		t.Fatalf("insert orphan observation: %v", err)
	}
	obsID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}

	if _, err := s.Timeline(context.Background(), obsID, 1, 1); err == nil {
		t.Fatalf("expected orphan observation to be invisible without a session")
	}
}

func TestTimelineChronologicalOrder(t *testing.T) {
	s := newTestStore(t)
	sTl, err := s.ResolveMCPInstanceSession(context.Background(), "mnemo", "/tmp/mnemo", "s-tl", 0)
if err != nil {
		t.Fatalf("create session: %v", err)
	}

	firstID, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sTl, Type: "note", Title: "1", Content: "one", Project: "mnemo"})
	if err != nil {
		t.Fatalf("add first observation: %v", err)
	}
	middleID, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sTl, Type: "note", Title: "2", Content: "two", Project: "mnemo"})
	if err != nil {
		t.Fatalf("add middle observation: %v", err)
	}
	lastID, err := s.AddObservation(context.Background(), AddObservationParams{SessionID: sTl, Type: "note", Title: "3", Content: "three", Project: "mnemo"})
	if err != nil {
		t.Fatalf("add last observation: %v", err)
	}

	tl, err := s.Timeline(context.Background(), middleID, 5, 5)
	if err != nil {
		t.Fatalf("timeline middle: %v", err)
	}
	if len(tl.Before) != 1 || tl.Before[0].ID != firstID {
		t.Fatalf("expected first in before list, got %+v", tl.Before)
	}
	if len(tl.After) != 1 || tl.After[0].ID != lastID {
		t.Fatalf("expected last in after list, got %+v", tl.After)
	}
}
