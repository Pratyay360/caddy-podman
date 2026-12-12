package caddypodman

import (
	"strings"

	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
)

type globalDirectiveEntry struct {
	key   string
	lines []string
}

func mergeCaddyfiles(baseText, labelsText string) string {
	baseGlobals, baseRest := splitCaddyfileGlobalAndRest(baseText)
	labelGlobals, labelRest := splitCaddyfileGlobalAndRest(labelsText)

	mergedGlobals := mergeGlobalDirectiveEntries(baseGlobals, labelGlobals)

	var sections []string
	if len(mergedGlobals) > 0 {
		var sb strings.Builder
		sb.WriteString("{\n")
		for _, entry := range mergedGlobals {
			for _, line := range entry.lines {
				sb.WriteString(line)
				sb.WriteByte('\n')
			}
		}
		sb.WriteString("}")
		sections = append(sections, sb.String())
	}
	if trimmed := strings.TrimSpace(baseRest); trimmed != "" {
		sections = append(sections, trimmed)
	}
	if trimmed := strings.TrimSpace(labelRest); trimmed != "" {
		sections = append(sections, trimmed)
	}

	if len(sections) == 0 {
		return ""
	}
	return strings.Join(sections, "\n\n") + "\n"
}

func splitCaddyfileGlobalAndRest(src string) ([]globalDirectiveEntry, string) {
	if strings.TrimSpace(src) == "" {
		return nil, ""
	}

	formatted := strings.TrimSpace(string(caddyfile.Format([]byte(src))))
	if formatted == "" {
		return nil, ""
	}

	lines := strings.Split(formatted, "\n")
	openIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if line == "{" {
			openIdx = i
		}
		break
	}
	if openIdx < 0 {
		return nil, formatted
	}

	closeIdx := -1
	for i := openIdx + 1; i < len(lines); i++ {
		if lines[i] == "}" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return nil, formatted
	}

	entries := parseGlobalDirectiveEntries(lines[openIdx+1 : closeIdx])

	var restLines []string
	restLines = append(restLines, lines[:openIdx]...)
	if closeIdx+1 < len(lines) {
		restLines = append(restLines, lines[closeIdx+1:]...)
	}
	rest := strings.TrimSpace(strings.Join(restLines, "\n"))
	return entries, rest
}

func parseGlobalDirectiveEntries(lines []string) []globalDirectiveEntry {
	var entries []globalDirectiveEntry
	var current *globalDirectiveEntry

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, "\t\t") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			if current != nil {
				entries = append(entries, *current)
			}
			current = &globalDirectiveEntry{
				key:   globalDirectiveKey(line),
				lines: []string{line},
			}
			continue
		}
		if current != nil {
			current.lines = append(current.lines, line)
		}
	}
	if current != nil {
		entries = append(entries, *current)
	}
	return entries
}

func globalDirectiveKey(line string) string {
	trimmed := strings.TrimSpace(line)
	trimmed = strings.TrimSuffix(trimmed, "{")
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}
	switch fields[0] {
	case "log", "servers", "order":
		if len(fields) >= 2 {
			return fields[0] + " " + fields[1]
		}
		return fields[0]
	case "cert_issuer":
		return strings.Join(fields, " ")
	default:
		return fields[0]
	}
}

func mergeGlobalDirectiveEntries(baseEntries, labelEntries []globalDirectiveEntry) []globalDirectiveEntry {
	merged := make([]globalDirectiveEntry, 0, len(baseEntries)+len(labelEntries))
	indexByKey := make(map[string]int, len(baseEntries))

	for _, batch := range [2][]globalDirectiveEntry{baseEntries, labelEntries} {
		for _, e := range batch {
			if e.key != "" {
				if idx, exists := indexByKey[e.key]; exists {
					merged[idx] = e
					continue
				}
				indexByKey[e.key] = len(merged)
			}
			merged = append(merged, e)
		}
	}

	return merged
}
