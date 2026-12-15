package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hillfolk/dockreaper/app/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func sampleReport(dryRun bool) Report {
	return Report{
		Host:           "docker-host-1",
		Timestamp:      time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
		DryRun:         dryRun,
		StoppedCount:   1,
		RemovedCount:   2,
		ReclaimedBytes: 2048,
		Items: []Item{
			{ResourceType: "idle_container", ID: "c1", Name: "idle-app", Action: "stop", Status: "success", SizeBytes: 0},
			{ResourceType: "image", ID: "img1", Name: "old:v1", Action: "remove", Status: "success", SizeBytes: 2048},
		},
	}
}

func TestWebhookNotifierFormatsAndFiltering(t *testing.T) {
	for _, format := range []string{"generic", "slack", "discord"} {
		t.Run(format, func(t *testing.T) {
			var gotBody map[string]any
			var gotHeader string

			n := NewWebhookNotifier(config.WebhookConfig{
				Enabled: true,
				URL:     "https://hooks.example.test/webhook",
				Format:  format,
				Timeout: config.Duration(5 * time.Second),
				Headers: map[string]string{"X-Token": "secret"},
			}).(*WebhookNotifier)

			n.client.SetTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				gotHeader = r.Header.Get("X-Token")
				raw, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.NoError(t, json.Unmarshal(raw, &gotBody))
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewBufferString("ok")),
					Header:     make(http.Header),
				}, nil
			}))

			require.NoError(t, n.Notify(context.Background(), sampleReport(false)))
			assert.Equal(t, "secret", gotHeader)

			switch format {
			case "generic":
				assert.Equal(t, "2.0 KB", gotBody["reclaimed_human"])
			case "slack":
				assert.Contains(t, gotBody["text"], "[dockreaper]")
				assert.NotEmpty(t, gotBody["blocks"])
			case "discord":
				assert.NotEmpty(t, gotBody["embeds"])
			}
		})
	}
}

func TestWebhookNotifierSkipEmptyAndDryRun(t *testing.T) {
	called := 0
	n := NewWebhookNotifier(config.WebhookConfig{
		Enabled:        true,
		URL:            "https://hooks.example.test/webhook",
		Format:         "generic",
		NotifyOnEmpty:  false,
		NotifyOnDryRun: false,
	}).(*WebhookNotifier)
	n.client.SetTransport(roundTripFunc(func(*http.Request) (*http.Response, error) {
		called++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString("ok")), Header: make(http.Header)}, nil
	}))

	require.NoError(t, n.Notify(context.Background(), Report{}))
	require.NoError(t, n.Notify(context.Background(), sampleReport(true)))
	assert.Equal(t, 0, called)
}

func TestWebhookNotifierErrorStatus(t *testing.T) {
	n := NewWebhookNotifier(config.WebhookConfig{
		Enabled: true,
		URL:     "https://hooks.example.test/webhook",
		Format:  "generic",
	}).(*WebhookNotifier)
	n.client.SetTransport(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusBadGateway,
			Body:       io.NopCloser(bytes.NewBufferString("upstream failed")),
			Header:     make(http.Header),
		}, nil
	}))

	err := n.Notify(context.Background(), sampleReport(false))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "502")
}
