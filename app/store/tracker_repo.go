package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// TrackedResource records observation timestamps and activity counters for a
// Docker container, image, or network across polling cycles.
type TrackedResource struct {
	ID             string
	ResourceType   string
	Name           string
	Image          string
	State          string
	SizeBytes      int64
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
	LastUsedAt     *time.Time
	UnusedSince    *time.Time
	IdleSince      *time.Time
	LastActiveAt   *time.Time
	LastCPUPercent float64
	LastNetBytes   uint64
	LastBlkBytes   uint64
}

type trackedRow struct {
	ID             string         `db:"id"`
	ResourceType   string         `db:"resource_type"`
	Name           string         `db:"name"`
	Image          string         `db:"image"`
	State          string         `db:"state"`
	SizeBytes      int64          `db:"size_bytes"`
	FirstSeenAt    string         `db:"first_seen_at"`
	LastSeenAt     string         `db:"last_seen_at"`
	LastUsedAt     sql.NullString `db:"last_used_at"`
	UnusedSince    sql.NullString `db:"unused_since"`
	IdleSince      sql.NullString `db:"idle_since"`
	LastActiveAt   sql.NullString `db:"last_active_at"`
	LastCPUPercent float64        `db:"last_cpu_percent"`
	LastNetBytes   int64          `db:"last_net_bytes"`
	LastBlkBytes   int64          `db:"last_blk_bytes"`
}

func (r trackedRow) toDomain() (TrackedResource, error) {
	firstSeen, err := parseTime(r.FirstSeenAt)
	if err != nil {
		return TrackedResource{}, err
	}
	lastSeen, err := parseTime(r.LastSeenAt)
	if err != nil {
		return TrackedResource{}, err
	}
	lastUsed, err := parseNullTime(r.LastUsedAt)
	if err != nil {
		return TrackedResource{}, err
	}
	unusedSince, err := parseNullTime(r.UnusedSince)
	if err != nil {
		return TrackedResource{}, err
	}
	idleSince, err := parseNullTime(r.IdleSince)
	if err != nil {
		return TrackedResource{}, err
	}
	lastActive, err := parseNullTime(r.LastActiveAt)
	if err != nil {
		return TrackedResource{}, err
	}

	var netBytes, blkBytes uint64
	if r.LastNetBytes > 0 {
		netBytes = uint64(r.LastNetBytes)
	}
	if r.LastBlkBytes > 0 {
		blkBytes = uint64(r.LastBlkBytes)
	}

	return TrackedResource{
		ID:             r.ID,
		ResourceType:   r.ResourceType,
		Name:           r.Name,
		Image:          r.Image,
		State:          r.State,
		SizeBytes:      r.SizeBytes,
		FirstSeenAt:    firstSeen,
		LastSeenAt:     lastSeen,
		LastUsedAt:     lastUsed,
		UnusedSince:    unusedSince,
		IdleSince:      idleSince,
		LastActiveAt:   lastActive,
		LastCPUPercent: r.LastCPUPercent,
		LastNetBytes:   netBytes,
		LastBlkBytes:   blkBytes,
	}, nil
}

// TrackerRepository manages the tracked_resources table.
type TrackerRepository struct {
	store *Store
}

// NewTrackerRepository constructs a TrackerRepository.
func NewTrackerRepository(s *Store) *TrackerRepository {
	return &TrackerRepository{store: s}
}

// Get retrieves a tracked resource by (resourceType, id). Returns (nil, nil) when absent.
func (r *TrackerRepository) Get(ctx context.Context, resourceType, id string) (*TrackedResource, error) {
	var row trackedRow
	err := r.store.GetContext(ctx, &row, `
		SELECT id, resource_type, name, image, state, size_bytes,
		       first_seen_at, last_seen_at, last_used_at, unused_since,
		       idle_since, last_active_at, last_cpu_percent, last_net_bytes, last_blk_bytes
		FROM tracked_resources
		WHERE resource_type = ? AND id = ?
	`, resourceType, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tracker get %s/%s: %w", resourceType, id, err)
	}
	res, err := row.toDomain()
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// Upsert inserts or updates a tracked resource while preserving first_seen_at.
func (r *TrackerRepository) Upsert(ctx context.Context, res *TrackedResource) error {
	if res.FirstSeenAt.IsZero() {
		res.FirstSeenAt = res.LastSeenAt
	}
	_, err := r.store.ExecContext(ctx, `
		INSERT INTO tracked_resources (
			id, resource_type, name, image, state, size_bytes,
			first_seen_at, last_seen_at, last_used_at, unused_since,
			idle_since, last_active_at, last_cpu_percent, last_net_bytes, last_blk_bytes
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (resource_type, id) DO UPDATE SET
			name             = excluded.name,
			image            = excluded.image,
			state            = excluded.state,
			size_bytes       = excluded.size_bytes,
			last_seen_at     = excluded.last_seen_at,
			last_used_at     = excluded.last_used_at,
			unused_since     = excluded.unused_since,
			idle_since       = excluded.idle_since,
			last_active_at   = excluded.last_active_at,
			last_cpu_percent = excluded.last_cpu_percent,
			last_net_bytes   = excluded.last_net_bytes,
			last_blk_bytes   = excluded.last_blk_bytes
	`,
		res.ID,
		res.ResourceType,
		res.Name,
		res.Image,
		res.State,
		res.SizeBytes,
		formatTime(res.FirstSeenAt),
		formatTime(res.LastSeenAt),
		formatNullTime(res.LastUsedAt),
		formatNullTime(res.UnusedSince),
		formatNullTime(res.IdleSince),
		formatNullTime(res.LastActiveAt),
		res.LastCPUPercent,
		int64(res.LastNetBytes),
		int64(res.LastBlkBytes),
	)
	if err != nil {
		return fmt.Errorf("tracker upsert %s/%s: %w", res.ResourceType, res.ID, err)
	}
	return nil
}

// MarkContainerActive clears idle_since and updates last_active_at and last_used_at
// when an interactive Docker event is observed for a container.
func (r *TrackerRepository) MarkContainerActive(ctx context.Context, id string, at time.Time) error {
	ts := formatTime(at)
	_, err := r.store.ExecContext(ctx, `
		UPDATE tracked_resources
		SET idle_since = NULL,
		    last_active_at = ?,
		    last_used_at = ?
		WHERE resource_type = 'container' AND id = ?
	`, ts, ts, id)
	if err != nil {
		return fmt.Errorf("tracker mark active %s: %w", id, err)
	}
	return nil
}

// List returns tracked resources, optionally filtered by resourceType.
func (r *TrackerRepository) List(ctx context.Context, resourceType string) ([]TrackedResource, error) {
	query := `
		SELECT id, resource_type, name, image, state, size_bytes,
		       first_seen_at, last_seen_at, last_used_at, unused_since,
		       idle_since, last_active_at, last_cpu_percent, last_net_bytes, last_blk_bytes
		FROM tracked_resources
	`
	var args []any
	if resourceType != "" {
		query += ` WHERE resource_type = ?`
		args = append(args, resourceType)
	}
	query += ` ORDER BY resource_type ASC, name ASC, id ASC`

	var rows []trackedRow
	if err := r.store.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("tracker list: %w", err)
	}

	out := make([]TrackedResource, 0, len(rows))
	for _, row := range rows {
		d, err := row.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// Delete removes a single tracked resource row.
func (r *TrackerRepository) Delete(ctx context.Context, resourceType, id string) error {
	_, err := r.store.ExecContext(ctx, `
		DELETE FROM tracked_resources WHERE resource_type = ? AND id = ?
	`, resourceType, id)
	if err != nil {
		return fmt.Errorf("tracker delete %s/%s: %w", resourceType, id, err)
	}
	return nil
}

// PruneStale removes tracked rows of resourceType whose IDs are no longer in keepIDs.
func (r *TrackerRepository) PruneStale(ctx context.Context, resourceType string, keepIDs map[string]struct{}) error {
	var existing []string
	if err := r.store.SelectContext(ctx, &existing, `
		SELECT id FROM tracked_resources WHERE resource_type = ?
	`, resourceType); err != nil {
		return fmt.Errorf("tracker prune select %s: %w", resourceType, err)
	}

	var stale []string
	for _, id := range existing {
		if _, ok := keepIDs[id]; !ok {
			stale = append(stale, id)
		}
	}
	if len(stale) == 0 {
		return nil
	}

	tx, err := r.store.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tracker prune begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PreparexContext(ctx, `DELETE FROM tracked_resources WHERE resource_type = ? AND id = ?`)
	if err != nil {
		return fmt.Errorf("tracker prune prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, id := range stale {
		if _, err := stmt.ExecContext(ctx, resourceType, id); err != nil {
			return fmt.Errorf("tracker prune delete %s/%s: %w", resourceType, id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tracker prune commit: %w", err)
	}
	return nil
}
