package querry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	netTypes "go.podman.io/common/libnetwork/types"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/bindings"
	"go.podman.io/podman/v6/pkg/bindings/containers"
	"go.podman.io/podman/v6/pkg/bindings/system"
	"go.podman.io/podman/v6/pkg/domain/entities"
	"go.podman.io/podman/v6/pkg/domain/entities/types"
)

const (
	CaddyLabel             = "caddy"
	CaddyReverseProxyLabel = "caddy.reverse_proxy"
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
	Ports             []netTypes.PortMapping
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

	conn, err := bindings.NewConnection(ctx, uri)
	if err != nil {
		return nil, fmt.Errorf("connecting to Podman at %s: %w", uri, err)
	}

	containerList, err := containers.List(conn, new(containers.ListOptions))
	if err != nil {
		return nil, fmt.Errorf("listing Podman containers: %w", err)
	}

	discovered := FilterCaddyContainersWithPrefix(containerList, labelPrefix)
	for i := range discovered {
		if discovered[i].ID == "" {
			continue
		}
		inspectData, err := containers.Inspect(conn, discovered[i].ID, nil)
		if err != nil {
			return nil, fmt.Errorf("inspecting Podman container %s: %w", discovered[i].ID, err)
		}
		applyInspectData(&discovered[i], inspectData)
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

	conn, err := bindings.NewConnection(ctx, uri)
	if err != nil {
		return fmt.Errorf("connecting to Podman at %s: %w", uri, err)
	}

	eventChan := make(chan types.Event)
	cancelChan := make(chan bool, 1)
	stream := true
	opts := new(system.EventsOptions).
		WithStream(stream).
		WithFilters(map[string][]string{
			"type":  {"container"},
			"event": {"start", "die", "stop", "kill", "pause", "unpause", "restart"},
		})

	if err := system.Events(conn, eventChan, cancelChan, opts); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			select {
			case cancelChan <- true:
			default:
			}
			return ctx.Err()
		case _, ok := <-eventChan:
			if !ok {
				return fmt.Errorf("podman event stream closed")
			}
			if onEvent != nil {
				onEvent()
			}
		}
	}
}

func applyInspectData(c *CaddyContainer, data *define.InspectContainerData) {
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

// normalizeSocketURI ensures bindings.NewConnection receives a `unix://` URI.
// bindings do not accept a bare filesystem path, so we add the scheme if absent.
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

// FilterCaddyContainers keeps containers that carry Caddy labels and extracts
// only those labels from them.
func FilterCaddyContainers(containerList []entities.ListContainer) []CaddyContainer {
	return FilterCaddyContainersWithPrefix(containerList, CaddyLabel)
}

// FilterCaddyContainersWithPrefix keeps containers carrying labels matching labelPrefix
// (exact match, "<prefix>.*", or "<prefix>_*") and extracts only those labels.
func FilterCaddyContainersWithPrefix(containerList []entities.ListContainer, labelPrefix string) []CaddyContainer {
	if labelPrefix == "" {
		labelPrefix = CaddyLabel
	}

	var result []CaddyContainer
	for _, container := range containerList {
		extracted := ExtractCaddyLabels(container.Labels, labelPrefix)
		if len(extracted) == 0 {
			continue
		}

		item := CaddyContainer{
			ID:           container.ID,
			Labels:       extracted,
			ExposedPorts: sortedExposedPorts(container.ExposedPorts),
			Ports:        append([]netTypes.PortMapping(nil), container.Ports...),
		}

		if caddyLabel, ok := extracted[labelPrefix]; ok {
			val := caddyLabel
			item.Caddy = &val
		}
		if reverseProxy, ok := extracted[labelPrefix+".reverse_proxy"]; ok {
			val := reverseProxy
			item.CaddyReverseProxy = &val
		}

		result = append(result, item)
	}

	return result
}

// ExtractCaddyLabels returns a copy of labels containing only keys that match
// labelPrefix ("<prefix>", "<prefix>.*", or "<prefix>_*").
func ExtractCaddyLabels(labels map[string]string, labelPrefix string) map[string]string {
	if labelPrefix == "" {
		labelPrefix = CaddyLabel
	}
	var out map[string]string
	for k, v := range labels {
		if !isCaddyLabelKey(k, labelPrefix) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}
	return out
}

func isCaddyLabelKey(key, prefix string) bool {
	if key == prefix {
		return true
	}
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	next := key[len(prefix)]
	return next == '.' || next == '_'
}

func sortedExposedPorts(exposed map[uint16][]string) []uint16 {
	if len(exposed) == 0 {
		return nil
	}
	ports := make([]uint16, 0, len(exposed))
	for port := range exposed {
		ports = append(ports, port)
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i] < ports[j] })
	return ports
}

// PrintCaddyContainers queries Podman and writes Caddy-labeled container labels to out.
func PrintCaddyContainers(ctx context.Context, socket string, out io.Writer) error {
	containerList, err := ListCaddyContainers(ctx, socket)
	if err != nil {
		return err
	}

	return WriteCaddyContainers(containerList, out)
}

// WriteCaddyContainers writes the extracted Caddy labels as indented JSON objects.
func WriteCaddyContainers(containerList []CaddyContainer, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}

	for _, container := range containerList {
		labels := map[string]any{
			CaddyLabel:             container.Caddy,
			CaddyReverseProxyLabel: container.CaddyReverseProxy,
		}

		rendered, err := json.MarshalIndent(labels, "", "  ")
		if err != nil {
			return fmt.Errorf("marshaling container labels: %w", err)
		}

		if _, err := fmt.Fprintf(out, "%s\n", rendered); err != nil {
			return fmt.Errorf("writing container labels: %w", err)
		}
	}

	return nil
}
