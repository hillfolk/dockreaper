package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hillfolk/dockreaper/app"
	"github.com/hillfolk/dockreaper/app/config"
	"github.com/hillfolk/dockreaper/app/store"
)

var (
	historyLimit         int
	historyType          string
	historyIncludeDryRun bool
	historyJSON          bool

	statusType string
	statusJSON bool
)

var historyCmd = &cobra.Command{
	Use:   "history",
	Short: "Show cleanup audit history stored in SQLite",
	RunE:  runHistory,
}

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show tracked Docker resources and idle/unused timers from SQLite",
	RunE:  runStatus,
}

func init() {
	historyCmd.Flags().IntVar(&historyLimit, "limit", 50, "maximum number of records to display")
	historyCmd.Flags().StringVar(&historyType, "type", "", "filter by resource type (container, idle_container, image, network, build_cache)")
	historyCmd.Flags().BoolVar(&historyIncludeDryRun, "include-dry-run", false, "include dry-run entries")
	historyCmd.Flags().BoolVar(&historyJSON, "json", false, "output history as JSON")

	statusCmd.Flags().StringVar(&statusType, "type", "", "filter by resource type (container, image, network)")
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "output tracked status as JSON")

	rootCmd.AddCommand(historyCmd, statusCmd)
}

func runHistory(cmd *cobra.Command, _ []string) error {
	ctx := context.Background()
	return withApp(ctx, cmd, nil, true, func(a *app.App) error {
		records, err := a.History.List(ctx, store.HistoryFilter{
			Limit:         historyLimit,
			ResourceType:  historyType,
			IncludeDryRun: historyIncludeDryRun,
		})
		if err != nil {
			return err
		}
		summary, err := a.History.Summary(ctx, historyIncludeDryRun)
		if err != nil {
			return err
		}

		if historyJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(map[string]any{
				"summary": summary,
				"records": records,
			})
		}

		if len(records) == 0 {
			fmt.Fprintln(os.Stdout, "No cleanup history recorded yet.")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "TIME\tTYPE\tNAME\tACTION\tMODE\tSTATUS\tSIZE\tREASON")
		for _, rec := range records {
			mode := "live"
			if rec.DryRun {
				mode = "dry-run"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				rec.ExecutedAt.Local().Format("2006-01-02 15:04:05"),
				rec.ResourceType,
				truncate(rec.ResourceName, 28),
				rec.Action,
				mode,
				rec.Status,
				config.FormatBytes(rec.SizeBytes),
				truncate(rec.Reason, 44),
			)
		}
		_ = w.Flush()

		fmt.Fprintf(os.Stdout, "\nTotal: %d (success=%d, failed=%d, reclaimed=%s)\n",
			summary.TotalCount,
			summary.SuccessCount,
			summary.FailedCount,
			config.FormatBytes(summary.TotalReclaimedBytes),
		)
		return nil
	})
}

func runStatus(cmd *cobra.Command, _ []string) error {
	ctx := context.Background()
	return withApp(ctx, cmd, nil, true, func(a *app.App) error {
		items, err := a.Tracker.List(ctx, statusType)
		if err != nil {
			return err
		}

		if statusJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(items)
		}

		if len(items) == 0 {
			fmt.Fprintln(os.Stdout, "No tracked resources yet. Run 'dockreaper scan' first.")
			return nil
		}

		now := time.Now().UTC()
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "TYPE\tNAME\tSTATE\tCPU%\tUNUSED/IDLE FOR\tLAST SEEN")
		for _, it := range items {
			timer := "-"
			if it.IdleSince != nil {
				timer = "idle " + formatDurationShort(now.Sub(*it.IdleSince))
			} else if it.UnusedSince != nil {
				timer = "unused " + formatDurationShort(now.Sub(*it.UnusedSince))
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%.2f\t%s\t%s\n",
				it.ResourceType,
				truncate(it.Name, 30),
				it.State,
				it.LastCPUPercent,
				timer,
				it.LastSeenAt.Local().Format("2006-01-02 15:04:05"),
			)
		}
		_ = w.Flush()
		return nil
	})
}
