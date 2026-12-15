package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultRequestTimeout = 30 * time.Second

// HTTPClient communicates directly with the Docker Engine REST API over a Unix
// domain socket or TCP/HTTP(S) endpoint using Go's standard net/http library.
type HTTPClient struct {
	baseURL      string
	httpClient   *http.Client
	streamClient *http.Client
}

// NewHTTPClient creates a Docker Engine REST API client from a DOCKER_HOST URI
// such as "unix:///var/run/docker.sock" or "tcp://127.0.0.1:2375".
func NewHTTPClient(host string) (*HTTPClient, error) {
	if strings.TrimSpace(host) == "" {
		host = "unix:///var/run/docker.sock"
	}

	var (
		baseURL   string
		transport *http.Transport
	)

	switch {
	case strings.HasPrefix(host, "unix://"):
		sockPath := strings.TrimPrefix(host, "unix://")
		if sockPath == "" {
			sockPath = "/var/run/docker.sock"
		}
		baseURL = "http://docker"
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", sockPath)
			},
		}
	case strings.HasPrefix(host, "tcp://"):
		baseURL = "http://" + strings.TrimPrefix(host, "tcp://")
		transport = &http.Transport{}
	case strings.HasPrefix(host, "http://"), strings.HasPrefix(host, "https://"):
		baseURL = strings.TrimRight(host, "/")
		transport = &http.Transport{}
	default:
		return nil, fmt.Errorf("unsupported docker host %q (expected unix://, tcp://, http://, or https://)", host)
	}

	return &HTTPClient{
		baseURL:      baseURL,
		httpClient:   &http.Client{Transport: transport, Timeout: defaultRequestTimeout},
		streamClient: &http.Client{Transport: transport},
	}, nil
}

// Ping verifies daemon connectivity and returns the negotiated API version.
func (c *HTTPClient) Ping(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/_ping", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("docker ping: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", decodeAPIError(resp)
	}
	return resp.Header.Get("Api-Version"), nil
}

// ListContainers returns containers from GET /containers/json.
func (c *HTTPClient) ListContainers(ctx context.Context, all bool) ([]ContainerSummary, error) {
	q := url.Values{}
	if all {
		q.Set("all", "1")
	}
	var out []ContainerSummary
	if err := c.doJSON(ctx, http.MethodGet, "/containers/json", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// InspectContainer returns detailed metadata from GET /containers/{id}/json.
func (c *HTTPClient) InspectContainer(ctx context.Context, id string) (*ContainerInspect, error) {
	var out ContainerInspect
	path := "/containers/" + url.PathEscape(id) + "/json"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ContainerStats returns a single non-streaming stats snapshot.
func (c *HTTPClient) ContainerStats(ctx context.Context, id string) (*ContainerStats, error) {
	q := url.Values{}
	q.Set("stream", "false")
	q.Set("one-shot", "false")
	var out ContainerStats
	path := "/containers/" + url.PathEscape(id) + "/stats"
	if err := c.doJSON(ctx, http.MethodGet, path, q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StopContainer sends SIGTERM (then SIGKILL after timeoutSeconds) to a container.
// Both 204 No Content and 304 Not Modified (already stopped) succeed.
func (c *HTTPClient) StopContainer(ctx context.Context, id string, timeoutSeconds int) error {
	q := url.Values{}
	if timeoutSeconds > 0 {
		q.Set("t", strconv.Itoa(timeoutSeconds))
	}
	path := "/containers/" + url.PathEscape(id) + "/stop"
	resp, err := c.doRequest(ctx, c.httpClient, http.MethodPost, path, q)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		return nil
	}
	return decodeAPIError(resp)
}

// RemoveContainer deletes a stopped container without removing named volumes or forcing removal.
func (c *HTTPClient) RemoveContainer(ctx context.Context, id string) error {
	q := url.Values{}
	q.Set("v", "false")
	q.Set("force", "false")
	path := "/containers/" + url.PathEscape(id)
	return c.doNoContent(ctx, http.MethodDelete, path, q)
}

// ListImages returns images from GET /images/json.
func (c *HTTPClient) ListImages(ctx context.Context) ([]ImageSummary, error) {
	q := url.Values{}
	q.Set("all", "0")
	var out []ImageSummary
	if err := c.doJSON(ctx, http.MethodGet, "/images/json", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RemoveImage deletes an image without forcing removal.
func (c *HTTPClient) RemoveImage(ctx context.Context, id string) error {
	q := url.Values{}
	q.Set("force", "false")
	q.Set("noprune", "false")
	path := "/images/" + url.PathEscape(id)
	return c.doJSON(ctx, http.MethodDelete, path, q, nil, nil)
}

// ListNetworks returns Docker networks from GET /networks.
func (c *HTTPClient) ListNetworks(ctx context.Context) ([]NetworkSummary, error) {
	var out []NetworkSummary
	if err := c.doJSON(ctx, http.MethodGet, "/networks", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RemoveNetwork deletes an unused Docker network.
func (c *HTTPClient) RemoveNetwork(ctx context.Context, id string) error {
	path := "/networks/" + url.PathEscape(id)
	return c.doNoContent(ctx, http.MethodDelete, path, nil)
}

// BuildCacheUsage queries GET /system/df?type=build-cache (with fallback to /system/df).
func (c *HTTPClient) BuildCacheUsage(ctx context.Context) ([]BuildCacheRecord, error) {
	q := url.Values{}
	q.Set("type", "build-cache")
	var out SystemDFResponse
	err := c.doJSON(ctx, http.MethodGet, "/system/df", q, nil, &out)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest {
			if err2 := c.doJSON(ctx, http.MethodGet, "/system/df", nil, nil, &out); err2 != nil {
				return nil, err2
			}
			return out.BuildCache, nil
		}
		return nil, err
	}
	return out.BuildCache, nil
}

// PruneBuildCache prunes BuildKit cache entries via POST /build/prune.
func (c *HTTPClient) PruneBuildCache(ctx context.Context, opts BuildCachePruneOptions) (*BuildCachePruneResult, error) {
	q := url.Values{}
	q.Set("all", strconv.FormatBool(opts.All))
	if opts.KeepStorage > 0 {
		q.Set("keep-storage", strconv.FormatInt(opts.KeepStorage, 10))
	}
	if opts.UnusedAfter > 0 {
		hours := int(opts.UnusedAfter.Hours())
		if hours < 1 {
			hours = 1
		}
		filters, err := json.Marshal(map[string][]string{
			"until": {fmt.Sprintf("%dh", hours)},
		})
		if err != nil {
			return nil, err
		}
		q.Set("filters", string(filters))
	}

	var out BuildCachePruneResult
	if err := c.doJSON(ctx, http.MethodPost, "/build/prune", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WatchEvents streams container events from GET /events until ctx is canceled or an error occurs.
func (c *HTTPClient) WatchEvents(ctx context.Context) (<-chan Event, <-chan error) {
	eventsCh := make(chan Event, 32)
	errCh := make(chan error, 1)

	go func() {
		defer close(eventsCh)
		defer close(errCh)

		filters, err := json.Marshal(map[string][]string{
			"type": {"container"},
		})
		if err != nil {
			errCh <- err
			return
		}
		q := url.Values{}
		q.Set("filters", string(filters))

		resp, err := c.doRequest(ctx, c.streamClient, http.MethodGet, "/events", q)
		if err != nil {
			errCh <- err
			return
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errCh <- decodeAPIError(resp)
			return
		}

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}
			var ev Event
			if err := json.Unmarshal(line, &ev); err != nil {
				errCh <- fmt.Errorf("decode docker event: %w", err)
				return
			}
			select {
			case eventsCh <- ev:
			case <-ctx.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- err
		}
	}()

	return eventsCh, errCh
}

func (c *HTTPClient) doRequest(ctx context.Context, hc *http.Client, method, path string, q url.Values) (*http.Response, error) {
	endpoint := c.baseURL + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	return hc.Do(req)
}

func (c *HTTPClient) doJSON(ctx context.Context, method, path string, q url.Values, _ io.Reader, out any) error {
	resp, err := c.doRequest(ctx, c.httpClient, method, path, q)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode docker response %s %s: %w", method, path, err)
	}
	return nil
}

func (c *HTTPClient) doNoContent(ctx context.Context, method, path string, q url.Values) error {
	resp, err := c.doRequest(ctx, c.httpClient, method, path, q)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return decodeAPIError(resp)
}

func decodeAPIError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	var payload struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &payload) == nil && payload.Message != "" {
		msg = payload.Message
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &APIError{StatusCode: resp.StatusCode, Message: msg}
}
