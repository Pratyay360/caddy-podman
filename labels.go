package caddypodman

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Pratyay360/caddy-podman/querry"
)

var (
	leadingOrderRe   = regexp.MustCompile(`^\d+_`)
	trailingSuffixRe = regexp.MustCompile(`_\d+$`)
)

// GeneratorOptions controls how container labels are converted into a Caddyfile.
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

// GenerateCaddyfile builds a Caddyfile configuration from container labels.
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
			slices.Sort(subKeys)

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
			before, after, ok := strings.Cut(rest, ".")
			if !ok {
				groupKey := prefix + rest
				ensureGroup(groups, groupKey)[""] = val
			} else {
				groupKey := prefix + before
				subPath := after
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
