package querry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"go.podman.io/podman/v6/pkg/bindings"
	"go.podman.io/podman/v6/pkg/bindings/containers"
	"go.podman.io/podman/v6/pkg/domain/entities"
)

const (
	CaddyLabel             = "caddy"
	CaddyReverseProxyLabel = "caddy.reverse_proxy"
)

// CaddyContainer is a Podman container carrying Caddy configuration labels.
type CaddyContainer struct {
	Names             []string
	Caddy             string
	CaddyReverseProxy *string
}

// DefaultPodmanSocket returns the rootless Podman socket for the current user.
func DefaultPodmanSocket() string {
	sockDir := os.Getenv("XDG_RUNTIME_DIR")
	if sockDir == "" {
		sockDir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return "unix://" + sockDir + "/podman/podman.sock"
}

// ListCaddyContainers returns running containers whose labels include "caddy".
func ListCaddyContainers(ctx context.Context, socket string) ([]CaddyContainer, error) {
	if socket == "" {
		socket = DefaultPodmanSocket()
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

	return FilterCaddyContainers(containerList), nil
}

// normalizeSocketURI ensures bindings.NewConnection receives a `unix://` URI.
// bindings do not accept a bare filesystem path, so we add the scheme if absent.
func normalizeSocketURI(socket string) (string, error) {
	socket = strings.TrimSpace(socket)
	if socket == "" {
		return "", fmt.Errorf("Podman socket is empty")
	}
	if !strings.Contains(socket, "://") {
		return "unix://" + socket, nil
	}
	if !strings.HasPrefix(socket, "unix://") {
		return "", fmt.Errorf("unsupported Podman socket %q: only Unix sockets are supported", socket)
	}
	if strings.TrimPrefix(socket, "unix://") == "" {
		return "", fmt.Errorf("Podman Unix socket path is empty")
	}
	return socket, nil
}

// FilterCaddyContainers keeps containers that carry a "caddy" label and extracts
// the Caddy labels from them.
func FilterCaddyContainers(containerList []entities.ListContainer) []CaddyContainer {
	var result []CaddyContainer

	for _, container := range containerList {
		caddyLabel, ok := container.Labels[CaddyLabel]
		if !ok {
			continue
		}

		item := CaddyContainer{
			Names: append([]string(nil), container.Names...),
			Caddy: caddyLabel,
		}

		if reverseProxy, ok := container.Labels[CaddyReverseProxyLabel]; ok {
			reverseProxy := reverseProxy
			item.CaddyReverseProxy = &reverseProxy
		}

		result = append(result, item)
	}

	return result
}

// PrintCaddyContainers prints Caddy-labeled containers in the original query
// output format.
func PrintCaddyContainers(ctx context.Context, socket string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}

	containerList, err := ListCaddyContainers(ctx, socket)
	if err != nil {
		return err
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

		if _, err := fmt.Fprintf(out, "%s: %s\n", ContainerName(container), rendered); err != nil {
			return fmt.Errorf("writing container labels: %w", err)
		}
	}

	return nil
}

// ContainerName formats a Podman container's names like `podman ps` JSON output.
func ContainerName(container CaddyContainer) string {
	if len(container.Names) == 0 {
		return "[]"
	}
	return fmt.Sprintf("%v", container.Names)
}
