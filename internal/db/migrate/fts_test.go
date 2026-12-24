package migrate

import (
	"database/sql"
	"testing"
)

// Verify both previously indexed and soft-deleted data across an upgrade.
// FTS MATCH reads the index itself, unlike a plain SELECT on an external
// content table. The repair must preserve content and index only live rows.
func TestSoftDeletedFTSRowsAcrossUpgrade(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := ApplyTarget(db, "0037"); err != nil {
		t.Fatal(err)
	}
	exec := func(statement string) {
		t.Helper()
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	exec("INSERT INTO projects (id, name) VALUES ('fts-project', 'FTS')")
	exec("INSERT INTO sessions (id, project, directory) VALUES ('fts-session', 'fts-project', '/tmp/fts')")
	exec("INSERT INTO observations (id, session_id, type, title, content) VALUES (1, 'fts-session', 'manual', 'live', 'indexed'), (2, 'fts-session', 'manual', 'deleted', 'restorable')")
	exec("INSERT INTO user_prompts (id, session_id, content) VALUES (1, 'fts-session', 'indexed'), (2, 'fts-session', 'restorable')")
	exec("UPDATE observations SET is_deleted = 1 WHERE id = 2")
	exec("UPDATE user_prompts SET is_deleted = 1 WHERE id = 2")
	if _, err := Apply(db); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"observations", "user_prompts"} {
		t.Run(table, func(t *testing.T) {
			match := func(term string, want int) {
				t.Helper()
				fts := table + "_fts"
				var count int
				if err := db.QueryRow("SELECT COUNT(*) FROM "+fts+" WHERE "+fts+" MATCH ?", term).Scan(&count); err != nil || count != want {
					t.Fatalf("MATCH %q: count=%d, want=%d, err=%v", term, count, want, err)
				}
			}
			match("indexed", 1)
			match("restorable", 0)
			exec("UPDATE " + table + " SET is_deleted = 0 WHERE id = 2")
			match("restorable", 1)
			exec("UPDATE " + table + " SET is_deleted = 1 WHERE id = 2")
			match("restorable", 0)
			exec("UPDATE " + table + " SET content = 'edited' WHERE id = 2")
			match("edited", 0)
			exec("UPDATE " + table + " SET is_deleted = 0 WHERE id = 2")
			match("edited", 1)
			match("restorable", 0)
			exec("UPDATE " + table + " SET is_deleted = 1 WHERE id = 2")
			exec("DELETE FROM " + table + " WHERE id = 2")
			match("edited", 0)
			exec("DELETE FROM " + table + " WHERE id = 1")
			match("indexed", 0)
		})
	}
}
