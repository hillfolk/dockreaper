package docker

import (
	"context"
	"fmt"
	"time"
)

// Client defines the Docker Engine operations required by dockreaper.
type Client interface {
	Ping(ctx context.Context) (string, error)
	ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error)
	InspectContainer(ctx context.Context, id string) (*ContainerInspect, error)
	ContainerStats(ctx context.Context, id string) (*ContainerStats, error)
	StopContainer(ctx context.Context, id string, timeoutSeconds int) error
	RemoveContainer(ctx context.Context, id string) error
	ListImages(ctx context.Context) ([]ImageSummary, error)
	RemoveImage(ctx context.Context, id string) error
	ListNetworks(ctx context.Context) ([]NetworkSummary, error)
	RemoveNetwork(ctx context.Context, id string) error
	BuildCacheUsage(ctx context.Context) ([]BuildCacheRecord, error)
	PruneBuildCache(ctx context.Context, opts BuildCachePruneOptions) (*BuildCachePruneResult, error)
	WatchEvents(ctx context.Context) (<-chan Event, <-chan error)
}

// APIError represents an error payload returned by the Docker Engine API.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("docker api error (status %d): %s", e.StatusCode, e.Message)
}

// ContainerSummary mirrors an item returned by GET /containers/json.
type ContainerSummary struct {
	ID              string            `json:"Id"`
	Names           []string          `json:"Names"`
	Image           string            `json:"Image"`
	ImageID         string            `json:"ImageID"`
	Created         int64             `json:"Created"`
	State           string            `json:"State"`
	Status          string            `json:"Status"`
	Labels          map[string]string `json:"Labels"`
	SizeRw          int64             `json:"SizeRw"`
	SizeRootFs      int64             `json:"SizeRootFs"`
	NetworkSettings struct {
		Networks map[string]EndpointSettings `json:"Networks"`
	} `json:"NetworkSettings"`
}

// EndpointSettings identifies a container's attached network.
type EndpointSettings struct {
	NetworkID string `json:"NetworkID"`
}

// ContainerInspect mirrors GET /containers/{id}/json.
type ContainerInspect struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Created string `json:"Created"`
	State   struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

// ContainerStats mirrors GET /containers/{id}/stats?stream=false.
type ContainerStats struct {
	CPUStats    CPUStats                `json:"cpu_stats"`
	PreCPUStats CPUStats                `json:"precpu_stats"`
	Networks    map[string]NetworkStats `json:"networks"`
	BlkioStats  BlkioStats              `json:"blkio_stats"`
}

// CPUStats holds CPU accounting counters from Docker stats.
type CPUStats struct {
	CPUUsage struct {
		TotalUsage  uint64   `json:"total_usage"`
		PercpuUsage []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	SystemUsage uint64 `json:"system_cpu_usage"`
	OnlineCPUs  uint32 `json:"online_cpus"`
}

// NetworkStats holds rx/tx byte counters per interface.
type NetworkStats struct {
	RxBytes uint64 `json:"rx_bytes"`
	TxBytes uint64 `json:"tx_bytes"`
}

// BlkioStats holds block I/O byte counters.
type BlkioStats struct {
	IoServiceBytesRecursive []BlkioStatEntry `json:"io_service_bytes_recursive"`
}

// BlkioStatEntry represents a single block I/O operation counter.
type BlkioStatEntry struct {
	Op    string `json:"op"`
	Value uint64 `json:"value"`
}

// ImageSummary mirrors an item returned by GET /images/json.
type ImageSummary struct {
	ID          string            `json:"Id"`
	RepoTags    []string          `json:"RepoTags"`
	RepoDigests []string          `json:"RepoDigests"`
	Created     int64             `json:"Created"`
	Size        int64             `json:"Size"`
	Labels      map[string]string `json:"Labels"`
	Containers  int64             `json:"Containers"`
}

// NetworkSummary mirrors an item returned by GET /networks.
type NetworkSummary struct {
	ID         string                      `json:"Id"`
	Name       string                      `json:"Name"`
	Driver     string                      `json:"Driver"`
	Scope      string                      `json:"Scope"`
	Created    string                      `json:"Created"`
	Labels     map[string]string           `json:"Labels"`
	Containers map[string]NetworkContainer `json:"Containers"`
}

// NetworkContainer identifies a container attached to a Docker network.
type NetworkContainer struct {
	Name string `json:"Name"`
}

// SystemDFResponse mirrors GET /system/df.
type SystemDFResponse struct {
	BuildCache []BuildCacheRecord `json:"BuildCache"`
}

// BuildCacheRecord describes one BuildKit cache entry.
type BuildCacheRecord struct {
	ID          string `json:"ID"`
	Type        string `json:"Type"`
	Description string `json:"Description"`
	InUse       bool   `json:"InUse"`
	Shared      bool   `json:"Shared"`
	Size        int64  `json:"Size"`
	CreatedAt   string `json:"CreatedAt"`
	LastUsedAt  string `json:"LastUsedAt"`
	UsageCount  int    `json:"UsageCount"`
}

// BuildCachePruneOptions configures POST /build/prune.
type BuildCachePruneOptions struct {
	All         bool
	KeepStorage int64
	UnusedAfter time.Duration
}

// BuildCachePruneResult mirrors POST /build/prune output.
type BuildCachePruneResult struct {
	CachesDeleted  []string `json:"CachesDeleted"`
	SpaceReclaimed int64    `json:"SpaceReclaimed"`
}

// Event mirrors an item from GET /events.
type Event struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	Time     int64 `json:"time"`
	TimeNano int64 `json:"timeNano"`
}

// ParseDockerTimestamp parses RFC3339 / RFC3339Nano timestamps returned by
// Docker Engine, treating sentinel zero dates (year <= 1) as invalid.
func ParseDockerTimestamp(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	if t.IsZero() || t.Year() <= 1 {
		return time.Time{}, false
	}
	return t.UTC(), true
}
