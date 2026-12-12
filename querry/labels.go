package querry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Default container label keys inspected by querry.
const (
	CaddyLabel             = "caddy"
	CaddyReverseProxyLabel = "caddy.reverse_proxy"
)

// ListContainer describes the subset of Podman container list fields needed by querry.
type ListContainer struct {
	ID           string              `json:"Id"`
	Names        []string            `json:"Names"`
	Labels       map[string]string   `json:"Labels"`
	ExposedPorts map[uint16][]string `json:"ExposedPorts"`
	Ports        []PortMapping       `json:"Ports"`
}

// FilterCaddyContainers keeps containers that carry Caddy labels and extracts
// only those labels from them.
func FilterCaddyContainers(containerList []ListContainer) []CaddyContainer {
	return FilterCaddyContainersWithPrefix(containerList, CaddyLabel)
}

// FilterCaddyContainersWithPrefix keeps containers carrying labels matching labelPrefix
// (exact match, "<prefix>.*", or "<prefix>_*") and extracts only those labels.
func FilterCaddyContainersWithPrefix(containerList []ListContainer, labelPrefix string) []CaddyContainer {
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
			Ports:        slices.Clone(container.Ports),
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
	slices.Sort(ports)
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
