package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/hillfolk/dockreaper/app"
	"github.com/hillfolk/dockreaper/app/config"
	"github.com/hillfolk/dockreaper/app/reaper"
)

var (
	scanJSON            bool
	scanShowProtected   bool
	scanExcludeKeywords []string
)

var scanCmd = &cobra.Command{
	Use:   "scan",
	Short: "Scan Docker for stale and idle resources without deleting anything",
	Long: `Inspect containers, images, networks, and build cache against configured
thresholds and exclusion rules, updating SQLite tracking state without
modifying any Docker resources.`,
	RunE: runScan,
}

func init() {
	scanCmd.Flags().BoolVar(&scanJSON, "json", false, "output scan report as JSON")
	scanCmd.Flags().BoolVar(&scanShowProtected, "show-protected", false, "also list protected resources")
	scanCmd.Flags().StringSliceVar(&scanExcludeKeywords, "exclude-keyword", nil, "additional keyword(s) to exclude from cleanup")
	rootCmd.AddCommand(scanCmd)
}

func runScan(cmd *cobra.Command, _ []string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	return withApp(ctx, cmd, scanExcludeKeywords, scanJSON, func(a *app.App) error {
		report, err := a.Reaper.Scan(ctx)
		if err != nil {
			return err
		}

		if scanJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(report)
		}

		renderScanReport(report, scanShowProtected, isatty.IsTerminal(os.Stdout.Fd()))
		return nil
	})
}

func renderScanReport(report *reaper.ScanReport, showProtected, isTTY bool) {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("63"))
	mutedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))

	header := fmt.Sprintf("dockreaper scan @ %s", report.ScannedAt.Local().Format(time.RFC3339))
	if isTTY {
		fmt.Fprintln(os.Stdout, titleStyle.Render(header))
	} else {
		fmt.Fprintln(os.Stdout, header)
	}

	if len(report.Candidates) == 0 {
		msg := "No cleanup candidates found."
		if isTTY {
			msg = mutedStyle.Render(msg)
		}
		fmt.Fprintln(os.Stdout, msg)
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "TYPE\tNAME\tACTION\tIDLE/UNUSED\tSIZE\tREASON")
		for _, c := range report.Candidates {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
				c.ResourceType,
				truncate(c.Name, 32),
				c.Action,
				formatDurationShort(c.UnusedFor),
				config.FormatBytes(c.SizeBytes),
				c.Reason,
			)
		}
		_ = w.Flush()
	}

	fmt.Fprintf(os.Stdout, "\nSummary: %d candidate(s), %d protected, reclaimable ~%s\n",
		len(report.Candidates),
		len(report.Protected),
		config.FormatBytes(report.TotalReclaimableBytes),
	)

	if showProtected && len(report.Protected) > 0 {
		fmt.Fprintln(os.Stdout, "\nProtected resources:")
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "TYPE\tNAME\tREASON")
		for _, p := range report.Protected {
			fmt.Fprintf(w, "%s\t%s\t%s\n", p.ResourceType, truncate(p.Name, 36), p.Reason)
		}
		_ = w.Flush()
	}
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func formatDurationShort(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	h := int(d.Hours())
	if h < 24 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dd%dh", h/24, h%24)
}
