// Package store implements the persistent memory engine for mnemo.
//
// It uses SQLite with FTS5 full-text search to store and retrieve
// observations from AI coding sessions. CLI, MCP, and agent integrations
// talk to this package.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	dbmigrate "github.com/jmeiracorbal/mnemo/v2/internal/db/migrate"
	_ "modernc.org/sqlite"
)

var openDB = sql.Open

// ─── Config ──────────────────────────────────────────────────────────────────

type Config struct {
	DataDir              string
	AllowUpgradeMaintenance bool
	MaxObservationLength int
	MaxContextResults    int
	MaxSearchResults     int
	DedupeWindow         time.Duration
}

func DefaultConfig() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, fmt.Errorf("mnemo: determine home directory: %w", err)
	}
	return Config{
		DataDir:              filepath.Join(home, ".mnemo"),
		MaxObservationLength: 50000,
		MaxContextResults:    20,
		MaxSearchResults:     20,
		DedupeWindow:         15 * time.Minute,
	}, nil
}

// MaxObservationLength returns the configured maximum content length for observations.
func (s *readStore) MaxObservationLength() int {
	return s.cfg.MaxObservationLength
}

// DataDir returns the store-owned data directory. Controllers use it to keep
// JetStream persistence beside the database without exposing database handles.
func (s *readStore) DataDir() string {
	return s.cfg.DataDir
}

// ─── Store ───────────────────────────────────────────────────────────────────

// readStore implements the read domain using a restricted query contract.
type readStore struct {
	source   readTransactionSource
	q        readQueries
	cfg      Config
	snapshot *readQuerySet
}

type Store struct {
	readStore
	db       *sql.DB
	q        *dbgen.Queries
	entropy  io.Reader
	hooks    storeHooks
	activeTx WriteTransaction
}

type storeHooks struct {
	beginTx func(ctx context.Context, db *sql.DB) (*sql.Tx, error)
	commit  func(tx *sql.Tx) error
}

func defaultStoreHooks() storeHooks {
	return storeHooks{
		beginTx: func(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
			return db.BeginTx(ctx, nil)
		},
		commit: func(tx *sql.Tx) error {
			return tx.Commit()
		},
	}
}

func New(cfg Config) (*Store, error) {
	if !filepath.IsAbs(cfg.DataDir) {
		return nil, fmt.Errorf("mnemo: data directory must be an absolute path, got %q", cfg.DataDir)
	}
	if err := os.MkdirAll(cfg.DataDir, 0755); err != nil {
		return nil, fmt.Errorf("mnemo: create data dir: %w", err)
	}
	// Ordinary CLI and MCP processes must not open or migrate SQLite during a
	// release rollback. Only the managed controller's verification run is allowed.
	if !cfg.AllowUpgradeMaintenance {
		if _,err:=os.Stat(filepath.Join(cfg.DataDir,"upgrade.maintenance"));err==nil {
			return nil,fmt.Errorf("mnemo: SQLite upgrade transaction is active")
		} else if !os.IsNotExist(err) {
			return nil,fmt.Errorf("mnemo: inspect upgrade transaction: %w",err)
		}
	}

	dbPath := filepath.Join(cfg.DataDir, "memory.db")
	// modernc.org/sqlite applies _pragma parameters to every physical
	// connection and applies busy_timeout before the other pragmas. This is
	// important because database/sql may create more than one connection.
	db, err := openDB("sqlite", dbPath+"?_pragma=busy_timeout%3d5000")
	if err != nil {
		return nil, fmt.Errorf("mnemo: open database: %w", err)
	}

	var journalMode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mnemo: read journal mode: %w", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		if _, err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("mnemo: pragma %q: %w", "PRAGMA journal_mode = WAL", err)
		}
	}

	pragmas := []string{
		"PRAGMA synchronous = NORMAL",
		"PRAGMA foreign_keys = ON",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return nil, fmt.Errorf("mnemo: pragma %q: %w", p, err)
		}
	}

	q := dbgen.New(db)
	s := &Store{readStore: readStore{source: sqliteReadSource{db: db}, q: &readQuerySet{q}, cfg: cfg}, db: db, q: q, entropy: rand.Reader, hooks: defaultStoreHooks()}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mnemo: migration: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

// ─── Migrations ──────────────────────────────────────────────────────────────

func (s *Store) migrate() error {
	_, err := dbmigrate.Apply(s.db)
	return err
}

// checkUpgradeWrites prevents already-open MCP and CLI store connections
// from committing between the SQLite snapshot and release decision.
func (s *Store) checkUpgradeWrites() error {
	if _,err:=os.Stat(filepath.Join(s.cfg.DataDir,"upgrade.maintenance"));err==nil {
		return fmt.Errorf("mnemo release transaction in progress; write rejected")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("cannot verify upgrade write fence: %w",err)
	}
	return nil
}

func (s *Store) withWriteTransaction(ctx context.Context, fn func(tx WriteTransaction) error) (outcome error) {
	if ctx == nil {
		return errors.New("mnemo: transaction context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.checkUpgradeWrites(); err != nil {
		return err
	}
	if s.activeTx != nil {
		return fn(s.activeTx)
	}
	if s.hooks.beginTx == nil || s.hooks.commit == nil {
		return errors.New("mnemo: transaction hooks are required")
	}
	tx, err := s.hooks.beginTx(ctx, s.db)
	if err != nil {
		return err
	}
	owner, transaction := newWriteTransaction(tx, s.hooks.commit)
	defer rollbackTransaction(owner, &outcome)
	if err := fn(transaction); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.checkUpgradeWrites(); err != nil {
		return err
	}
	if err := owner.commit(); err != nil {
		return err
	}
	// The fence can appear while SQLite commits. Never acknowledge a write
	// that raced with a recovery snapshot, even after a successful COMMIT.
	return s.checkUpgradeWrites()
}
