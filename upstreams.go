package caddypodman

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Pratyay360/caddy-podman/querry"
)

var upstreamsRe = regexp.MustCompile(`\{\{\s*upstreams(?:\s+([^}]*?))?\s*\}\}`)

func expandUpstreams(value string, c querry.CaddyContainer, opts GeneratorOptions) (string, error) {
	if !strings.Contains(value, "{{") {
		return value, nil
	}

	var expandErr error
	result := upstreamsRe.ReplaceAllStringFunc(value, func(match string) string {
		if expandErr != nil {
			return match
		}
		sub := upstreamsRe.FindStringSubmatch(match)
		var args []string
		if len(sub) > 1 && strings.TrimSpace(sub[1]) != "" {
			args = strings.Fields(sub[1])
		}
		resolved, err := resolveUpstream(c, opts, args)
		if err != nil {
			expandErr = err
			return match
		}
		return resolved
	})

	if expandErr != nil {
		return "", expandErr
	}
	return result, nil
}

func resolveUpstream(c querry.CaddyContainer, opts GeneratorOptions, args []string) (string, error) {
	var scheme string
	var requestedPort uint16

	switch len(args) {
	case 0:
	case 1:
		if p, err := parsePort(args[0]); err == nil {
			requestedPort = p
		} else {
			scheme = args[0]
		}
	case 2:
		scheme = args[0]
		p, err := parsePort(args[1])
		if err != nil {
			return "", fmt.Errorf("invalid port %q in upstreams template: %w", args[1], err)
		}
		requestedPort = p
	default:
		return "", fmt.Errorf("expected at most 2 arguments to upstreams, got %d", len(args))
	}

	prefix := opts.LabelPrefix
	if prefix == "" {
		prefix = querry.CaddyLabel
	}

	network := opts.Network
	if labelNet := strings.TrimSpace(c.Labels[prefix+".network"]); labelNet != "" {
		network = labelNet
	}

	preferHostPorts := opts.PreferHostPorts || (network == "" && shouldPreferHostPorts())
	if preferHostPorts {
		if addr, ok := resolveHostPortAddress(c, requestedPort); ok {
			return formatUpstream(scheme, addr), nil
		}
	}

	if c.HostMode {
		port := pickContainerPort(c, requestedPort)
		if port == 0 {
			return "", fmt.Errorf("container %s uses host networking without a port", c.ID)
		}
		return formatUpstream(scheme, net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))), nil
	}

	ip := pickContainerIP(c, network)
	if ip != "" {
		port := pickContainerPort(c, requestedPort)
		if port > 0 {
			return formatUpstream(scheme, net.JoinHostPort(ip, strconv.Itoa(int(port)))), nil
		}
		return formatUpstream(scheme, ip), nil
	}

	if addr, ok := resolveHostPortAddress(c, requestedPort); ok {
		return formatUpstream(scheme, addr), nil
	}

	return "", fmt.Errorf("unable to resolve upstream address for container %s", c.ID)
}

func shouldPreferHostPorts() bool {
	if os.Geteuid() == 0 {
		return false
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return false
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return false
	}
	return true
}

func parsePort(s string) (uint16, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("invalid TCP/UDP port %q", s)
	}
	return uint16(n), nil
}

func pickContainerIP(c querry.CaddyContainer, network string) string {
	if network != "" {
		return c.IPAddresses[network]
	}
	if c.DefaultIP != "" {
		return c.DefaultIP
	}
	if len(c.IPAddresses) == 0 {
		return ""
	}
	keys := sortedMapKeys(c.IPAddresses)
	return c.IPAddresses[keys[0]]
}

func pickContainerPort(c querry.CaddyContainer, requested uint16) uint16 {
	if requested > 0 {
		return requested
	}
	if len(c.ExposedPorts) > 0 {
		return c.ExposedPorts[0]
	}
	for _, pm := range c.Ports {
		if pm.ContainerPort > 0 {
			return pm.ContainerPort
		}
	}
	return 0
}

func resolveHostPortAddress(c querry.CaddyContainer, requested uint16) (string, bool) {
	for _, pm := range c.Ports {
		if pm.HostPort == 0 {
			continue
		}
		if requested > 0 && pm.ContainerPort != requested {
			continue
		}
		host := pm.HostIP
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		return net.JoinHostPort(host, strconv.Itoa(int(pm.HostPort))), true
	}
	return "", false
}

func formatUpstream(scheme, addr string) string {
	if scheme == "" {
		return addr
	}
	return scheme + "://" + addr
}
