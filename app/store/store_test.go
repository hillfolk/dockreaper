package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Connect(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.EnsureSchema(context.Background()))
	return s
}

func TestConnectFileCreatesParentDir(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "dir", "dockreaper.db")
	s, err := Connect(dbPath)
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	require.NoError(t, s.EnsureSchema(context.Background()))
}

func TestTrackerRepositoryLifecycle(t *testing.T) {
	s := openTestStore(t)
	repo := NewTrackerRepository(s)
	ctx := context.Background()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	idleSince := now.Add(-2 * time.Hour)

	missing, err := repo.Get(ctx, "container", "c1")
	require.NoError(t, err)
	assert.Nil(t, missing)

	res := &TrackedResource{
		ID:             "c1",
		ResourceType:   "container",
		Name:           "api-worker",
		Image:          "myorg/api:latest",
		State:          "running",
		SizeBytes:      1024,
		FirstSeenAt:    now.Add(-5 * time.Hour),
		LastSeenAt:     now,
		IdleSince:      &idleSince,
		LastCPUPercent: 0.25,
		LastNetBytes:   1200,
		LastBlkBytes:   400,
	}
	require.NoError(t, repo.Upsert(ctx, res))

	got, err := repo.Get(ctx, "container", "c1")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "api-worker", got.Name)
	require.NotNil(t, got.IdleSince)
	assert.Equal(t, idleSince, *got.IdleSince)
	assert.Equal(t, uint64(1200), got.LastNetBytes)

	// Mark active clears idle_since and preserves first_seen_at.
	activeAt := now.Add(10 * time.Minute)
	require.NoError(t, repo.MarkContainerActive(ctx, "c1", activeAt))

	got, err = repo.Get(ctx, "container", "c1")
	require.NoError(t, err)
	assert.Nil(t, got.IdleSince)
	require.NotNil(t, got.LastActiveAt)
	assert.Equal(t, activeAt, *got.LastActiveAt)
	assert.Equal(t, now.Add(-5*time.Hour), got.FirstSeenAt)

	// Add a second container and prune c1.
	require.NoError(t, repo.Upsert(ctx, &TrackedResource{
		ID:           "c2",
		ResourceType: "container",
		Name:         "worker-2",
		State:        "exited",
		FirstSeenAt:  now,
		LastSeenAt:   now,
	}))
	list, err := repo.List(ctx, "container")
	require.NoError(t, err)
	assert.Len(t, list, 2)

	require.NoError(t, repo.PruneStale(ctx, "container", map[string]struct{}{"c2": {}}))
	list, err = repo.List(ctx, "container")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "c2", list[0].ID)

	require.NoError(t, repo.Delete(ctx, "container", "c2"))
	list, err = repo.List(ctx, "")
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestHistoryRepositoryLifecycle(t *testing.T) {
	s := openTestStore(t)
	repo := NewHistoryRepository(s)
	ctx := context.Background()

	t1 := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Insert(ctx, &CleanupRecord{
		ExecutedAt:   t1,
		ResourceType: "image",
		ResourceID:   "img1",
		ResourceName: "old:v1",
		Action:       "remove",
		Reason:       "unused for 8d",
		SizeBytes:    2048,
		DryRun:       false,
		Status:       "success",
	}))
	require.NoError(t, repo.Insert(ctx, &CleanupRecord{
		ExecutedAt:   t1.Add(time.Minute),
		ResourceType: "container",
		ResourceID:   "c1",
		ResourceName: "old-c",
		Action:       "remove",
		Reason:       "dry-run preview",
		SizeBytes:    4096,
		DryRun:       true,
		Status:       "success",
	}))
	require.NoError(t, repo.Insert(ctx, &CleanupRecord{
		ExecutedAt:   t1.Add(2 * time.Minute),
		ResourceType: "network",
		ResourceID:   "net1",
		ResourceName: "old-net",
		Action:       "remove",
		Reason:       "unused for 4d",
		DryRun:       false,
		Status:       "failed",
		ErrorMessage: "network has active endpoints",
	}))

	liveOnly, err := repo.List(ctx, HistoryFilter{Limit: 10, IncludeDryRun: false})
	require.NoError(t, err)
	require.Len(t, liveOnly, 2)
	assert.Equal(t, "network", liveOnly[0].ResourceType)

	withDry, err := repo.List(ctx, HistoryFilter{Limit: 10, IncludeDryRun: true})
	require.NoError(t, err)
	assert.Len(t, withDry, 3)

	stats, err := repo.Summary(ctx, false)
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.TotalCount)
	assert.Equal(t, int64(1), stats.SuccessCount)
	assert.Equal(t, int64(1), stats.FailedCount)
	assert.Equal(t, int64(2048), stats.TotalReclaimedBytes)
}

func TestStoreConcurrentAccess(t *testing.T) {
	s := openTestStore(t)
	tracker := NewTrackerRepository(s)
	ctx := context.Background()
	now := time.Now().UTC()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := string(rune('a' + idx))
			_ = tracker.Upsert(ctx, &TrackedResource{
				ID:           id,
				ResourceType: "image",
				Name:         "img-" + id,
				FirstSeenAt:  now,
				LastSeenAt:   now,
			})
		}(i)
	}
	wg.Wait()

	items, err := tracker.List(ctx, "image")
	require.NoError(t, err)
	assert.Len(t, items, 8)
}
