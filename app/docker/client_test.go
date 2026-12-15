package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newInMemoryHandlerTransport(handler http.Handler) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/events" {
			pr, pw := io.Pipe()
			go func() {
				defer func() { _ = pw.Close() }()
				_, _ = pw.Write([]byte(`{"Type":"container","Action":"exec_start","Actor":{"ID":"c1"}}` + "\n"))
				<-r.Context().Done()
			}()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       pr,
				Request:    r,
			}, nil
		}

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		resp := rec.Result()
		resp.Request = r
		if resp.Body == nil {
			resp.Body = io.NopCloser(bytes.NewReader(nil))
		}
		return resp, nil
	})
}

func TestHTTPClientEndpoints(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_ping":
			w.Header().Set("Api-Version", "1.45")
			_, _ = w.Write([]byte("OK"))

		case r.Method == http.MethodGet && r.URL.Path == "/containers/json":
			assert.Equal(t, "1", r.URL.Query().Get("all"))
			_ = json.NewEncoder(w).Encode([]ContainerSummary{
				{ID: "c1", Names: []string{"/web"}, State: "running"},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/containers/c1/json":
			_ = json.NewEncoder(w).Encode(ContainerInspect{ID: "c1", Name: "/web"})

		case r.Method == http.MethodGet && r.URL.Path == "/containers/c1/stats":
			assert.Equal(t, "false", r.URL.Query().Get("stream"))
			_ = json.NewEncoder(w).Encode(ContainerStats{})

		case r.Method == http.MethodPost && r.URL.Path == "/containers/c1/stop":
			assert.Equal(t, "30", r.URL.Query().Get("t"))
			w.WriteHeader(http.StatusNotModified)

		case r.Method == http.MethodDelete && r.URL.Path == "/containers/c1":
			assert.Equal(t, "false", r.URL.Query().Get("v"))
			assert.Equal(t, "false", r.URL.Query().Get("force"))
			w.WriteHeader(http.StatusNoContent)

		case r.Method == http.MethodGet && r.URL.Path == "/images/json":
			_ = json.NewEncoder(w).Encode([]ImageSummary{{ID: "img1", Size: 1024}})

		case r.Method == http.MethodDelete && r.URL.Path == "/images/img1":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"image is in use"}`))

		case r.Method == http.MethodGet && r.URL.Path == "/networks":
			_ = json.NewEncoder(w).Encode([]NetworkSummary{{ID: "net1", Name: "custom-net"}})

		case r.Method == http.MethodDelete && r.URL.Path == "/networks/net1":
			w.WriteHeader(http.StatusNoContent)

		case r.Method == http.MethodGet && r.URL.Path == "/system/df":
			_ = json.NewEncoder(w).Encode(SystemDFResponse{
				BuildCache: []BuildCacheRecord{{ID: "bc1", Size: 4096, InUse: false}},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/build/prune":
			assert.Equal(t, "true", r.URL.Query().Get("all"))
			assert.Equal(t, "1024", r.URL.Query().Get("keep-storage"))
			assert.Contains(t, r.URL.Query().Get("filters"), `"until":["48h"]`)
			_ = json.NewEncoder(w).Encode(BuildCachePruneResult{
				CachesDeleted:  []string{"bc1"},
				SpaceReclaimed: 4096,
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	c, err := NewHTTPClient("unix:///var/run/docker.sock")
	require.NoError(t, err)
	rt := newInMemoryHandlerTransport(handler)
	c.httpClient.Transport = rt
	c.streamClient.Transport = rt

	ctx := context.Background()

	ver, err := c.Ping(ctx)
	require.NoError(t, err)
	assert.Equal(t, "1.45", ver)

	containers, err := c.ListContainers(ctx, true)
	require.NoError(t, err)
	require.Len(t, containers, 1)
	assert.Equal(t, "c1", containers[0].ID)

	insp, err := c.InspectContainer(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, "/web", insp.Name)

	_, err = c.ContainerStats(ctx, "c1")
	require.NoError(t, err)

	require.NoError(t, c.StopContainer(ctx, "c1", 30))
	require.NoError(t, c.RemoveContainer(ctx, "c1"))

	imgs, err := c.ListImages(ctx)
	require.NoError(t, err)
	require.Len(t, imgs, 1)

	err = c.RemoveImage(ctx, "img1")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
	assert.Equal(t, "image is in use", apiErr.Message)

	nets, err := c.ListNetworks(ctx)
	require.NoError(t, err)
	require.Len(t, nets, 1)
	require.NoError(t, c.RemoveNetwork(ctx, "net1"))

	bc, err := c.BuildCacheUsage(ctx)
	require.NoError(t, err)
	require.Len(t, bc, 1)

	res, err := c.PruneBuildCache(ctx, BuildCachePruneOptions{
		All:         true,
		KeepStorage: 1024,
		UnusedAfter: 48 * time.Hour,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4096), res.SpaceReclaimed)

	evCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	evCh, errCh := c.WatchEvents(evCtx)
	select {
	case ev, ok := <-evCh:
		require.True(t, ok)
		assert.Equal(t, "exec_start", ev.Action)
		assert.Equal(t, "c1", ev.Actor.ID)
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for event")
	}
	cancel()
}

func TestNewHTTPClientValidation(t *testing.T) {
	_, err := NewHTTPClient("ftp://invalid")
	require.Error(t, err)

	unixClient, err := NewHTTPClient("")
	require.NoError(t, err)
	assert.Equal(t, "http://docker", unixClient.baseURL)

	tcpClient, err := NewHTTPClient("tcp://127.0.0.1:2375")
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:2375", tcpClient.baseURL)
}

func TestCalculateActivity(t *testing.T) {
	t.Run("nil stats", func(t *testing.T) {
		assert.Equal(t, ActivitySample{}, CalculateActivity(nil))
	})

	t.Run("normal cpu network and blkio", func(t *testing.T) {
		stats := &ContainerStats{
			Networks: map[string]NetworkStats{
				"eth0": {RxBytes: 100, TxBytes: 200},
				"eth1": {RxBytes: 50, TxBytes: 50},
			},
			BlkioStats: BlkioStats{
				IoServiceBytesRecursive: []BlkioStatEntry{
					{Op: "Read", Value: 500},
					{Op: "write", Value: 300},
					{Op: "Sync", Value: 999},
				},
			},
		}
		stats.CPUStats.CPUUsage.TotalUsage = 200_000_000
		stats.PreCPUStats.CPUUsage.TotalUsage = 100_000_000
		stats.CPUStats.SystemUsage = 2_000_000_000
		stats.PreCPUStats.SystemUsage = 1_000_000_000
		stats.CPUStats.OnlineCPUs = 2

		s := CalculateActivity(stats)
		assert.InDelta(t, 20.0, s.CPUPercent, 0.001)
		assert.Equal(t, uint64(400), s.NetworkBytes)
		assert.Equal(t, uint64(800), s.BlockIOBytes)
	})

	t.Run("zero sysDelta or counter underflow yields zero cpu", func(t *testing.T) {
		stats := &ContainerStats{}
		stats.CPUStats.CPUUsage.TotalUsage = 100
		stats.PreCPUStats.CPUUsage.TotalUsage = 200
		stats.CPUStats.SystemUsage = 1000
		stats.PreCPUStats.SystemUsage = 1000
		s := CalculateActivity(stats)
		assert.Equal(t, 0.0, s.CPUPercent)
	})
}

func TestParseDockerTimestamp(t *testing.T) {
	ts, ok := ParseDockerTimestamp("0001-01-01T00:00:00Z")
	assert.False(t, ok)
	assert.True(t, ts.IsZero())

	ts, ok = ParseDockerTimestamp("2026-12-10T01:02:03.123456Z")
	assert.True(t, ok)
	assert.Equal(t, 2026, ts.Year())

	_, ok = ParseDockerTimestamp("not-a-time")
	assert.False(t, ok)
}
