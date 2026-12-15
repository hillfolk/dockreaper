package reaper

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hillfolk/dockreaper/app/config"
	"github.com/hillfolk/dockreaper/app/docker"
	"github.com/hillfolk/dockreaper/app/notify"
	"github.com/hillfolk/dockreaper/app/policy"
	"github.com/hillfolk/dockreaper/app/store"
	"github.com/hillfolk/dockreaper/internal/progress"
)

type mockDockerClient struct {
	mu sync.Mutex

	containers []docker.ContainerSummary
	inspects   map[string]*docker.ContainerInspect
	stats      map[string]*docker.ContainerStats
	images     []docker.ImageSummary
	networks   []docker.NetworkSummary
	buildCache []docker.BuildCacheRecord

	stoppedContainers []string
	removedContainers []string
	removedImages     []string
	removedNetworks   []string
	prunedBuildCache  bool
	pruneReclaimed    int64
}

func (m *mockDockerClient) Ping(context.Context) (string, error) { return "1.45", nil }

func (m *mockDockerClient) ListContainers(context.Context, bool) ([]docker.ContainerSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.ContainerSummary, len(m.containers))
	copy(out, m.containers)
	return out, nil
}

func (m *mockDockerClient) InspectContainer(_ context.Context, id string) (*docker.ContainerInspect, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if insp, ok := m.inspects[id]; ok {
		return insp, nil
	}
	return &docker.ContainerInspect{ID: id}, nil
}

func (m *mockDockerClient) ContainerStats(_ context.Context, id string) (*docker.ContainerStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st, ok := m.stats[id]; ok {
		return st, nil
	}
	return &docker.ContainerStats{}, nil
}

func (m *mockDockerClient) StopContainer(_ context.Context, id string, _ int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stoppedContainers = append(m.stoppedContainers, id)
	return nil
}

func (m *mockDockerClient) RemoveContainer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removedContainers = append(m.removedContainers, id)
	return nil
}

func (m *mockDockerClient) ListImages(context.Context) ([]docker.ImageSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.ImageSummary, len(m.images))
	copy(out, m.images)
	return out, nil
}

func (m *mockDockerClient) RemoveImage(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removedImages = append(m.removedImages, id)
	return nil
}

func (m *mockDockerClient) ListNetworks(context.Context) ([]docker.NetworkSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.NetworkSummary, len(m.networks))
	copy(out, m.networks)
	return out, nil
}

func (m *mockDockerClient) RemoveNetwork(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removedNetworks = append(m.removedNetworks, id)
	return nil
}

func (m *mockDockerClient) BuildCacheUsage(context.Context) ([]docker.BuildCacheRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.BuildCacheRecord, len(m.buildCache))
	copy(out, m.buildCache)
	return out, nil
}

func (m *mockDockerClient) PruneBuildCache(context.Context, docker.BuildCachePruneOptions) (*docker.BuildCachePruneResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prunedBuildCache = true
	return &docker.BuildCachePruneResult{SpaceReclaimed: m.pruneReclaimed}, nil
}

func (m *mockDockerClient) WatchEvents(ctx context.Context) (<-chan docker.Event, <-chan error) {
	evCh := make(chan docker.Event)
	errCh := make(chan error)
	go func() {
		<-ctx.Done()
		close(evCh)
		close(errCh)
	}()
	return evCh, errCh
}

type mockNotifier struct {
	mu      sync.Mutex
	reports []notify.Report
}

func (n *mockNotifier) Notify(_ context.Context, report notify.Report) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.reports = append(n.reports, report)
	return nil
}

func makeStats(cpuPercent float64, netBytes, blkBytes uint64) *docker.ContainerStats {
	st := &docker.ContainerStats{
		Networks: map[string]docker.NetworkStats{
			"eth0": {RxBytes: netBytes, TxBytes: 0},
		},
		BlkioStats: docker.BlkioStats{
			IoServiceBytesRecursive: []docker.BlkioStatEntry{
				{Op: "Read", Value: blkBytes},
			},
		},
	}
	st.CPUStats.OnlineCPUs = 1
	st.PreCPUStats.SystemUsage = 1000
	st.CPUStats.SystemUsage = 2000
	st.PreCPUStats.CPUUsage.TotalUsage = 1000
	st.CPUStats.CPUUsage.TotalUsage = 1000 + uint64(cpuPercent*10)
	return st
}

func newTestService(t *testing.T, cfg *config.Config, dc *mockDockerClient) (*Service, *store.Store, *mockNotifier, *time.Time) {
	t.Helper()
	st, err := store.Connect(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	require.NoError(t, st.EnsureSchema(context.Background()))

	pol, err := policy.NewEvaluatorWithHostname(cfg.Exclude, "self-host")
	require.NoError(t, err)

	notif := &mockNotifier{}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	svc := NewService(
		cfg,
		dc,
		store.NewTrackerRepository(st),
		store.NewHistoryRepository(st),
		pol,
		notif,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	svc.SetClock(func() time.Time { return now })
	return svc, st, notif, &now
}

func TestStoppedContainersAndKeywordProtection(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Containers.UnusedAfter = config.Duration(72 * time.Hour)
	cfg.Exclude.Keywords = []string{"postgres", "redis"}
	cfg.Images.Enabled = false
	cfg.Networks.Enabled = false
	cfg.BuildCache.Enabled = false

	baseTime := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	dc := &mockDockerClient{
		containers: []docker.ContainerSummary{
			{ID: "c-old", Names: []string{"/old-job"}, Image: "alpine:3.20", State: "exited", SizeRw: 1000},
			{ID: "c-recent", Names: []string{"/recent-job"}, Image: "alpine:3.20", State: "exited", SizeRw: 1000},
			{ID: "c-pg", Names: []string{"/app-postgres-1"}, Image: "postgres:16", State: "exited", SizeRw: 5000},
			{ID: "c-lbl", Names: []string{"/labeled-job"}, Image: "alpine:3.20", State: "exited", Labels: map[string]string{"dockreaper.keep": "true"}},
		},
		inspects: map[string]*docker.ContainerInspect{
			"c-old":    {ID: "c-old"},
			"c-recent": {ID: "c-recent"},
			"c-pg":     {ID: "c-pg"},
			"c-lbl":    {ID: "c-lbl"},
		},
	}
	dc.inspects["c-old"].State.FinishedAt = baseTime.Add(-80 * time.Hour).Format(time.RFC3339)
	dc.inspects["c-recent"].State.FinishedAt = baseTime.Add(-12 * time.Hour).Format(time.RFC3339)
	dc.inspects["c-pg"].State.FinishedAt = baseTime.Add(-200 * time.Hour).Format(time.RFC3339)
	dc.inspects["c-lbl"].State.FinishedAt = baseTime.Add(-200 * time.Hour).Format(time.RFC3339)

	svc, _, notif, _ := newTestService(t, cfg, dc)
	ctx := context.Background()

	scan, err := svc.Scan(ctx)
	require.NoError(t, err)

	require.Len(t, scan.Candidates, 1)
	assert.Equal(t, "c-old", scan.Candidates[0].ID)
	assert.Equal(t, TypeContainer, scan.Candidates[0].ResourceType)
	assert.Len(t, scan.Protected, 2)

	clean, err := svc.Execute(ctx, scan, false, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, clean.RemovedCount)
	assert.Equal(t, []string{"c-old"}, dc.removedContainers)
	assert.Len(t, notif.reports, 1)
}

func TestIdleRunningContainersMultiTickAndActivityReset(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Containers.Enabled = false
	cfg.Images.Enabled = false
	cfg.Networks.Enabled = false
	cfg.BuildCache.Enabled = false
	cfg.IdleContainers.IdleAfter = config.Duration(24 * time.Hour)
	cfg.IdleContainers.MaxCPUPercent = 1.0
	cfg.IdleContainers.MaxNetworkBytesDelta = config.ByteSize(1024)
	cfg.IdleContainers.MaxBlockIOBytesDelta = config.ByteSize(1024)
	cfg.Exclude.Keywords = []string{"redis"}

	startTime := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	dc := &mockDockerClient{
		containers: []docker.ContainerSummary{
			{ID: "c-idle", Names: []string{"/idle-worker"}, Image: "busybox:latest", State: "running", SizeRw: 2048},
			{ID: "c-busy", Names: []string{"/busy-worker"}, Image: "busybox:latest", State: "running", SizeRw: 2048},
			{ID: "c-redis", Names: []string{"/cache-1"}, Image: "redis:7", State: "running", SizeRw: 2048},
		},
		inspects: map[string]*docker.ContainerInspect{
			"c-idle":  {ID: "c-idle"},
			"c-busy":  {ID: "c-busy"},
			"c-redis": {ID: "c-redis"},
		},
		stats: map[string]*docker.ContainerStats{
			"c-idle": makeStats(0.1, 1000, 1000),
			"c-busy": makeStats(0.1, 1000, 1000),
		},
	}
	dc.inspects["c-idle"].State.StartedAt = startTime.Format(time.RFC3339)
	dc.inspects["c-busy"].State.StartedAt = startTime.Format(time.RFC3339)
	dc.inspects["c-redis"].State.StartedAt = startTime.Format(time.RFC3339)

	svc, _, _, now := newTestService(t, cfg, dc)
	ctx := context.Background()

	// Tick 1: first observation starts baseline, must NOT mark anything idle-eligible yet.
	scan1, err := svc.Scan(ctx)
	require.NoError(t, err)
	assert.Empty(t, scan1.Candidates)
	assert.Len(t, scan1.Protected, 1) // redis protected

	// Tick 2 (+12h): idle continues, busy container sees network spike.
	*now = now.Add(12 * time.Hour)
	dc.stats["c-idle"] = makeStats(0.2, 1200, 1100)  // +200B net, +100B blk -> idle
	dc.stats["c-busy"] = makeStats(0.2, 50000, 1100) // +49KB net -> active!
	scan2, err := svc.Scan(ctx)
	require.NoError(t, err)
	assert.Empty(t, scan2.Candidates)

	// Tick 3 (+25h from Tick 1): c-idle exceeded 24h idle threshold, c-busy only 13h since reset.
	*now = now.Add(13 * time.Hour)
	dc.stats["c-idle"] = makeStats(0.1, 1400, 1200)
	dc.stats["c-busy"] = makeStats(0.1, 50100, 1200)
	scan3, err := svc.Scan(ctx)
	require.NoError(t, err)

	require.Len(t, scan3.Candidates, 1)
	assert.Equal(t, "c-idle", scan3.Candidates[0].ID)
	assert.Equal(t, TypeIdleContainer, scan3.Candidates[0].ResourceType)
	assert.Equal(t, ActionStop, scan3.Candidates[0].Action)

	clean, err := svc.Execute(ctx, scan3, false, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, clean.StoppedCount)
	assert.Equal(t, []string{"c-idle"}, dc.stoppedContainers)
	assert.Empty(t, dc.removedContainers)
}

func TestIdleContainerCounterResetAndEventReset(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Containers.Enabled = false
	cfg.Images.Enabled = false
	cfg.Networks.Enabled = false
	cfg.BuildCache.Enabled = false
	cfg.IdleContainers.IdleAfter = config.Duration(10 * time.Hour)
	cfg.IdleContainers.Action = config.IdleActionStopAndRemove

	dc := &mockDockerClient{
		containers: []docker.ContainerSummary{
			{ID: "c-rst", Names: []string{"/restarted"}, Image: "alpine", State: "running", SizeRw: 500},
			{ID: "c-ev", Names: []string{"/execed"}, Image: "alpine", State: "running", SizeRw: 500},
		},
		inspects: map[string]*docker.ContainerInspect{
			"c-rst": {ID: "c-rst"},
			"c-ev":  {ID: "c-ev"},
		},
		stats: map[string]*docker.ContainerStats{
			"c-rst": makeStats(0.1, 5000, 5000),
			"c-ev":  makeStats(0.1, 5000, 5000),
		},
	}

	svc, _, _, now := newTestService(t, cfg, dc)
	ctx := context.Background()

	// Tick 1
	_, err := svc.Scan(ctx)
	require.NoError(t, err)

	// Simulate counter reset on c-rst (container restarted) and interactive exec on c-ev.
	*now = now.Add(6 * time.Hour)
	dc.stats["c-rst"] = makeStats(0.1, 100, 100) // < previous 5000 -> resets baseline!
	require.NoError(t, svc.tracker.MarkContainerActive(ctx, "c-ev", *now))

	// Tick 2 at +11h from Tick 1 (only 5h since reset/event): neither should be eligible.
	*now = now.Add(5 * time.Hour)
	dc.stats["c-rst"] = makeStats(0.1, 200, 200)
	dc.stats["c-ev"] = makeStats(0.1, 5100, 5100)
	scan2, err := svc.Scan(ctx)
	require.NoError(t, err)
	assert.Empty(t, scan2.Candidates)

	// Tick 3 at +18h from reset (> 10h): both eligible for stop_and_remove.
	*now = now.Add(13 * time.Hour)
	dc.stats["c-rst"] = makeStats(0.1, 300, 300)
	dc.stats["c-ev"] = makeStats(0.1, 5200, 5200)
	scan3, err := svc.Scan(ctx)
	require.NoError(t, err)
	require.Len(t, scan3.Candidates, 2)

	clean, err := svc.Execute(ctx, scan3, false, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, clean.StoppedCount)
	assert.Equal(t, 2, clean.RemovedCount)
	assert.Equal(t, int64(1000), clean.ReclaimedBytes)
}

func TestImagesNetworksBuildCacheAndDryRun(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Containers.Enabled = false
	cfg.IdleContainers.Enabled = false
	cfg.Images.UnusedAfter = config.Duration(7 * 24 * time.Hour)
	cfg.Networks.UnusedAfter = config.Duration(72 * time.Hour)
	cfg.BuildCache.UnusedAfter = config.Duration(48 * time.Hour)

	base := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	dc := &mockDockerClient{
		containers: []docker.ContainerSummary{
			{ID: "c1", Names: []string{"/web"}, ImageID: "img-used", State: "running"},
		},
		images: []docker.ImageSummary{
			// img-used was created long ago, currently referenced by c1.
			{ID: "img-used", RepoTags: []string{"web:v1"}, Created: base.Add(-30 * 24 * time.Hour).Unix(), Size: 10_000},
			// img-unused was created 10 days ago and never used.
			{ID: "img-unused", RepoTags: []string{"old:v1"}, Created: base.Add(-10 * 24 * time.Hour).Unix(), Size: 20_000},
		},
		networks: []docker.NetworkSummary{
			{ID: "n-bridge", Name: "bridge", Created: base.Add(-100 * 24 * time.Hour).Format(time.RFC3339)},
			{ID: "n-unused", Name: "stale-net", Created: base.Add(-5 * 24 * time.Hour).Format(time.RFC3339)},
		},
		buildCache: []docker.BuildCacheRecord{
			{ID: "bc1", InUse: false, Size: 5000, LastUsedAt: base.Add(-72 * time.Hour).Format(time.RFC3339)},
			{ID: "bc2", InUse: true, Size: 9999, LastUsedAt: base.Add(-72 * time.Hour).Format(time.RFC3339)},
		},
		pruneReclaimed: 5000,
	}

	svc, st, _, now := newTestService(t, cfg, dc)
	ctx := context.Background()

	// Tick 1: img-used is in use; img-unused, n-unused, build-cache are candidates.
	scan1, err := svc.Scan(ctx)
	require.NoError(t, err)
	assert.Len(t, scan1.Candidates, 3)
	assert.Len(t, scan1.Protected, 1) // bridge

	// Dry-run via CleanHandler with RecordingReporter: zero mutations in Docker!
	handler := NewCleanHandler(svc, true)
	rec := progress.NewRecordingReporter()
	require.NoError(t, handler.Handle(ctx, rec))
	assert.Equal(t, 1, rec.Count(progress.KindDone))
	assert.GreaterOrEqual(t, rec.Count(progress.KindStart), 2)
	assert.Empty(t, dc.removedImages)
	assert.Empty(t, dc.removedNetworks)
	assert.False(t, dc.prunedBuildCache)

	hist, err := store.NewHistoryRepository(st).List(ctx, store.HistoryFilter{IncludeDryRun: true})
	require.NoError(t, err)
	assert.Len(t, hist, 3)
	assert.True(t, hist[0].DryRun)

	// Container c1 disappears on Tick 2 -> img-used starts unused_since = Tick 2 (NOT Created -30d).
	dc.containers = nil
	*now = now.Add(time.Hour)
	scan2, err := svc.Scan(ctx)
	require.NoError(t, err)
	for _, cand := range scan2.Candidates {
		assert.NotEqual(t, "img-used", cand.ID)
	}

	// Advance past 7d from Tick 2 -> img-used becomes eligible and gets removed.
	*now = now.Add(8 * 24 * time.Hour)
	scan3, err := svc.Scan(ctx)
	require.NoError(t, err)
	var foundUsed bool
	for _, cand := range scan3.Candidates {
		if cand.ID == "img-used" {
			foundUsed = true
		}
	}
	assert.True(t, foundUsed)

	_, err = svc.Execute(ctx, scan3, false, nil)
	require.NoError(t, err)
	assert.Contains(t, dc.removedImages, "img-used")
	assert.Contains(t, dc.removedNetworks, "n-unused")
	assert.True(t, dc.prunedBuildCache)
}
