package reaper

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hillfolk/dockreaper/app/config"
	"github.com/hillfolk/dockreaper/app/docker"
	"github.com/hillfolk/dockreaper/app/notify"
	"github.com/hillfolk/dockreaper/app/policy"
	"github.com/hillfolk/dockreaper/app/store"
	"github.com/hillfolk/dockreaper/internal/progress"
)

const (
	storeTypeContainer = "container"
	storeTypeImage     = "image"
	storeTypeNetwork   = "network"
)

var activeContainerEvents = map[string]struct{}{
	"start":      {},
	"restart":    {},
	"unpause":    {},
	"exec_start": {},
	"attach":     {},
	"top":        {},
}

// Service coordinates Docker inspection, SQLite state tracking, policy
// evaluation, resource cleanup, and webhook notifications.
type Service struct {
	cfg      *config.Config
	docker   docker.Client
	tracker  *store.TrackerRepository
	history  *store.HistoryRepository
	policy   *policy.Evaluator
	notifier notify.Notifier
	logger   *slog.Logger
	now      func() time.Time
}

// NewService constructs a Service with its required dependencies.
func NewService(
	cfg *config.Config,
	dc docker.Client,
	tracker *store.TrackerRepository,
	history *store.HistoryRepository,
	pol *policy.Evaluator,
	notifier notify.Notifier,
	logger *slog.Logger,
) *Service {
	if notifier == nil {
		notifier = notify.NoopNotifier{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		cfg:      cfg,
		docker:   dc,
		tracker:  tracker,
		history:  history,
		policy:   pol,
		notifier: notifier,
		logger:   logger,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the time source (used for deterministic tests).
func (s *Service) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// Scan inspects Docker containers, images, networks, and build cache, updates
// tracked_resources in SQLite, and returns cleanup candidates without mutating
// any Docker state.
func (s *Service) Scan(ctx context.Context) (*ScanReport, error) {
	now := s.now().UTC()
	report := &ScanReport{
		ScannedAt:    now,
		CountsByType: make(map[string]int),
	}

	containers, err := s.docker.ListContainers(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	images, err := s.docker.ListImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("list images: %w", err)
	}
	networks, err := s.docker.ListNetworks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list networks: %w", err)
	}

	inUseImages := make(map[string]struct{}, len(containers))
	inUseNetworks := make(map[string]struct{})
	for _, c := range containers {
		if c.ImageID != "" {
			inUseImages[c.ImageID] = struct{}{}
		}
		for netName, ep := range c.NetworkSettings.Networks {
			if netName != "" {
				inUseNetworks[netName] = struct{}{}
			}
			if ep.NetworkID != "" {
				inUseNetworks[ep.NetworkID] = struct{}{}
			}
		}
	}
	for _, n := range networks {
		if len(n.Containers) > 0 {
			inUseNetworks[n.ID] = struct{}{}
			inUseNetworks[n.Name] = struct{}{}
		}
	}

	if err := s.scanContainers(ctx, now, containers, report); err != nil {
		return nil, err
	}
	if s.cfg.Images.Enabled {
		if err := s.scanImages(ctx, now, images, inUseImages, report); err != nil {
			return nil, err
		}
	}
	if s.cfg.Networks.Enabled {
		if err := s.scanNetworks(ctx, now, networks, inUseNetworks, report); err != nil {
			return nil, err
		}
	}
	if s.cfg.BuildCache.Enabled {
		if err := s.scanBuildCache(ctx, now, report); err != nil {
			return nil, err
		}
	}

	// Prune deleted Docker objects from tracked_resources so SQLite stays tidy.
	containerIDs := make(map[string]struct{}, len(containers))
	for _, c := range containers {
		containerIDs[c.ID] = struct{}{}
	}
	imageIDs := make(map[string]struct{}, len(images))
	for _, img := range images {
		imageIDs[img.ID] = struct{}{}
	}
	networkIDs := make(map[string]struct{}, len(networks))
	for _, n := range networks {
		networkIDs[n.ID] = struct{}{}
	}

	if err := s.tracker.PruneStale(ctx, storeTypeContainer, containerIDs); err != nil {
		return nil, err
	}
	if err := s.tracker.PruneStale(ctx, storeTypeImage, imageIDs); err != nil {
		return nil, err
	}
	if err := s.tracker.PruneStale(ctx, storeTypeNetwork, networkIDs); err != nil {
		return nil, err
	}

	for _, c := range report.Candidates {
		report.TotalReclaimableBytes += c.SizeBytes
		report.CountsByType[c.ResourceType]++
	}

	return report, nil
}

type runningContainerObservation struct {
	container docker.ContainerSummary
	name      string
	startedAt time.Time
	hasStart  bool
	sample    docker.ActivitySample
	err       error
}

func (s *Service) scanContainers(ctx context.Context, now time.Time, containers []docker.ContainerSummary, report *ScanReport) error {
	var running []docker.ContainerSummary

	for _, c := range containers {
		if err := ctx.Err(); err != nil {
			return err
		}
		names := normalizeContainerNames(c.Names, c.ID)
		primaryName := names[0]

		if excluded, reason := s.policy.CheckExclusion(policy.ResourceMeta{
			Type:   storeTypeContainer,
			ID:     c.ID,
			Names:  names,
			Image:  c.Image,
			Labels: c.Labels,
		}); excluded {
			report.Protected = append(report.Protected, ProtectedResource{
				ResourceType: storeTypeContainer,
				ID:           c.ID,
				Name:         primaryName,
				Reason:       reason,
			})
			continue
		}

		state := strings.ToLower(c.State)
		switch state {
		case "running":
			if s.cfg.IdleContainers.Enabled {
				running = append(running, c)
			}
		case "exited", "dead", "created":
			if s.cfg.Containers.Enabled {
				if err := s.scanStoppedContainer(ctx, now, c, primaryName, report); err != nil {
					return err
				}
			}
		}
	}

	if len(running) == 0 {
		return nil
	}

	observations := s.collectRunningObservations(ctx, running)
	for _, obs := range observations {
		if obs.err != nil {
			s.logger.Warn("failed to inspect running container stats", "container", obs.name, "error", obs.err)
			continue
		}
		if err := s.evaluateRunningContainer(ctx, now, obs, report); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) scanStoppedContainer(ctx context.Context, now time.Time, c docker.ContainerSummary, name string, report *ScanReport) error {
	unusedSince := time.Unix(c.Created, 0).UTC()
	insp, err := s.docker.InspectContainer(ctx, c.ID)
	if err != nil {
		s.logger.Warn("inspect stopped container failed; falling back to created time", "container", name, "error", err)
	} else if finishedAt, ok := docker.ParseDockerTimestamp(insp.State.FinishedAt); ok {
		unusedSince = finishedAt
	}

	size := c.SizeRw
	if size < 0 {
		size = 0
	}

	prev, err := s.tracker.Get(ctx, storeTypeContainer, c.ID)
	if err != nil {
		return err
	}
	firstSeen := now
	if prev != nil && !prev.FirstSeenAt.IsZero() {
		firstSeen = prev.FirstSeenAt
	}

	if err := s.tracker.Upsert(ctx, &store.TrackedResource{
		ID:           c.ID,
		ResourceType: storeTypeContainer,
		Name:         name,
		Image:        c.Image,
		State:        strings.ToLower(c.State),
		SizeBytes:    size,
		FirstSeenAt:  firstSeen,
		LastSeenAt:   now,
		UnusedSince:  &unusedSince,
		IdleSince:    nil,
	}); err != nil {
		return err
	}

	unusedFor := now.Sub(unusedSince)
	if unusedFor >= s.cfg.Containers.UnusedAfter.Std() {
		report.Candidates = append(report.Candidates, Candidate{
			ResourceType: TypeContainer,
			ID:           c.ID,
			Name:         name,
			Image:        c.Image,
			Action:       ActionRemove,
			Reason:       fmt.Sprintf("stopped for %s (>= %s)", formatDurationCompact(unusedFor), s.cfg.Containers.UnusedAfter),
			SizeBytes:    size,
			UnusedSince:  &unusedSince,
			UnusedFor:    unusedFor,
		})
	}
	return nil
}

func (s *Service) collectRunningObservations(ctx context.Context, running []docker.ContainerSummary) []runningContainerObservation {
	workers := s.cfg.Concurrency
	if workers <= 0 {
		workers = 4
	}
	if workers > len(running) {
		workers = len(running)
	}

	results := make([]runningContainerObservation, len(running))
	jobs := make(chan int, len(running))
	for i := range running {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				c := running[idx]
				name := normalizeContainerNames(c.Names, c.ID)[0]
				obs := runningContainerObservation{
					container: c,
					name:      name,
				}
				if insp, err := s.docker.InspectContainer(ctx, c.ID); err == nil {
					if startedAt, ok := docker.ParseDockerTimestamp(insp.State.StartedAt); ok {
						obs.startedAt = startedAt
						obs.hasStart = true
					}
				}
				stats, err := s.docker.ContainerStats(ctx, c.ID)
				if err != nil {
					obs.err = err
				} else {
					obs.sample = docker.CalculateActivity(stats)
				}
				results[idx] = obs
			}
		}()
	}
	wg.Wait()
	return results
}

func (s *Service) evaluateRunningContainer(ctx context.Context, now time.Time, obs runningContainerObservation, report *ScanReport) error {
	c := obs.container
	prev, err := s.tracker.Get(ctx, storeTypeContainer, c.ID)
	if err != nil {
		return err
	}

	firstSeen := now
	if prev != nil && !prev.FirstSeenAt.IsZero() {
		firstSeen = prev.FirstSeenAt
	}

	firstObservation := prev == nil ||
		prev.State != "running" ||
		obs.sample.NetworkBytes < prev.LastNetBytes ||
		obs.sample.BlockIOBytes < prev.LastBlkBytes

	var (
		netDelta     uint64
		blkDelta     uint64
		idleSince    *time.Time
		lastActiveAt *time.Time
	)

	if prev != nil {
		lastActiveAt = prev.LastActiveAt
	}

	if firstObservation {
		if obs.sample.CPUPercent <= s.cfg.IdleContainers.MaxCPUPercent {
			t := now
			idleSince = &t
		} else {
			t := now
			lastActiveAt = &t
		}
	} else {
		netDelta = obs.sample.NetworkBytes - prev.LastNetBytes
		blkDelta = obs.sample.BlockIOBytes - prev.LastBlkBytes

		isIdle := obs.sample.CPUPercent <= s.cfg.IdleContainers.MaxCPUPercent &&
			int64(netDelta) <= s.cfg.IdleContainers.MaxNetworkBytesDelta.Int64() &&
			int64(blkDelta) <= s.cfg.IdleContainers.MaxBlockIOBytesDelta.Int64()

		if isIdle {
			if prev.IdleSince != nil {
				t := *prev.IdleSince
				idleSince = &t
			} else {
				t := now
				idleSince = &t
			}
		} else {
			t := now
			lastActiveAt = &t
			idleSince = nil
		}
	}

	size := c.SizeRw
	if size < 0 {
		size = 0
	}

	lastUsed := now
	if err := s.tracker.Upsert(ctx, &store.TrackedResource{
		ID:             c.ID,
		ResourceType:   storeTypeContainer,
		Name:           obs.name,
		Image:          c.Image,
		State:          "running",
		SizeBytes:      size,
		FirstSeenAt:    firstSeen,
		LastSeenAt:     now,
		LastUsedAt:     &lastUsed,
		UnusedSince:    nil,
		IdleSince:      idleSince,
		LastActiveAt:   lastActiveAt,
		LastCPUPercent: obs.sample.CPUPercent,
		LastNetBytes:   obs.sample.NetworkBytes,
		LastBlkBytes:   obs.sample.BlockIOBytes,
	}); err != nil {
		return err
	}

	if firstObservation || idleSince == nil {
		return nil
	}

	idleFor := now.Sub(*idleSince)
	if idleFor < s.cfg.IdleContainers.IdleAfter.Std() {
		return nil
	}
	if obs.hasStart && now.Sub(obs.startedAt) < s.cfg.IdleContainers.IdleAfter.Std() {
		return nil
	}

	candidateSize := int64(0)
	if s.cfg.IdleContainers.Action == config.IdleActionStopAndRemove {
		candidateSize = size
	}

	report.Candidates = append(report.Candidates, Candidate{
		ResourceType: TypeIdleContainer,
		ID:           c.ID,
		Name:         obs.name,
		Image:        c.Image,
		Action:       s.cfg.IdleContainers.Action,
		Reason: fmt.Sprintf("idle for %s (>= %s; cpu=%.2f%%, net_delta=%s, blk_delta=%s)",
			formatDurationCompact(idleFor),
			s.cfg.IdleContainers.IdleAfter,
			obs.sample.CPUPercent,
			config.FormatBytes(int64(netDelta)),
			config.FormatBytes(int64(blkDelta)),
		),
		SizeBytes:   candidateSize,
		UnusedSince: idleSince,
		UnusedFor:   idleFor,
		CPUPercent:  obs.sample.CPUPercent,
		NetDelta:    netDelta,
		BlkDelta:    blkDelta,
	})
	return nil
}

func (s *Service) scanImages(ctx context.Context, now time.Time, images []docker.ImageSummary, inUse map[string]struct{}, report *ScanReport) error {
	for _, img := range images {
		if err := ctx.Err(); err != nil {
			return err
		}
		tags := nonEmptyStrings(img.RepoTags)
		displayName := shortID(img.ID)
		for _, tag := range tags {
			if tag != "<none>:<none>" {
				displayName = tag
				break
			}
		}

		if excluded, reason := s.policy.CheckExclusion(policy.ResourceMeta{
			Type:   storeTypeImage,
			ID:     img.ID,
			Names:  tags,
			Labels: img.Labels,
		}); excluded {
			report.Protected = append(report.Protected, ProtectedResource{
				ResourceType: storeTypeImage,
				ID:           img.ID,
				Name:         displayName,
				Reason:       reason,
			})
			continue
		}

		if s.cfg.Images.DanglingOnly && hasRealRepoTag(tags) {
			continue
		}

		prev, err := s.tracker.Get(ctx, storeTypeImage, img.ID)
		if err != nil {
			return err
		}
		firstSeen := now
		if prev != nil && !prev.FirstSeenAt.IsZero() {
			firstSeen = prev.FirstSeenAt
		}

		if _, used := inUse[img.ID]; used {
			lastUsed := now
			if err := s.tracker.Upsert(ctx, &store.TrackedResource{
				ID:           img.ID,
				ResourceType: storeTypeImage,
				Name:         displayName,
				State:        "in_use",
				SizeBytes:    img.Size,
				FirstSeenAt:  firstSeen,
				LastSeenAt:   now,
				LastUsedAt:   &lastUsed,
				UnusedSince:  nil,
			}); err != nil {
				return err
			}
			continue
		}

		var unusedSince time.Time
		switch {
		case prev != nil && prev.UnusedSince != nil:
			unusedSince = *prev.UnusedSince
		case prev != nil:
			unusedSince = now
		case s.cfg.Images.FallbackToCreated && img.Created > 0:
			unusedSince = time.Unix(img.Created, 0).UTC()
		default:
			unusedSince = now
		}

		var lastUsed *time.Time
		if prev != nil {
			lastUsed = prev.LastUsedAt
		}

		if err := s.tracker.Upsert(ctx, &store.TrackedResource{
			ID:           img.ID,
			ResourceType: storeTypeImage,
			Name:         displayName,
			State:        "unused",
			SizeBytes:    img.Size,
			FirstSeenAt:  firstSeen,
			LastSeenAt:   now,
			LastUsedAt:   lastUsed,
			UnusedSince:  &unusedSince,
		}); err != nil {
			return err
		}

		unusedFor := now.Sub(unusedSince)
		if unusedFor >= s.cfg.Images.UnusedAfter.Std() {
			report.Candidates = append(report.Candidates, Candidate{
				ResourceType: TypeImage,
				ID:           img.ID,
				Name:         displayName,
				Action:       ActionRemove,
				Reason:       fmt.Sprintf("unused for %s (>= %s)", formatDurationCompact(unusedFor), s.cfg.Images.UnusedAfter),
				SizeBytes:    img.Size,
				UnusedSince:  &unusedSince,
				UnusedFor:    unusedFor,
			})
		}
	}
	return nil
}

func (s *Service) scanNetworks(ctx context.Context, now time.Time, networks []docker.NetworkSummary, inUse map[string]struct{}, report *ScanReport) error {
	for _, net := range networks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if excluded, reason := s.policy.CheckExclusion(policy.ResourceMeta{
			Type:   storeTypeNetwork,
			ID:     net.ID,
			Names:  []string{net.Name},
			Labels: net.Labels,
		}); excluded {
			report.Protected = append(report.Protected, ProtectedResource{
				ResourceType: storeTypeNetwork,
				ID:           net.ID,
				Name:         net.Name,
				Reason:       reason,
			})
			continue
		}

		prev, err := s.tracker.Get(ctx, storeTypeNetwork, net.ID)
		if err != nil {
			return err
		}
		firstSeen := now
		if prev != nil && !prev.FirstSeenAt.IsZero() {
			firstSeen = prev.FirstSeenAt
		}

		_, idUsed := inUse[net.ID]
		_, nameUsed := inUse[net.Name]
		if idUsed || nameUsed || len(net.Containers) > 0 {
			lastUsed := now
			if err := s.tracker.Upsert(ctx, &store.TrackedResource{
				ID:           net.ID,
				ResourceType: storeTypeNetwork,
				Name:         net.Name,
				State:        "in_use",
				FirstSeenAt:  firstSeen,
				LastSeenAt:   now,
				LastUsedAt:   &lastUsed,
				UnusedSince:  nil,
			}); err != nil {
				return err
			}
			continue
		}

		var unusedSince time.Time
		switch {
		case prev != nil && prev.UnusedSince != nil:
			unusedSince = *prev.UnusedSince
		case prev != nil:
			unusedSince = now
		default:
			if s.cfg.Networks.FallbackToCreated {
				if createdAt, ok := docker.ParseDockerTimestamp(net.Created); ok {
					unusedSince = createdAt
				} else {
					unusedSince = now
				}
			} else {
				unusedSince = now
			}
		}

		var lastUsed *time.Time
		if prev != nil {
			lastUsed = prev.LastUsedAt
		}

		if err := s.tracker.Upsert(ctx, &store.TrackedResource{
			ID:           net.ID,
			ResourceType: storeTypeNetwork,
			Name:         net.Name,
			State:        "unused",
			FirstSeenAt:  firstSeen,
			LastSeenAt:   now,
			LastUsedAt:   lastUsed,
			UnusedSince:  &unusedSince,
		}); err != nil {
			return err
		}

		unusedFor := now.Sub(unusedSince)
		if unusedFor >= s.cfg.Networks.UnusedAfter.Std() {
			report.Candidates = append(report.Candidates, Candidate{
				ResourceType: TypeNetwork,
				ID:           net.ID,
				Name:         net.Name,
				Action:       ActionRemove,
				Reason:       fmt.Sprintf("unused for %s (>= %s)", formatDurationCompact(unusedFor), s.cfg.Networks.UnusedAfter),
				UnusedSince:  &unusedSince,
				UnusedFor:    unusedFor,
			})
		}
	}
	return nil
}

func (s *Service) scanBuildCache(ctx context.Context, now time.Time, report *ScanReport) error {
	records, err := s.docker.BuildCacheUsage(ctx)
	if err != nil {
		return fmt.Errorf("query build cache usage: %w", err)
	}

	var count int
	var totalSize int64
	var oldest time.Time

	for _, rec := range records {
		if rec.InUse {
			continue
		}
		refTime, ok := docker.ParseDockerTimestamp(rec.LastUsedAt)
		if !ok {
			refTime, ok = docker.ParseDockerTimestamp(rec.CreatedAt)
		}
		if !ok {
			continue
		}
		if now.Sub(refTime) >= s.cfg.BuildCache.UnusedAfter.Std() {
			count++
			if rec.Size > 0 {
				totalSize += rec.Size
			}
			if oldest.IsZero() || refTime.Before(oldest) {
				oldest = refTime
			}
		}
	}

	if count == 0 {
		return nil
	}

	var unusedSince *time.Time
	var unusedFor time.Duration
	if !oldest.IsZero() {
		unusedSince = &oldest
		unusedFor = now.Sub(oldest)
	}

	report.Candidates = append(report.Candidates, Candidate{
		ResourceType: TypeBuildCache,
		ID:           "build-cache",
		Name:         fmt.Sprintf("%d build cache entries", count),
		Action:       ActionPrune,
		Reason:       fmt.Sprintf("%d unused entries (>= %s)", count, s.cfg.BuildCache.UnusedAfter),
		SizeBytes:    totalSize,
		UnusedSince:  unusedSince,
		UnusedFor:    unusedFor,
	})
	return nil
}

// Execute carries out cleanup actions for all candidates in scan, records audit
// entries into SQLite, reports progress to r (if non-nil), and notifies webhooks.
func (s *Service) Execute(ctx context.Context, scan *ScanReport, dryRun bool, r progress.Reporter) (*CleanReport, error) {
	now := s.now().UTC()
	out := &CleanReport{
		ExecutedAt: now,
		DryRun:     dryRun,
	}

	if scan == nil || len(scan.Candidates) == 0 {
		return out, nil
	}

	phases := []struct {
		resourceType string
		label        string
	}{
		{TypeContainer, "Clean stopped containers"},
		{TypeIdleContainer, "Stop idle containers"},
		{TypeImage, "Clean unused images"},
		{TypeNetwork, "Clean unused networks"},
		{TypeBuildCache, "Prune build cache"},
	}

	grouped := make(map[string][]Candidate)
	for _, c := range scan.Candidates {
		grouped[c.ResourceType] = append(grouped[c.ResourceType], c)
	}

	for _, phase := range phases {
		items := grouped[phase.resourceType]
		if len(items) == 0 {
			continue
		}
		if r != nil {
			r.StartStep(phase.label, len(items))
		}

		for _, cand := range items {
			if err := ctx.Err(); err != nil {
				if r != nil {
					r.Fail(err)
				}
				return out, err
			}

			res := s.executeCandidate(ctx, cand, dryRun)
			out.Results = append(out.Results, res)

			if res.Status == StatusFailed {
				out.FailedCount++
			} else {
				out.ReclaimedBytes += res.ReclaimedBytes
				switch cand.Action {
				case ActionStop:
					out.StoppedCount++
				case ActionStopAndRemove:
					out.StoppedCount++
					out.RemovedCount++
				case ActionRemove:
					out.RemovedCount++
				case ActionPrune:
					out.PrunedCount++
				}
			}

			if err := s.history.Insert(ctx, &store.CleanupRecord{
				ExecutedAt:   s.now().UTC(),
				ResourceType: cand.ResourceType,
				ResourceID:   cand.ID,
				ResourceName: cand.Name,
				Action:       cand.Action,
				Reason:       cand.Reason,
				SizeBytes:    res.ReclaimedBytes,
				DryRun:       dryRun,
				Status:       res.Status,
				ErrorMessage: res.Error,
			}); err != nil {
				s.logger.Warn("failed to record cleanup history", "resource", cand.Name, "error", err)
			}

			if r != nil {
				r.Advance()
			}
		}

		if r != nil {
			r.CompleteStep()
		}
	}

	s.sendNotification(ctx, out)
	return out, nil
}

func (s *Service) executeCandidate(ctx context.Context, cand Candidate, dryRun bool) ActionResult {
	res := ActionResult{
		Candidate:      cand,
		DryRun:         dryRun,
		Status:         StatusSuccess,
		ReclaimedBytes: cand.SizeBytes,
	}
	if dryRun {
		return res
	}

	var err error
	switch cand.ResourceType {
	case TypeContainer:
		err = s.docker.RemoveContainer(ctx, cand.ID)
		if err == nil {
			_ = s.tracker.Delete(ctx, storeTypeContainer, cand.ID)
		}

	case TypeIdleContainer:
		timeoutSec := int(s.cfg.IdleContainers.StopTimeout.Std().Seconds())
		err = s.docker.StopContainer(ctx, cand.ID, timeoutSec)
		if err == nil {
			if cand.Action == ActionStopAndRemove {
				if rmErr := s.docker.RemoveContainer(ctx, cand.ID); rmErr != nil {
					err = rmErr
				} else {
					_ = s.tracker.Delete(ctx, storeTypeContainer, cand.ID)
				}
			} else if prev, getErr := s.tracker.Get(ctx, storeTypeContainer, cand.ID); getErr == nil && prev != nil {
				prev.State = "exited"
				prev.IdleSince = nil
				now := s.now().UTC()
				prev.UnusedSince = &now
				prev.LastSeenAt = now
				_ = s.tracker.Upsert(ctx, prev)
			}
		}

	case TypeImage:
		err = s.docker.RemoveImage(ctx, cand.ID)
		if err == nil {
			_ = s.tracker.Delete(ctx, storeTypeImage, cand.ID)
		}

	case TypeNetwork:
		err = s.docker.RemoveNetwork(ctx, cand.ID)
		if err == nil {
			_ = s.tracker.Delete(ctx, storeTypeNetwork, cand.ID)
		}

	case TypeBuildCache:
		pruneRes, pruneErr := s.docker.PruneBuildCache(ctx, docker.BuildCachePruneOptions{
			All:         s.cfg.BuildCache.All,
			KeepStorage: s.cfg.BuildCache.KeepStorage.Int64(),
			UnusedAfter: s.cfg.BuildCache.UnusedAfter.Std(),
		})
		err = pruneErr
		if err == nil && pruneRes != nil {
			res.ReclaimedBytes = pruneRes.SpaceReclaimed
		}
	}

	if err != nil {
		res.Status = StatusFailed
		res.Error = err.Error()
		res.ReclaimedBytes = 0
	}
	return res
}

func (s *Service) sendNotification(ctx context.Context, report *CleanReport) {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = s.cfg.DockerHost
	}

	items := make([]notify.Item, 0, len(report.Results))
	for _, r := range report.Results {
		items = append(items, notify.Item{
			ResourceType: r.Candidate.ResourceType,
			ID:           r.Candidate.ID,
			Name:         r.Candidate.Name,
			Action:       r.Candidate.Action,
			Status:       r.Status,
			SizeBytes:    r.ReclaimedBytes,
			Reason:       r.Candidate.Reason,
			Error:        r.Error,
		})
	}

	err := s.notifier.Notify(ctx, notify.Report{
		Host:           hostname,
		Timestamp:      report.ExecutedAt,
		DryRun:         report.DryRun,
		Items:          items,
		ReclaimedBytes: report.ReclaimedBytes,
		StoppedCount:   report.StoppedCount,
		RemovedCount:   report.RemovedCount,
		PrunedCount:    report.PrunedCount,
		FailedCount:    report.FailedCount,
	})
	if err != nil {
		s.logger.Warn("failed to send webhook notification", "error", err)
	}
}

// Watch runs periodic scan-and-clean cycles until ctx is canceled, optionally
// subscribing to Docker container events to detect interactive activity early.
func (s *Service) Watch(ctx context.Context, dryRun bool) error {
	if s.cfg.WatchEvents {
		go s.runEventLoop(ctx)
	}

	if s.cfg.RunOnStart {
		s.runWatchCycle(ctx, dryRun)
	}

	ticker := time.NewTicker(s.cfg.Interval.Std())
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.runWatchCycle(ctx, dryRun)
		}
	}
}

func (s *Service) runWatchCycle(ctx context.Context, dryRun bool) {
	scan, err := s.Scan(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.logger.Error("watch scan failed", "error", err)
		return
	}

	if len(scan.Candidates) == 0 {
		s.logger.Info("watch cycle complete: no cleanup candidates",
			"protected", len(scan.Protected),
		)
		return
	}

	report, err := s.Execute(ctx, scan, dryRun, nil)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.logger.Error("watch cleanup failed", "error", err)
		return
	}

	s.logger.Info("watch cleanup cycle complete",
		"dry_run", report.DryRun,
		"stopped", report.StoppedCount,
		"removed", report.RemovedCount,
		"pruned", report.PrunedCount,
		"failed", report.FailedCount,
		"reclaimed", config.FormatBytes(report.ReclaimedBytes),
	)
}

func (s *Service) runEventLoop(ctx context.Context) {
	backoff := time.Second
	const maxBackoff = 30 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		evCh, errCh := s.docker.WatchEvents(ctx)
		connected := true
		for connected {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-evCh:
				if !ok {
					connected = false
					break
				}
				backoff = time.Second
				if ev.Type == "container" {
					action := strings.SplitN(ev.Action, ":", 2)[0]
					if _, active := activeContainerEvents[action]; active && ev.Actor.ID != "" {
						if err := s.tracker.MarkContainerActive(ctx, ev.Actor.ID, s.now().UTC()); err != nil {
							s.logger.Debug("mark container active failed", "id", shortID(ev.Actor.ID), "error", err)
						}
					}
				}
			case err, ok := <-errCh:
				if ok && err != nil && ctx.Err() == nil {
					s.logger.Warn("docker event stream interrupted; reconnecting", "error", err, "backoff", backoff)
				}
				connected = false
			}
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func normalizeContainerNames(names []string, id string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		trimmed := strings.TrimPrefix(strings.TrimSpace(n), "/")
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		out = append(out, shortID(id))
	}
	return out
}

func nonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

func hasRealRepoTag(tags []string) bool {
	for _, t := range tags {
		if t != "" && t != "<none>:<none>" {
			return true
		}
	}
	return false
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func formatDurationCompact(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	hours := int(d.Hours())
	if hours < 24 {
		return fmt.Sprintf("%dh", hours)
	}
	days := hours / 24
	remHours := hours % 24
	if remHours == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd%dh", days, remHours)
}
