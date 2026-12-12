// Package querry queries the Podman API socket for containers carrying Caddy labels
// and watches container lifecycle events.
package querry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	podmanAPIBaseURL  = "http://d/v5.0.0/libpod"
	defaultAPITimeout = 30 * time.Second
)

// CaddyContainer is a Podman container carrying Caddy configuration labels.
type CaddyContainer struct {
	ID                string
	Caddy             *string
	CaddyReverseProxy *string
	Labels            map[string]string
	IPAddresses       map[string]string
	DefaultIP         string
	HostMode          bool
	ExposedPorts      []uint16
	Ports             []PortMapping
}

// PortMapping describes a container-to-host port mapping returned by Podman.
type PortMapping struct {
	HostIP        string `json:"host_ip"`
	ContainerPort uint16 `json:"container_port"`
	HostPort      uint16 `json:"host_port"`
	Range         uint16 `json:"range"`
	Protocol      string `json:"protocol"`
}

// InspectContainerData holds the subset of Podman inspect JSON needed for routing.
type InspectContainerData struct {
	HostConfig      *InspectContainerHostConfig `json:"HostConfig"`
	NetworkSettings *InspectNetworkSettings     `json:"NetworkSettings"`
}

// InspectContainerHostConfig holds container host network configuration.
type InspectContainerHostConfig struct {
	NetworkMode string `json:"NetworkMode"`
}

// InspectNetworkSettings holds container IP and per-network IP addresses.
type InspectNetworkSettings struct {
	IPAddress string                               `json:"IPAddress"`
	Networks  map[string]*InspectAdditionalNetwork `json:"Networks,omitempty"`
}

// InspectAdditionalNetwork holds the IP address of a joined Podman network.
type InspectAdditionalNetwork struct {
	IPAddress string `json:"IPAddress"`
}

// DefaultPodmanSocket returns the rootless Podman socket for the current user.
func DefaultPodmanSocket() string {
	sockDir := os.Getenv("XDG_RUNTIME_DIR")
	if sockDir == "" {
		sockDir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return "unix://" + sockDir + "/podman/podman.sock"
}

// ListCaddyContainers returns running containers whose labels include Caddy configuration labels.
func ListCaddyContainers(ctx context.Context, socket string) ([]CaddyContainer, error) {
	return DiscoverCaddyContainers(ctx, socket, CaddyLabel)
}

// DiscoverCaddyContainers returns running containers matching labelPrefix along with
// network IP and port information required to build upstream targets.
func DiscoverCaddyContainers(ctx context.Context, socket, labelPrefix string) ([]CaddyContainer, error) {
	if socket == "" {
		socket = DefaultPodmanSocket()
	}
	if labelPrefix == "" {
		labelPrefix = CaddyLabel
	}
	if ctx == nil {
		ctx = context.Background()
	}

	uri, err := normalizeSocketURI(socket)
	if err != nil {
		return nil, err
	}

	client := newUnixHTTPClient(uri, defaultAPITimeout)

	var containerList []ListContainer
	if err := getJSON(ctx, client, podmanAPIBaseURL+"/containers/json", &containerList); err != nil {
		return nil, fmt.Errorf("listing Podman containers: %w", err)
	}

	discovered := FilterCaddyContainersWithPrefix(containerList, labelPrefix)
	for i := range discovered {
		if discovered[i].ID == "" {
			continue
		}
		var inspectData InspectContainerData
		endpoint := podmanAPIBaseURL + "/containers/" + url.PathEscape(discovered[i].ID) + "/json"
		if err := getJSON(ctx, client, endpoint, &inspectData); err != nil {
			return nil, fmt.Errorf("inspecting Podman container %s: %w", discovered[i].ID, err)
		}
		applyInspectData(&discovered[i], &inspectData)
	}

	return discovered, nil
}

// WatchContainerEvents streams Podman container lifecycle events and invokes onEvent
// whenever a container starts, stops, dies, pauses, unpauses, restarts, or is killed.
func WatchContainerEvents(ctx context.Context, socket string, onEvent func()) error {
	if socket == "" {
		socket = DefaultPodmanSocket()
	}
	if ctx == nil {
		ctx = context.Background()
	}

	uri, err := normalizeSocketURI(socket)
	if err != nil {
		return err
	}

	filtersJSON, err := json.Marshal(map[string][]string{
		"type":  {"container"},
		"event": {"start", "die", "stop", "kill", "pause", "unpause", "restart"},
	})
	if err != nil {
		return err
	}

	params := url.Values{}
	params.Set("stream", "true")
	params.Set("filters", string(filtersJSON))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, podmanAPIBaseURL+"/events?"+params.Encode(), nil)
	if err != nil {
		return err
	}

	client := newUnixHTTPClient(uri, 0)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("connecting to Podman at %s: %w", uri, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return readAPIError(resp)
	}

	dec := json.NewDecoder(resp.Body)
	for {
		var event json.RawMessage
		if err := dec.Decode(&event); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("podman event stream closed")
			}
			return fmt.Errorf("reading podman event stream: %w", err)
		}
		if onEvent != nil {
			onEvent()
		}
	}
}

func newUnixHTTPClient(uri string, timeout time.Duration) *http.Client {
	socketPath := strings.TrimPrefix(uri, "unix://")
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
			},
			DisableCompression: true,
		},
	}
}

func getJSON(ctx context.Context, client *http.Client, endpoint string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return readAPIError(resp)
	}

	return json.NewDecoder(resp.Body).Decode(dst)
}

func readAPIError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		return fmt.Errorf("podman API returned HTTP %d", resp.StatusCode)
	}
	return fmt.Errorf("podman API returned HTTP %d: %s", resp.StatusCode, msg)
}

func applyInspectData(c *CaddyContainer, data *InspectContainerData) {
	if data == nil {
		return
	}
	if data.HostConfig != nil && strings.EqualFold(data.HostConfig.NetworkMode, "host") {
		c.HostMode = true
	}
	if data.NetworkSettings == nil {
		return
	}
	if data.NetworkSettings.IPAddress != "" {
		c.DefaultIP = data.NetworkSettings.IPAddress
	}
	if len(data.NetworkSettings.Networks) > 0 {
		c.IPAddresses = make(map[string]string, len(data.NetworkSettings.Networks))
		for name, netCfg := range data.NetworkSettings.Networks {
			if netCfg == nil || netCfg.IPAddress == "" {
				continue
			}
			c.IPAddresses[name] = netCfg.IPAddress
			if c.DefaultIP == "" {
				c.DefaultIP = netCfg.IPAddress
			}
		}
	}
}

// normalizeSocketURI ensures a valid `unix://` URI, adding the scheme when passed a bare path.
func normalizeSocketURI(socket string) (string, error) {
	socket = strings.TrimSpace(socket)
	if socket == "" {
		return "", fmt.Errorf("podman socket is empty")
	}
	if !strings.Contains(socket, "://") {
		return "unix://" + socket, nil
	}
	if !strings.HasPrefix(socket, "unix://") {
		return "", fmt.Errorf("unsupported Podman socket %q: only Unix sockets are supported", socket)
	}
	if strings.TrimPrefix(socket, "unix://") == "" {
		return "", fmt.Errorf("podman unix socket path is empty")
	}
	return socket, nil
}
