package caddypodman

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/caddyserver/caddy/v2"
)

func mergeCaddyConfigs(baseCfg, labelsCfg *caddy.Config) (*caddy.Config, error) {
	if baseCfg == nil && labelsCfg == nil {
		return &caddy.Config{}, nil
	}
	if baseCfg == nil {
		return labelsCfg, nil
	}
	if labelsCfg == nil {
		return baseCfg, nil
	}

	out := &caddy.Config{
		Admin:      baseCfg.Admin,
		Logging:    baseCfg.Logging,
		StorageRaw: baseCfg.StorageRaw,
		AppsRaw:    make(caddy.ModuleMap, len(baseCfg.AppsRaw)+len(labelsCfg.AppsRaw)),
	}

	if labelsCfg.Admin != nil {
		out.Admin = labelsCfg.Admin
	}
	if labelsCfg.Logging != nil {
		out.Logging = labelsCfg.Logging
	}
	if len(labelsCfg.StorageRaw) > 0 {
		out.StorageRaw = labelsCfg.StorageRaw
	}

	maps.Copy(out.AppsRaw, baseCfg.AppsRaw)

	for appName, labelRaw := range labelsCfg.AppsRaw {
		if appName == "podman" {
			continue
		}
		var err error
		switch appName {
		case "http":
			err = mergeRawMapKey(out.AppsRaw, appName, labelRaw, mergeHTTPApps)
		case "tls":
			err = mergeRawMapKey(out.AppsRaw, appName, labelRaw, mergeTLSApps)
		default:
			out.AppsRaw[appName] = labelRaw
		}
		if err != nil {
			return nil, fmt.Errorf("merging %s app config: %w", appName, err)
		}
	}

	return out, nil
}

func unmarshalJSONMaps[V any](baseRaw, labelRaw json.RawMessage) (map[string]V, map[string]V, error) {
	var baseMap map[string]V
	if err := json.Unmarshal(baseRaw, &baseMap); err != nil {
		return nil, nil, err
	}
	var labelMap map[string]V
	if err := json.Unmarshal(labelRaw, &labelMap); err != nil {
		return nil, nil, err
	}
	if baseMap == nil {
		baseMap = make(map[string]V)
	}
	return baseMap, labelMap, nil
}

func mergeRawMapKey(dst map[string]json.RawMessage, key string, val json.RawMessage, mergeFn func(a, b json.RawMessage) (json.RawMessage, error)) error {
	existing, exists := dst[key]
	if !exists {
		dst[key] = val
		return nil
	}
	merged, err := mergeFn(existing, val)
	if err != nil {
		return err
	}
	dst[key] = merged
	return nil
}

func concatJSONArrays(baseRaw, extraRaw json.RawMessage) (json.RawMessage, error) {
	if len(baseRaw) == 0 {
		return extraRaw, nil
	}
	if len(extraRaw) == 0 {
		return baseRaw, nil
	}
	var a, b []json.RawMessage
	if err := json.Unmarshal(baseRaw, &a); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(extraRaw, &b); err != nil {
		return nil, err
	}
	return json.Marshal(slices.Concat(a, b))
}
