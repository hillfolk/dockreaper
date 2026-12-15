package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const schemaDDL = `
CREATE TABLE IF NOT EXISTS tracked_resources (
	id               TEXT NOT NULL,
	resource_type    TEXT NOT NULL,
	name             TEXT NOT NULL DEFAULT '',
	image            TEXT NOT NULL DEFAULT '',
	state            TEXT NOT NULL DEFAULT '',
	size_bytes       INTEGER NOT NULL DEFAULT 0,
	first_seen_at    TEXT NOT NULL,
	last_seen_at     TEXT NOT NULL,
	last_used_at     TEXT,
	unused_since     TEXT,
	idle_since       TEXT,
	last_active_at   TEXT,
	last_cpu_percent REAL NOT NULL DEFAULT 0,
	last_net_bytes   INTEGER NOT NULL DEFAULT 0,
	last_blk_bytes   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (resource_type, id)
);

CREATE TABLE IF NOT EXISTS cleanup_history (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	executed_at    TEXT NOT NULL,
	resource_type  TEXT NOT NULL,
	resource_id    TEXT NOT NULL,
	resource_name  TEXT NOT NULL DEFAULT '',
	action         TEXT NOT NULL,
	reason         TEXT NOT NULL DEFAULT '',
	size_bytes     INTEGER NOT NULL DEFAULT 0,
	dry_run        INTEGER NOT NULL DEFAULT 0,
	status         TEXT NOT NULL,
	error_message  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_cleanup_history_executed_at
	ON cleanup_history(executed_at DESC);
`

// EnsureSchema creates tables and indexes if they do not exist yet.
func (s *Store) EnsureSchema(ctx context.Context) error {
	if _, err := s.ExecContext(ctx, schemaDDL); err != nil {
		return fmt.Errorf("store: ensure schema: %w", err)
	}
	return nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func formatNullTime(t *time.Time) sql.NullString {
	if t == nil || t.IsZero() {
		return sql.NullString{}
	}
	return sql.NullString{String: t.UTC().Format(time.RFC3339Nano), Valid: true}
}

func parseTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", raw, err)
	}
	return t.UTC(), nil
}

func parseNullTime(ns sql.NullString) (*time.Time, error) {
	if !ns.Valid || ns.String == "" {
		return nil, nil
	}
	t, err := parseTime(ns.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}
