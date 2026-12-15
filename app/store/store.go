// Package store is the SQLite persistence layer for dockreaper.
package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

// Store wraps a *sqlx.DB shared by all repositories.
type Store struct {
	*sqlx.DB
}

// Connect opens a SQLite database at the given DSN, creates parent directories
// for file-backed paths, applies busy_timeout and WAL PRAGMAs, and verifies
// connectivity with Ping.
func Connect(dsn string) (*Store, error) {
	isMemory := dsn == ":memory:" || strings.Contains(dsn, "mode=memory")
	if !isMemory && !strings.HasPrefix(dsn, "file:") {
		dir := filepath.Dir(dsn)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("store: create db dir %q: %w", dir, err)
			}
		}
	}

	db, err := sqlx.Connect("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: connect sqlite %q: %w", dsn, err)
	}

	// SQLite permits only a single writer at a time.
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(time.Hour)

	if _, err := db.Exec(`PRAGMA busy_timeout = 5000;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: set busy_timeout: %w", err)
	}
	if !isMemory {
		if _, err := db.Exec(`PRAGMA journal_mode = WAL;`); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("store: set WAL journal_mode: %w", err)
		}
	}

	return &Store{DB: db}, nil
}
