package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDuration(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    time.Duration
		wantErr bool
	}{
		{name: "days", input: "7d", want: 7 * 24 * time.Hour},
		{name: "days and hours", input: "3d12h", want: 84 * time.Hour},
		{name: "hours", input: "24h", want: 24 * time.Hour},
		{name: "minutes", input: "15m", want: 15 * time.Minute},
		{name: "empty", input: "", wantErr: true},
		{name: "invalid", input: "abc", wantErr: true},
		{name: "missing day number", input: "d", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDuration(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseByteSizeAndFormat(t *testing.T) {
	tests := []struct {
		input   string
		want    int64
		wantErr bool
	}{
		{input: "0", want: 0},
		{input: "1024", want: 1024},
		{input: "10KB", want: 10 * 1024},
		{input: "512MB", want: 512 * 1024 * 1024},
		{input: "2gb", want: 2 * 1024 * 1024 * 1024},
		{input: "1.5KiB", want: 1536},
		{input: "10XB", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got, err := ParseByteSize(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	assert.Equal(t, "0 B", FormatBytes(0))
	assert.Equal(t, "10.0 KB", FormatBytes(10*1024))
	assert.Equal(t, "1.5 GB", FormatBytes(int64(1.5*1024*1024*1024)))
}

func TestLoadYAMLAndEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "dockreaper.yaml")
	yamlContent := `
interval: 10m
containers:
  unused_after: 2d
idle_containers:
  idle_after: 12h
  max_cpu_percent: 2.5
  max_network_bytes_delta: 50KB
  action: stop_and_remove
exclude:
  keywords:
    - postgres
    - redis
  name_patterns:
    - "db-*"
    - "re:^critical-[0-9]+$"
`
	require.NoError(t, os.WriteFile(cfgFile, []byte(yamlContent), 0o600))

	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:2375")
	t.Setenv("DOCKREAPER_DB_DSN", "/tmp/custom.db")
	t.Setenv("DOCKREAPER_DRY_RUN", "true")
	t.Setenv("DOCKREAPER_LOG_FORMAT", "json")

	cfg, err := Load(cfgFile)
	require.NoError(t, err)

	assert.Equal(t, "tcp://127.0.0.1:2375", cfg.DockerHost)
	assert.Equal(t, "/tmp/custom.db", cfg.DBDSN)
	assert.True(t, cfg.DryRun)
	assert.Equal(t, "json", cfg.LogFormat)
	assert.Equal(t, 10*time.Minute, cfg.Interval.Std())
	assert.Equal(t, 48*time.Hour, cfg.Containers.UnusedAfter.Std())
	assert.Equal(t, 12*time.Hour, cfg.IdleContainers.IdleAfter.Std())
	assert.InDelta(t, 2.5, cfg.IdleContainers.MaxCPUPercent, 0.001)
	assert.Equal(t, int64(50*1024), cfg.IdleContainers.MaxNetworkBytesDelta.Int64())
	assert.Equal(t, IdleActionStopAndRemove, cfg.IdleContainers.Action)
	assert.Equal(t, []string{"postgres", "redis"}, cfg.Exclude.Keywords)
	assert.Equal(t, "true", cfg.Exclude.Labels["dockreaper.keep"])
}

func TestExampleYAMLIsValid(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "example.yaml")
	require.NoError(t, os.WriteFile(cfgFile, []byte(DefaultExampleYAML()), 0o600))

	cfg, err := Load(cfgFile)
	require.NoError(t, err)
	assert.True(t, cfg.DryRun)
	assert.Contains(t, cfg.Exclude.Keywords, "postgres")
}

func TestConfigValidateErrors(t *testing.T) {
	t.Run("invalid idle action", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.IdleContainers.Action = "destroy"
		require.Error(t, cfg.Validate())
	})

	t.Run("negative cpu", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.IdleContainers.MaxCPUPercent = -1
		require.Error(t, cfg.Validate())
	})

	t.Run("invalid regex pattern", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Exclude.NamePatterns = []string{"re:[unclosed"}
		require.Error(t, cfg.Validate())
	})

	t.Run("webhook enabled without url", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Notifications.Webhook.Enabled = true
		cfg.Notifications.Webhook.URL = ""
		require.Error(t, cfg.Validate())
	})

	t.Run("invalid webhook format", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Notifications.Webhook.Enabled = true
		cfg.Notifications.Webhook.URL = "https://example.com/hook"
		cfg.Notifications.Webhook.Format = "teams"
		require.Error(t, cfg.Validate())
	})
}
