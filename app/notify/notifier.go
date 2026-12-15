package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hillfolk/dockreaper/app/client"
	"github.com/hillfolk/dockreaper/app/config"
)

// Item summarizes one resource processed during a cleanup cycle.
type Item struct {
	ResourceType string `json:"resource_type"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Action       string `json:"action"`
	Status       string `json:"status"`
	SizeBytes    int64  `json:"size_bytes"`
	Reason       string `json:"reason"`
	Error        string `json:"error,omitempty"`
}

// Report contains the aggregated cleanup summary delivered to a Notifier.
type Report struct {
	Host           string    `json:"host"`
	Timestamp      time.Time `json:"timestamp"`
	DryRun         bool      `json:"dry_run"`
	Items          []Item    `json:"items"`
	ReclaimedBytes int64     `json:"reclaimed_bytes"`
	StoppedCount   int       `json:"stopped_count"`
	RemovedCount   int       `json:"removed_count"`
	PrunedCount    int       `json:"pruned_count"`
	FailedCount    int       `json:"failed_count"`
}

// Notifier dispatches cleanup reports to an external sink.
type Notifier interface {
	Notify(ctx context.Context, report Report) error
}

// NoopNotifier discards all notifications.
type NoopNotifier struct{}

// Notify is a no-op.
func (NoopNotifier) Notify(context.Context, Report) error { return nil }

// WebhookNotifier sends JSON, Slack, or Discord formatted cleanup reports over HTTP.
type WebhookNotifier struct {
	cfg    config.WebhookConfig
	client *client.Client
}

// NewWebhookNotifier creates a WebhookNotifier if enabled, or NoopNotifier otherwise.
func NewWebhookNotifier(cfg config.WebhookConfig) Notifier {
	if !cfg.Enabled || strings.TrimSpace(cfg.URL) == "" {
		return NoopNotifier{}
	}
	c := client.NewClient("")
	if cfg.Timeout.Std() > 0 {
		c.SetTimeout(cfg.Timeout.Std())
	}
	for k, v := range cfg.Headers {
		c.SetHeader(k, v)
	}
	return &WebhookNotifier{
		cfg:    cfg,
		client: c,
	}
}

// Notify posts the formatted cleanup report to the configured webhook URL.
func (n *WebhookNotifier) Notify(ctx context.Context, report Report) error {
	if len(report.Items) == 0 && !n.cfg.NotifyOnEmpty {
		return nil
	}
	if report.DryRun && !n.cfg.NotifyOnDryRun {
		return nil
	}

	payload := n.buildPayload(report)
	resp, err := n.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetBody(payload).
		Post(n.cfg.URL)
	if err != nil {
		return fmt.Errorf("send webhook: %w", err)
	}
	if resp.IsError() {
		return fmt.Errorf("webhook returned status %d: %s", resp.StatusCode(), strings.TrimSpace(resp.String()))
	}
	return nil
}

func (n *WebhookNotifier) buildPayload(report Report) any {
	switch strings.ToLower(n.cfg.Format) {
	case "slack":
		return n.slackPayload(report)
	case "discord":
		return n.discordPayload(report)
	default:
		return struct {
			Report
			ReclaimedHuman string `json:"reclaimed_human"`
		}{
			Report:         report,
			ReclaimedHuman: config.FormatBytes(report.ReclaimedBytes),
		}
	}
}

func (n *WebhookNotifier) summaryHeader(report Report) string {
	mode := "Cleanup"
	if report.DryRun {
		mode = "Dry-Run Cleanup"
	}
	return fmt.Sprintf("[dockreaper] %s on %s — stopped: %d, removed: %d, pruned: %d, failed: %d, reclaimed: %s",
		mode,
		report.Host,
		report.StoppedCount,
		report.RemovedCount,
		report.PrunedCount,
		report.FailedCount,
		config.FormatBytes(report.ReclaimedBytes),
	)
}

func formatItemLines(items []Item, maxLines int) string {
	if len(items) == 0 {
		return "_No resources cleaned._"
	}
	limit := len(items)
	if limit > maxLines {
		limit = maxLines
	}
	lines := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		it := items[i]
		lines = append(lines, fmt.Sprintf("- [%s] %s (%s): %s (%s)",
			it.ResourceType, it.Name, it.Action, it.Status, config.FormatBytes(it.SizeBytes)))
	}
	if len(items) > maxLines {
		lines = append(lines, fmt.Sprintf("... and %d more", len(items)-maxLines))
	}
	return strings.Join(lines, "\n")
}

func (n *WebhookNotifier) slackPayload(report Report) map[string]any {
	header := n.summaryHeader(report)
	details := formatItemLines(report.Items, 15)
	return map[string]any{
		"text": header,
		"blocks": []map[string]any{
			{
				"type": "section",
				"text": map[string]string{
					"type": "mrkdwn",
					"text": fmt.Sprintf("*%s*\n%s", header, details),
				},
			},
		},
	}
}

func (n *WebhookNotifier) discordPayload(report Report) map[string]any {
	color := 0x2ecc71 // green
	if report.DryRun {
		color = 0x3498db // blue
	} else if report.FailedCount > 0 {
		color = 0xe67e22 // orange
	}

	return map[string]any{
		"embeds": []map[string]any{
			{
				"title":       n.summaryHeader(report),
				"description": formatItemLines(report.Items, 15),
				"color":       color,
				"timestamp":   report.Timestamp.UTC().Format(time.RFC3339),
				"fields": []map[string]any{
					{"name": "Stopped", "value": fmt.Sprintf("%d", report.StoppedCount), "inline": true},
					{"name": "Removed", "value": fmt.Sprintf("%d", report.RemovedCount), "inline": true},
					{"name": "Reclaimed", "value": config.FormatBytes(report.ReclaimedBytes), "inline": true},
				},
			},
		},
	}
}
