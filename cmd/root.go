package cmd

import (
	"context"
	"io"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/hillfolk/dockreaper/app"
	"github.com/hillfolk/dockreaper/app/config"
)

var (
	flagConfig     string
	flagDockerHost string
	flagDBDSN      string
	flagLogFormat  string
)

var rootCmd = &cobra.Command{
	Use:   "dockreaper",
	Short: "Docker idle & unused resource monitoring and cleanup agent",
	Long: `dockreaper monitors Docker containers (both stopped and long-idle running
containers), images, networks, and build cache, tracking idle duration in
SQLite and safely cleaning up stale resources according to exclusion rules.`,
	SilenceUsage: true,
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&flagConfig, "config", "c", "", "path to YAML config file (or $DOCKREAPER_CONFIG)")
	rootCmd.PersistentFlags().StringVar(&flagDockerHost, "docker-host", "", "Docker daemon endpoint (default: $DOCKER_HOST or unix:///var/run/docker.sock)")
	rootCmd.PersistentFlags().StringVar(&flagDBDSN, "db-dsn", "", "SQLite database path or DSN (default: $DOCKREAPER_DB_DSN or ./dockreaper.db)")
	rootCmd.PersistentFlags().StringVar(&flagLogFormat, "log-format", "", "log output format: text or json")
}

// Execute runs the root Cobra command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func loadConfig(cmd *cobra.Command, extraKeywords []string) (*config.Config, error) {
	cfgPath := flagConfig
	if cfgPath == "" {
		cfgPath = os.Getenv("DOCKREAPER_CONFIG")
	}
	if cfgPath == "" {
		if _, err := os.Stat("dockreaper.yaml"); err == nil {
			cfgPath = "dockreaper.yaml"
		}
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}

	if cmd.Flags().Changed("docker-host") || flagDockerHost != "" {
		cfg.DockerHost = flagDockerHost
	}
	if cmd.Flags().Changed("db-dsn") || flagDBDSN != "" {
		cfg.DBDSN = flagDBDSN
	}
	if cmd.Flags().Changed("log-format") || flagLogFormat != "" {
		cfg.LogFormat = flagLogFormat
	}
	if len(extraKeywords) > 0 {
		cfg.Exclude.Keywords = append(cfg.Exclude.Keywords, extraKeywords...)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func newLogger(cfg *config.Config, w io.Writer) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if cfg != nil && cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

func withApp(ctx context.Context, cmd *cobra.Command, extraKeywords []string, quiet bool, fn func(*app.App) error) error {
	cfg, err := loadConfig(cmd, extraKeywords)
	if err != nil {
		return err
	}
	logOut := io.Writer(os.Stderr)
	if quiet {
		logOut = io.Discard
	}
	a, err := app.New(ctx, cfg, newLogger(cfg, logOut))
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	return fn(a)
}
