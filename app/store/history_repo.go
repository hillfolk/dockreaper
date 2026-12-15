package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// CleanupRecord represents a single executed or dry-run cleanup audit entry.
type CleanupRecord struct {
	ID           int64
	ExecutedAt   time.Time
	ResourceType string
	ResourceID   string
	ResourceName string
	Action       string
	Reason       string
	SizeBytes    int64
	DryRun       bool
	Status       string
	ErrorMessage string
}

// HistoryFilter constrains queries to cleanup_history.
type HistoryFilter struct {
	Limit         int
	ResourceType  string
	IncludeDryRun bool
}

// HistoryStats summarizes historical cleanup actions.
type HistoryStats struct {
	TotalCount          int64
	SuccessCount        int64
	FailedCount         int64
	TotalReclaimedBytes int64
}

type historyRow struct {
	ID           int64  `db:"id"`
	ExecutedAt   string `db:"executed_at"`
	ResourceType string `db:"resource_type"`
	ResourceID   string `db:"resource_id"`
	ResourceName string `db:"resource_name"`
	Action       string `db:"action"`
	Reason       string `db:"reason"`
	SizeBytes    int64  `db:"size_bytes"`
	DryRun       int    `db:"dry_run"`
	Status       string `db:"status"`
	ErrorMessage string `db:"error_message"`
}

func (r historyRow) toDomain() (CleanupRecord, error) {
	executedAt, err := parseTime(r.ExecutedAt)
	if err != nil {
		return CleanupRecord{}, err
	}
	return CleanupRecord{
		ID:           r.ID,
		ExecutedAt:   executedAt,
		ResourceType: r.ResourceType,
		ResourceID:   r.ResourceID,
		ResourceName: r.ResourceName,
		Action:       r.Action,
		Reason:       r.Reason,
		SizeBytes:    r.SizeBytes,
		DryRun:       r.DryRun != 0,
		Status:       r.Status,
		ErrorMessage: r.ErrorMessage,
	}, nil
}

// HistoryRepository manages the cleanup_history audit table.
type HistoryRepository struct {
	store *Store
}

// NewHistoryRepository constructs a HistoryRepository.
func NewHistoryRepository(s *Store) *HistoryRepository {
	return &HistoryRepository{store: s}
}

// Insert appends a CleanupRecord and populates rec.ID.
func (r *HistoryRepository) Insert(ctx context.Context, rec *CleanupRecord) error {
	dryRunInt := 0
	if rec.DryRun {
		dryRunInt = 1
	}
	res, err := r.store.ExecContext(ctx, `
		INSERT INTO cleanup_history (
			executed_at, resource_type, resource_id, resource_name,
			action, reason, size_bytes, dry_run, status, error_message
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		formatTime(rec.ExecutedAt),
		rec.ResourceType,
		rec.ResourceID,
		rec.ResourceName,
		rec.Action,
		rec.Reason,
		rec.SizeBytes,
		dryRunInt,
		rec.Status,
		rec.ErrorMessage,
	)
	if err != nil {
		return fmt.Errorf("history insert: %w", err)
	}
	if id, err := res.LastInsertId(); err == nil {
		rec.ID = id
	}
	return nil
}

// List returns matching history entries ordered newest first.
func (r *HistoryRepository) List(ctx context.Context, filter HistoryFilter) ([]CleanupRecord, error) {
	var conds []string
	var args []any

	if !filter.IncludeDryRun {
		conds = append(conds, "dry_run = 0")
	}
	if filter.ResourceType != "" {
		conds = append(conds, "resource_type = ?")
		args = append(args, filter.ResourceType)
	}

	query := `
		SELECT id, executed_at, resource_type, resource_id, resource_name,
		       action, reason, size_bytes, dry_run, status, error_message
		FROM cleanup_history
	`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY id DESC"

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	query += " LIMIT ?"
	args = append(args, limit)

	var rows []historyRow
	if err := r.store.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("history list: %w", err)
	}

	out := make([]CleanupRecord, 0, len(rows))
	for _, row := range rows {
		rec, err := row.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// Summary aggregates cleanup counts and reclaimed bytes.
func (r *HistoryRepository) Summary(ctx context.Context, includeDryRun bool) (*HistoryStats, error) {
	query := `
		SELECT
			COUNT(*) AS total_count,
			COALESCE(SUM(CASE WHEN status = 'success' THEN 1 ELSE 0 END), 0) AS success_count,
			COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0) AS failed_count,
			COALESCE(SUM(CASE WHEN status = 'success' THEN size_bytes ELSE 0 END), 0) AS total_reclaimed_bytes
		FROM cleanup_history
	`
	if !includeDryRun {
		query += " WHERE dry_run = 0"
	}

	var row struct {
		TotalCount          int64 `db:"total_count"`
		SuccessCount        int64 `db:"success_count"`
		FailedCount         int64 `db:"failed_count"`
		TotalReclaimedBytes int64 `db:"total_reclaimed_bytes"`
	}
	if err := r.store.GetContext(ctx, &row, query); err != nil {
		return nil, fmt.Errorf("history summary: %w", err)
	}

	return &HistoryStats{
		TotalCount:          row.TotalCount,
		SuccessCount:        row.SuccessCount,
		FailedCount:         row.FailedCount,
		TotalReclaimedBytes: row.TotalReclaimedBytes,
	}, nil
}
