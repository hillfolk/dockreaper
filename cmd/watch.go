package cmd

import (
	"context"
	"fmt"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/hillfolk/dockreaper/app"
	"github.com/hillfolk/dockreaper/app/config"
)

var (
	watchInterval        string
	watchDryRun          bool
	watchEvents          bool
	watchRunOnStart      bool
	watchExcludeKeywords []string
)

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Run the continuous Docker monitoring and cleanup agent",
	Long: `Continuously monitor Docker resources on a fixed polling interval and
optionally subscribe to Docker container events to detect interactive activity.`,
	RunE: runWatch,
}

func init() {
	watchCmd.Flags().StringVar(&watchInterval, "interval", "", "polling interval (e.g. 5m, 1h)")
	watchCmd.Flags().BoolVar(&watchDryRun, "dry-run", false, "observe and log actions without modifying Docker")
	watchCmd.Flags().BoolVar(&watchEvents, "events", true, "subscribe to Docker container events to reset idle timers")
	watchCmd.Flags().BoolVar(&watchRunOnStart, "run-on-start", true, "run a scan/cleanup cycle immediately on startup")
	watchCmd.Flags().StringSliceVar(&watchExcludeKeywords, "exclude-keyword", nil, "additional keyword(s) to exclude from cleanup")
	rootCmd.AddCommand(watchCmd)
}

func runWatch(cmd *cobra.Command, _ []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	return withApp(ctx, cmd, watchExcludeKeywords, false, func(a *app.App) error {
		if cmd.Flags().Changed("interval") && watchInterval != "" {
			d, err := config.ParseDuration(watchInterval)
			if err != nil {
				return fmt.Errorf("invalid --interval: %w", err)
			}
			a.Config.Interval = config.Duration(d)
		}
		if cmd.Flags().Changed("events") {
			a.Config.WatchEvents = watchEvents
		}
		if cmd.Flags().Changed("run-on-start") {
			a.Config.RunOnStart = watchRunOnStart
		}
		if err := a.Config.Validate(); err != nil {
			return err
		}

		dryRun := a.Config.DryRun
		if cmd.Flags().Changed("dry-run") {
			dryRun = watchDryRun
		}

		apiVer, err := a.Docker.Ping(ctx)
		if err != nil {
			return fmt.Errorf("connect to docker daemon (%s): %w", a.Config.DockerHost, err)
		}

		logger := newLogger(a.Config, nil)
		logger.Info("dockreaper watch started",
			"docker_host", a.Config.DockerHost,
			"docker_api", apiVer,
			"interval", a.Config.Interval.String(),
			"dry_run", dryRun,
			"watch_events", a.Config.WatchEvents,
			"idle_after", a.Config.IdleContainers.IdleAfter.String(),
		)

		err = a.Reaper.Watch(ctx, dryRun)
		logger.Info("dockreaper watch stopped")
		return err
	})
}
