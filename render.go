package caddypodman

import (
	"slices"
	"sort"
	"strings"
)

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

	keys := sortedMapKeys(children)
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

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
