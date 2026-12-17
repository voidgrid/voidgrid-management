// Package docker is a small read-only client for the Docker Engine API over its
// unix socket. It only ever sends GET requests.
//
// The socket is root-equivalent on the host whatever this package does with it.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxResponse bounds what is read from the daemon.
const maxResponse = 16 << 20

// Compose's labels, which carry what a container belongs to and where from.
const (
	LabelProject    = "com.docker.compose.project"
	LabelService    = "com.docker.compose.service"
	LabelWorkingDir = "com.docker.compose.project.working_dir"
	LabelOneOff     = "com.docker.compose.oneoff"
)

// Container is one container as the daemon lists it.
type Container struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
}

// Name is the container's name without the leading slash.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// Health is "healthy", "unhealthy" or "starting", or "" for a container with no
// health check or one that isn't running. The list call reports it only inside
// the human-readable status, so it is read from there.
func (c Container) Health() string {
	switch {
	case strings.HasSuffix(c.Status, "(healthy)"):
		return "healthy"
	case strings.HasSuffix(c.Status, "(unhealthy)"):
		return "unhealthy"
	case strings.HasSuffix(c.Status, "(health: starting)"):
		return "starting"
	}
	return ""
}

// Client talks to one Docker daemon.
type Client struct {
	http *http.Client
}

// New returns a client for the daemon listening on the unix socket. Nothing is
// opened until the first request.
func New(socket string) *Client {
	dialer := &net.Dialer{}
	return &Client{http: &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
		},
	}}
}

// ComposeContainers lists every container, stopped ones included, that compose
// created.
func (c *Client) ComposeContainers(ctx context.Context) ([]Container, error) {
	filters, err := json.Marshal(map[string][]string{"label": {LabelProject}})
	if err != nil {
		return nil, fmt.Errorf("docker: encode filters: %w", err)
	}
	q := url.Values{"all": {"1"}, "filters": {string(filters)}}
	var out []Container
	if err := c.get(ctx, "/containers/json?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, path string, into any) error {
	// The host is a placeholder: the transport always dials the socket.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return fmt.Errorf("docker: build request: %w", err)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("docker: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("docker: daemon answered %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(into); err != nil {
		return fmt.Errorf("docker: decode response: %w", err)
	}
	return nil
}
