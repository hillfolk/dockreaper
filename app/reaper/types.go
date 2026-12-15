package reaper

import "time"

const (
	TypeContainer     = "container"
	TypeIdleContainer = "idle_container"
	TypeImage         = "image"
	TypeNetwork       = "network"
	TypeBuildCache    = "build_cache"

	ActionStop          = "stop"
	ActionRemove        = "remove"
	ActionStopAndRemove = "stop_and_remove"
	ActionPrune         = "prune"

	StatusSuccess = "success"
	StatusFailed  = "failed"
)

// Candidate describes a Docker resource eligible for cleanup or stopping.
type Candidate struct {
	ResourceType string        `json:"resource_type"`
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Image        string        `json:"image,omitempty"`
	Action       string        `json:"action"`
	Reason       string        `json:"reason"`
	SizeBytes    int64         `json:"size_bytes"`
	UnusedSince  *time.Time    `json:"unused_since,omitempty"`
	UnusedFor    time.Duration `json:"unused_for"`
	CPUPercent   float64       `json:"cpu_percent,omitempty"`
	NetDelta     uint64        `json:"net_delta_bytes,omitempty"`
	BlkDelta     uint64        `json:"blk_delta_bytes,omitempty"`
}

// ProtectedResource describes a Docker resource skipped due to an exclusion rule.
type ProtectedResource struct {
	ResourceType string `json:"resource_type"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Reason       string `json:"reason"`
}

// ScanReport holds the results of a non-destructive Scan pass.
type ScanReport struct {
	ScannedAt             time.Time           `json:"scanned_at"`
	Candidates            []Candidate         `json:"candidates"`
	Protected             []ProtectedResource `json:"protected"`
	TotalReclaimableBytes int64               `json:"total_reclaimable_bytes"`
	CountsByType          map[string]int      `json:"counts_by_type"`
}

// ActionResult captures the outcome of executing one Candidate.
type ActionResult struct {
	Candidate      Candidate `json:"candidate"`
	DryRun         bool      `json:"dry_run"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	ReclaimedBytes int64     `json:"reclaimed_bytes"`
}

// CleanReport summarizes an Execute pass across all candidates.
type CleanReport struct {
	ExecutedAt     time.Time      `json:"executed_at"`
	DryRun         bool           `json:"dry_run"`
	Results        []ActionResult `json:"results"`
	StoppedCount   int            `json:"stopped_count"`
	RemovedCount   int            `json:"removed_count"`
	PrunedCount    int            `json:"pruned_count"`
	FailedCount    int            `json:"failed_count"`
	ReclaimedBytes int64          `json:"reclaimed_bytes"`
}
