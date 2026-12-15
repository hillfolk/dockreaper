package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/hillfolk/dockreaper/app"
	"github.com/hillfolk/dockreaper/app/config"
	"github.com/hillfolk/dockreaper/app/reaper"
	"github.com/hillfolk/dockreaper/internal/progress"
)

var (
	cleanDryRun          bool
	cleanNoTUI           bool
	cleanExcludeKeywords []string
)

var cleanCmd = &cobra.Command{
	Use:   "clean",
	Short: "Run a one-shot cleanup of stale and idle Docker resources",
	Long: `Scan Docker for eligible stale or idle resources and execute cleanup actions.
Shows an interactive Bubble Tea progress TUI when stdout is a terminal, or
falls back to plain stderr output in pipes/CI or with --no-tui.`,
	RunE: runClean,
}

func init() {
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "preview cleanup actions without modifying Docker")
	cleanCmd.Flags().BoolVar(&cleanNoTUI, "no-tui", false, "disable TUI and write plain progress lines to stderr")
	cleanCmd.Flags().StringSliceVar(&cleanExcludeKeywords, "exclude-keyword", nil, "additional keyword(s) to exclude from cleanup")
	rootCmd.AddCommand(cleanCmd)
}

func runClean(cmd *cobra.Command, _ []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	return withApp(ctx, cmd, cleanExcludeKeywords, false, func(a *app.App) error {
		dryRun := a.Config.DryRun
		if cmd.Flags().Changed("dry-run") {
			dryRun = cleanDryRun
		}

		h := reaper.NewCleanHandler(a.Reaper, dryRun)
		useTUI := !cleanNoTUI && isatty.IsTerminal(os.Stdout.Fd())

		if !useTUI {
			if err := h.Handle(ctx, progress.NewPlainReporter(os.Stderr)); err != nil {
				return err
			}
			printCleanSummary(h.ScanReport, h.CleanReport)
			return nil
		}

		title := "Cleaning Docker resources"
		if dryRun {
			title = "Cleaning Docker resources (dry-run)"
		}
		model := progress.NewModel(title)
		p := tea.NewProgram(model, tea.WithAltScreen(), tea.WithContext(ctx))
		reporter := progress.NewTUIReporter(p)

		var handlerErr error
		go func() {
			handlerErr = h.Handle(ctx, reporter)
		}()
		if _, err := p.Run(); err != nil {
			return err
		}
		if handlerErr != nil && !errors.Is(handlerErr, context.Canceled) {
			return handlerErr
		}
		printCleanSummary(h.ScanReport, h.CleanReport)
		return nil
	})
}

func printCleanSummary(scan *reaper.ScanReport, clean *reaper.CleanReport) {
	if clean == nil {
		return
	}
	mode := "LIVE"
	if clean.DryRun {
		mode = "DRY-RUN"
	}
	protected := 0
	if scan != nil {
		protected = len(scan.Protected)
	}
	fmt.Fprintf(os.Stdout,
		"[%s] stopped=%d removed=%d pruned=%d failed=%d protected=%d reclaimed=%s\n",
		mode,
		clean.StoppedCount,
		clean.RemovedCount,
		clean.PrunedCount,
		clean.FailedCount,
		protected,
		config.FormatBytes(clean.ReclaimedBytes),
	)
	for _, res := range clean.Results {
		if res.Status == reaper.StatusFailed {
			fmt.Fprintf(os.Stderr, "  FAILED [%s] %s: %s\n", res.Candidate.ResourceType, res.Candidate.Name, res.Error)
		}
	}
}
