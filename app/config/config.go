package config

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DefaultDockerHost = "unix:///var/run/docker.sock"
	DefaultDBDSN      = "./dockreaper.db"

	IdleActionStop          = "stop"
	IdleActionStopAndRemove = "stop_and_remove"
)

// Duration wraps time.Duration to support day ("d") suffixes such as "7d" or
// "1d12h" in YAML config files and CLI flags.
type Duration time.Duration

// Std returns the underlying standard library time.Duration.
func (d Duration) Std() time.Duration {
	return time.Duration(d)
}

// String formats the duration cleanly, preferring whole-day notation when
// evenly divisible by 24 hours.
func (d Duration) String() string {
	td := time.Duration(d)
	if td == 0 {
		return "0s"
	}
	day := 24 * time.Hour
	if td%day == 0 {
		return fmt.Sprintf("%dd", td/day)
	}
	return td.String()
}

// MarshalYAML encodes the duration as a human-readable string.
func (d Duration) MarshalYAML() (any, error) {
	return d.String(), nil
}

// UnmarshalYAML decodes either a duration string (e.g. "7d") or an integer
// nanosecond/second-compatible value via string parsing.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var raw string
	if err := value.Decode(&raw); err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	parsed, err := ParseDuration(raw)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (d Duration) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(text []byte) error {
	parsed, err := ParseDuration(string(text))
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

// ParseDuration parses Go duration strings extended with day ("d") units,
// such as "7d", "3d12h", "24h", or "30m".
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}

	sign := time.Duration(1)
	if strings.HasPrefix(s, "-") {
		sign = -1
		s = strings.TrimPrefix(s, "-")
	} else if strings.HasPrefix(s, "+") {
		s = strings.TrimPrefix(s, "+")
	}

	var total time.Duration
	if idx := strings.IndexByte(s, 'd'); idx >= 0 {
		daysStr := s[:idx]
		if daysStr == "" {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		days, err := strconv.ParseFloat(daysStr, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid day duration %q: %w", s, err)
		}
		total += time.Duration(days * float64(24*time.Hour))
		s = s[idx+1:]
	}

	if s != "" {
		rest, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}
		total += rest
	}

	return sign * total, nil
}

// ByteSize represents a size in bytes, supporting human-readable binary units
// (B, KB/KiB, MB/MiB, GB/GiB, TB/TiB where 1 KB = 1024 bytes) in YAML.
type ByteSize int64

// Int64 returns the size in bytes.
func (b ByteSize) Int64() int64 {
	return int64(b)
}

// String formats the byte size into a readable string.
func (b ByteSize) String() string {
	return FormatBytes(int64(b))
}

// MarshalYAML encodes the byte size using FormatBytes.
func (b ByteSize) MarshalYAML() (any, error) {
	return FormatBytes(int64(b)), nil
}

// UnmarshalYAML decodes an integer byte count or a unit string (e.g. "512MB").
func (b *ByteSize) UnmarshalYAML(value *yaml.Node) error {
	if value.Tag == "!!int" {
		var n int64
		if err := value.Decode(&n); err != nil {
			return fmt.Errorf("invalid byte size: %w", err)
		}
		*b = ByteSize(n)
		return nil
	}
	var raw string
	if err := value.Decode(&raw); err != nil {
		return fmt.Errorf("invalid byte size: %w", err)
	}
	parsed, err := ParseByteSize(raw)
	if err != nil {
		return err
	}
	*b = ByteSize(parsed)
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (b ByteSize) MarshalText() ([]byte, error) {
	return []byte(b.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (b *ByteSize) UnmarshalText(text []byte) error {
	parsed, err := ParseByteSize(string(text))
	if err != nil {
		return err
	}
	*b = ByteSize(parsed)
	return nil
}

var byteSizePattern = regexp.MustCompile(`(?i)^\s*(-?\d+(?:\.\d+)?)\s*([a-z]*)\s*$`)

// ParseByteSize parses raw integer byte counts or strings with B, K/KB/KiB,
// M/MB/MiB, G/GB/GiB, T/TB/TiB units (binary 1024-based).
func ParseByteSize(s string) (int64, error) {
	m := byteSizePattern.FindStringSubmatch(s)
	if len(m) != 3 {
		return 0, fmt.Errorf("invalid byte size %q", s)
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, fmt.Errorf("invalid byte size number %q: %w", s, err)
	}

	unit := strings.ToUpper(m[2])
	var mult float64
	switch unit {
	case "", "B":
		mult = 1
	case "K", "KB", "KIB":
		mult = 1024
	case "M", "MB", "MIB":
		mult = 1024 * 1024
	case "G", "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, fmt.Errorf("unknown byte size unit %q", m[2])
	}

	return int64(val * mult), nil
}

// FormatBytes renders a byte count as a compact human-readable string.
func FormatBytes(bytes int64) string {
	if bytes == 0 {
		return "0 B"
	}
	sign := ""
	if bytes < 0 {
		sign = "-"
		bytes = -bytes
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%s%d B", sign, bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < 3; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%s%.1f %s", sign, float64(bytes)/float64(div), suffixes[exp])
}

// Config is the top-level configuration for dockreaper.
type Config struct {
	DockerHost     string              `yaml:"docker_host"`
	DBDSN          string              `yaml:"db_dsn"`
	DryRun         bool                `yaml:"dry_run"`
	Interval       Duration            `yaml:"interval"`
	WatchEvents    bool                `yaml:"watch_events"`
	RunOnStart     bool                `yaml:"run_on_start"`
	LogFormat      string              `yaml:"log_format"`
	Concurrency    int                 `yaml:"concurrency"`
	Containers     ContainerPolicy     `yaml:"containers"`
	IdleContainers IdleContainerPolicy `yaml:"idle_containers"`
	Images         ImagePolicy         `yaml:"images"`
	Networks       NetworkPolicy       `yaml:"networks"`
	BuildCache     BuildCachePolicy    `yaml:"build_cache"`
	Exclude        ExcludePolicy       `yaml:"exclude"`
	Notifications  NotificationConfig  `yaml:"notifications"`
}

// ContainerPolicy governs stopped/exited/created container cleanup.
type ContainerPolicy struct {
	Enabled     bool     `yaml:"enabled"`
	UnusedAfter Duration `yaml:"unused_after"`
}

// IdleContainerPolicy governs running containers that have been inactive for
// at least IdleAfter across CPU, network I/O, and block I/O thresholds.
type IdleContainerPolicy struct {
	Enabled              bool     `yaml:"enabled"`
	IdleAfter            Duration `yaml:"idle_after"`
	MaxCPUPercent        float64  `yaml:"max_cpu_percent"`
	MaxNetworkBytesDelta ByteSize `yaml:"max_network_bytes_delta"`
	MaxBlockIOBytesDelta ByteSize `yaml:"max_block_io_bytes_delta"`
	Action               string   `yaml:"action"`
	StopTimeout          Duration `yaml:"stop_timeout"`
}

// ImagePolicy governs unused image cleanup.
type ImagePolicy struct {
	Enabled           bool     `yaml:"enabled"`
	UnusedAfter       Duration `yaml:"unused_after"`
	DanglingOnly      bool     `yaml:"dangling_only"`
	FallbackToCreated bool     `yaml:"fallback_to_created"`
}

// NetworkPolicy governs unused non-builtin network cleanup.
type NetworkPolicy struct {
	Enabled           bool     `yaml:"enabled"`
	UnusedAfter       Duration `yaml:"unused_after"`
	FallbackToCreated bool     `yaml:"fallback_to_created"`
}

// BuildCachePolicy governs Docker BuildKit cache pruning.
type BuildCachePolicy struct {
	Enabled     bool     `yaml:"enabled"`
	UnusedAfter Duration `yaml:"unused_after"`
	All         bool     `yaml:"all"`
	KeepStorage ByteSize `yaml:"keep_storage"`
}

// ExcludePolicy defines protection rules across all resource types.
type ExcludePolicy struct {
	ProtectSelf   bool              `yaml:"protect_self"`
	Keywords      []string          `yaml:"keywords"`
	Labels        map[string]string `yaml:"labels"`
	NamePatterns  []string          `yaml:"name_patterns"`
	ImagePatterns []string          `yaml:"image_patterns"`
}

// NotificationConfig wraps outbound notification settings.
type NotificationConfig struct {
	Webhook WebhookConfig `yaml:"webhook"`
}

// WebhookConfig governs HTTP webhook delivery after cleanup cycles.
type WebhookConfig struct {
	Enabled        bool              `yaml:"enabled"`
	URL            string            `yaml:"url"`
	Format         string            `yaml:"format"`
	NotifyOnEmpty  bool              `yaml:"notify_on_empty"`
	NotifyOnDryRun bool              `yaml:"notify_on_dry_run"`
	Timeout        Duration          `yaml:"timeout"`
	Headers        map[string]string `yaml:"headers"`
}

// DefaultConfig returns safe production-ready defaults.
func DefaultConfig() *Config {
	return &Config{
		DockerHost:  DefaultDockerHost,
		DBDSN:       DefaultDBDSN,
		DryRun:      false,
		Interval:    Duration(10 * time.Minute),
		WatchEvents: true,
		RunOnStart:  true,
		LogFormat:   "text",
		Concurrency: 4,
		Containers: ContainerPolicy{
			Enabled:     true,
			UnusedAfter: Duration(72 * time.Hour),
		},
		IdleContainers: IdleContainerPolicy{
			Enabled:              true,
			IdleAfter:            Duration(24 * time.Hour),
			MaxCPUPercent:        1.0,
			MaxNetworkBytesDelta: ByteSize(10 * 1024),
			MaxBlockIOBytesDelta: ByteSize(10 * 1024),
			Action:               IdleActionStop,
			StopTimeout:          Duration(30 * time.Second),
		},
		Images: ImagePolicy{
			Enabled:           true,
			UnusedAfter:       Duration(7 * 24 * time.Hour),
			DanglingOnly:      false,
			FallbackToCreated: true,
		},
		Networks: NetworkPolicy{
			Enabled:           true,
			UnusedAfter:       Duration(72 * time.Hour),
			FallbackToCreated: true,
		},
		BuildCache: BuildCachePolicy{
			Enabled:     true,
			UnusedAfter: Duration(7 * 24 * time.Hour),
			All:         true,
			KeepStorage: 0,
		},
		Exclude: ExcludePolicy{
			ProtectSelf: true,
			Labels: map[string]string{
				"dockreaper.keep": "true",
			},
		},
		Notifications: NotificationConfig{
			Webhook: WebhookConfig{
				Enabled:        false,
				Format:         "generic",
				NotifyOnEmpty:  false,
				NotifyOnDryRun: false,
				Timeout:        Duration(10 * time.Second),
			},
		},
	}
}

// Load builds a Config starting from DefaultConfig, overlays YAML from path if
// non-empty, applies environment variable overrides, and validates the result.
func Load(cfgPath string) (*Config, error) {
	cfg := DefaultConfig()

	if cfgPath != "" {
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			return nil, fmt.Errorf("read config %q: %w", cfgPath, err)
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse config %q: %w", cfgPath, err)
		}
	}

	cfg.ApplyEnvOverrides()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ApplyEnvOverrides applies environment variables on top of loaded settings.
func (c *Config) ApplyEnvOverrides() {
	if v := os.Getenv("DOCKER_HOST"); v != "" {
		c.DockerHost = v
	}
	if v := os.Getenv("DOCKREAPER_DB_DSN"); v != "" {
		c.DBDSN = v
	}
	if v := os.Getenv("DOCKREAPER_WEBHOOK_URL"); v != "" {
		c.Notifications.Webhook.URL = v
		c.Notifications.Webhook.Enabled = true
	}
	if v := os.Getenv("DOCKREAPER_DRY_RUN"); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			c.DryRun = parsed
		}
	}
	if v := os.Getenv("DOCKREAPER_LOG_FORMAT"); v != "" {
		c.LogFormat = v
	}
}

// Validate verifies all thresholds, patterns, and enum fields are well-formed.
func (c *Config) Validate() error {
	if c.Interval.Std() <= 0 {
		return fmt.Errorf("interval must be positive, got %s", c.Interval)
	}
	if c.Concurrency <= 0 {
		return fmt.Errorf("concurrency must be positive, got %d", c.Concurrency)
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		return fmt.Errorf("invalid log_format %q (must be \"text\" or \"json\")", c.LogFormat)
	}

	if c.Containers.UnusedAfter.Std() < 0 {
		return fmt.Errorf("containers.unused_after must be non-negative")
	}
	if c.IdleContainers.IdleAfter.Std() < 0 {
		return fmt.Errorf("idle_containers.idle_after must be non-negative")
	}
	if c.IdleContainers.MaxCPUPercent < 0 || c.IdleContainers.MaxCPUPercent > 10000 {
		return fmt.Errorf("idle_containers.max_cpu_percent out of range: %v", c.IdleContainers.MaxCPUPercent)
	}
	if c.IdleContainers.MaxNetworkBytesDelta < 0 {
		return fmt.Errorf("idle_containers.max_network_bytes_delta must be non-negative")
	}
	if c.IdleContainers.MaxBlockIOBytesDelta < 0 {
		return fmt.Errorf("idle_containers.max_block_io_bytes_delta must be non-negative")
	}
	if c.IdleContainers.StopTimeout.Std() < 0 {
		return fmt.Errorf("idle_containers.stop_timeout must be non-negative")
	}
	switch c.IdleContainers.Action {
	case IdleActionStop, IdleActionStopAndRemove:
	default:
		return fmt.Errorf("invalid idle_containers.action %q (must be %q or %q)", c.IdleContainers.Action, IdleActionStop, IdleActionStopAndRemove)
	}

	if c.Images.UnusedAfter.Std() < 0 {
		return fmt.Errorf("images.unused_after must be non-negative")
	}
	if c.Networks.UnusedAfter.Std() < 0 {
		return fmt.Errorf("networks.unused_after must be non-negative")
	}
	if c.BuildCache.UnusedAfter.Std() < 0 {
		return fmt.Errorf("build_cache.unused_after must be non-negative")
	}
	if c.BuildCache.KeepStorage < 0 {
		return fmt.Errorf("build_cache.keep_storage must be non-negative")
	}

	for _, pat := range c.Exclude.NamePatterns {
		if err := validatePattern(pat); err != nil {
			return fmt.Errorf("exclude.name_patterns %q: %w", pat, err)
		}
	}
	for _, pat := range c.Exclude.ImagePatterns {
		if err := validatePattern(pat); err != nil {
			return fmt.Errorf("exclude.image_patterns %q: %w", pat, err)
		}
	}

	if c.Notifications.Webhook.Enabled {
		if strings.TrimSpace(c.Notifications.Webhook.URL) == "" {
			return fmt.Errorf("notifications.webhook.url is required when webhook is enabled")
		}
		switch c.Notifications.Webhook.Format {
		case "generic", "slack", "discord":
		default:
			return fmt.Errorf("invalid notifications.webhook.format %q (must be generic, slack, or discord)", c.Notifications.Webhook.Format)
		}
		if c.Notifications.Webhook.Timeout.Std() <= 0 {
			return fmt.Errorf("notifications.webhook.timeout must be positive")
		}
	}

	return nil
}

func validatePattern(pat string) error {
	if strings.HasPrefix(pat, "re:") {
		_, err := regexp.Compile(strings.TrimPrefix(pat, "re:"))
		return err
	}
	_, err := path.Match(pat, "sample")
	return err
}

// DefaultExampleYAML returns an annotated starter YAML configuration with
// dry_run enabled by default for safe first-time onboarding.
func DefaultExampleYAML() string {
	return `# dockreaper configuration file
# Docker 유휴/미사용 리소스 감시 및 정리 에이전트 설정

docker_host: unix:///var/run/docker.sock
db_dsn: ./dockreaper.db

# 안전을 위해 기본 예시는 dry_run: true로 설정되어 있습니다.
# 실제 정리를 수행하려면 false로 변경하거나 --dry-run=false를 사용하세요.
dry_run: true

# watch 모드 감시 주기 및 Docker Events 구독 여부
interval: 10m
watch_events: true
run_on_start: true
log_format: text # text | json
concurrency: 4

# 1. 중지된 컨테이너 정리 정책
containers:
  enabled: true
  unused_after: 72h # 3d

# 2. 실행 중이지만 장시간 활동이 없는 유휴 컨테이너 정책
idle_containers:
  enabled: true
  idle_after: 24h              # 연속 유휴 판정 기준 시간
  max_cpu_percent: 1.0         # CPU 사용률 임계치 (%)
  max_network_bytes_delta: 10KB # 폴링 주기당 네트워크 송수신 증가량 한계
  max_block_io_bytes_delta: 10KB # 폴링 주기당 디스크 I/O 증가량 한계
  action: stop                 # stop | stop_and_remove
  stop_timeout: 30s

# 3. 미사용 이미지 정리 정책
images:
  enabled: true
  unused_after: 7d
  dangling_only: false
  fallback_to_created: true

# 4. 미사용 네트워크 정리 정책 (bridge/host/none 등은 항상 보호됨)
networks:
  enabled: true
  unused_after: 3d
  fallback_to_created: true

# 5. 빌드 캐시 정리 정책
build_cache:
  enabled: true
  unused_after: 7d
  all: true
  keep_storage: 0

# 6. 보호(제외) 규칙
exclude:
  protect_self: true # dockreaper 자신의 컨테이너는 항상 보호
  keywords:
    - postgres
    - mysql
    - redis
    - prod
  labels:
    dockreaper.keep: "true"
    # com.docker.compose.project: "my-stack"
  name_patterns: []  # 예: ["db-*", "re:^critical-.*"]
  image_patterns: [] # 예: ["ghcr.io/myorg/*"]

# 7. 정리 결과 Webhook 알림 설정
notifications:
  webhook:
    enabled: false
    url: ""
    format: generic # generic | slack | discord
    notify_on_empty: false
    notify_on_dry_run: false
    timeout: 10s
    headers: {}
`
}
