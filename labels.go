package caddypodman

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Pratyay360/caddy-podman/querry"
)

var (
	upstreamsRe      = regexp.MustCompile(`\{\{\s*upstreams(?:\s+([^}]*?))?\s*\}\}`)
	leadingOrderRe   = regexp.MustCompile(`^\d+_`)
	trailingSuffixRe = regexp.MustCompile(`_\d+$`)
)

// GeneratorOptions controls how container labels are turned into a Caddyfile.
type GeneratorOptions struct {
	LabelPrefix     string
	Network         string
	PreferHostPorts bool
}

type directiveNode struct {
	rawKey   string
	name     string
	value    string
	hasValue bool
	children map[string]*directiveNode
}

type blockGroup struct {
	address string
	root    *directiveNode
}

// GenerateCaddyfile builds a Caddyfile configuration strictly from container labels.
func GenerateCaddyfile(containers []querry.CaddyContainer, opts GeneratorOptions) (string, error) {
	prefix := opts.LabelPrefix
	if prefix == "" {
		prefix = querry.CaddyLabel
	}

	blocks := make(map[string]*blockGroup)

	for _, c := range containers {
		groups := groupContainerLabels(c.Labels, prefix)
		for _, groupKey := range sortedMapKeys(groups) {
			groupLabels := groups[groupKey]
			address, hasRoot := groupLabels[""]
			if !hasRoot {
				continue
			}

			address = strings.TrimSpace(address)
			block, ok := blocks[address]
			if !ok {
				block = &blockGroup{
					address: address,
					root: &directiveNode{
						children: make(map[string]*directiveNode),
					},
				}
				blocks[address] = block
			}

			subKeys := make([]string, 0, len(groupLabels))
			for k := range groupLabels {
				if k == "" {
					continue
				}
				subKeys = append(subKeys, k)
			}
			sort.Strings(subKeys)

			for _, path := range subKeys {
				segments := strings.Split(path, ".")
				if len(segments) == 0 || cleanDirectiveName(segments[0]) == "network" {
					continue
				}

				expanded, err := expandUpstreams(groupLabels[path], c, opts)
				if err != nil {
					return "", fmt.Errorf("expanding %s.%s: %w", groupKey, path, err)
				}

				insertDirective(block.root, segments, expanded)
			}
		}
	}

	return renderBlocks(blocks), nil
}

func groupContainerLabels(labels map[string]string, prefix string) map[string]map[string]string {
	groups := make(map[string]map[string]string)

	for key, val := range labels {
		if key == prefix {
			ensureGroup(groups, prefix)[""] = val
			continue
		}
		if !strings.HasPrefix(key, prefix) {
			continue
		}

		rest := key[len(prefix):]
		switch {
		case strings.HasPrefix(rest, "."):
			ensureGroup(groups, prefix)[rest[1:]] = val
		case strings.HasPrefix(rest, "_"):
			dot := strings.IndexByte(rest, '.')
			if dot == -1 {
				groupKey := prefix + rest
				ensureGroup(groups, groupKey)[""] = val
			} else {
				groupKey := prefix + rest[:dot]
				subPath := rest[dot+1:]
				ensureGroup(groups, groupKey)[subPath] = val
			}
		}
	}

	return groups
}

func ensureGroup(groups map[string]map[string]string, key string) map[string]string {
	g, ok := groups[key]
	if !ok {
		g = make(map[string]string)
		groups[key] = g
	}
	return g
}

func insertDirective(root *directiveNode, segments []string, value string) {
	curr := root
	for i, seg := range segments {
		if curr.children == nil {
			curr.children = make(map[string]*directiveNode)
		}
		child, ok := curr.children[seg]
		if !ok {
			child = &directiveNode{
				rawKey: seg,
				name:   cleanDirectiveName(seg),
			}
			curr.children[seg] = child
		}
		if i == len(segments)-1 {
			child.value = value
			child.hasValue = true
		}
		curr = child
	}
}

func cleanDirectiveName(seg string) string {
	seg = leadingOrderRe.ReplaceAllString(seg, "")
	seg = trailingSuffixRe.ReplaceAllString(seg, "")
	return seg
}

func renderBlocks(blocks map[string]*blockGroup) string {
	if len(blocks) == 0 {
		return ""
	}

	var global *blockGroup
	var snippets []*blockGroup
	var sites []*blockGroup

	for _, b := range blocks {
		switch {
		case b.address == "":
			if len(b.root.children) > 0 {
				global = b
			}
		case strings.HasPrefix(b.address, "(") && strings.HasSuffix(b.address, ")"):
			snippets = append(snippets, b)
		default:
			sites = append(sites, b)
		}
	}

	sort.Slice(snippets, func(i, j int) bool { return snippets[i].address < snippets[j].address })
	sort.Slice(sites, func(i, j int) bool { return sites[i].address < sites[j].address })

	var sb strings.Builder
	writeBlock := func(header string, root *directiveNode) {
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		if header == "" {
			sb.WriteString("{\n")
		} else {
			sb.WriteString(header)
			sb.WriteString(" {\n")
		}
		writeChildren(&sb, root.children, 1)
		sb.WriteString("}\n")
	}

	if global != nil {
		writeBlock("", global.root)
	}
	for _, s := range snippets {
		writeBlock(s.address, s.root)
	}
	for _, site := range sites {
		writeBlock(site.address, site.root)
	}

	return sb.String()
}

func writeChildren(sb *strings.Builder, children map[string]*directiveNode, depth int) {
	if len(children) == 0 {
		return
	}

	keys := make([]string, 0, len(children))
	for k := range children {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	indent := strings.Repeat("\t", depth)
	for _, k := range keys {
		node := children[k]
		sb.WriteString(indent)
		sb.WriteString(node.name)
		if node.hasValue && strings.TrimSpace(node.value) != "" {
			sb.WriteByte(' ')
			sb.WriteString(strings.TrimSpace(node.value))
		}
		if len(node.children) > 0 {
			sb.WriteString(" {\n")
			writeChildren(sb, node.children, depth+1)
			sb.WriteString(indent)
			sb.WriteString("}\n")
		} else {
			sb.WriteByte('\n')
		}
	}
}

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

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
