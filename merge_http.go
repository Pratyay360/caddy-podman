package caddypodman

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

func mergeHTTPApps(baseRaw, labelRaw json.RawMessage) (json.RawMessage, error) {
	baseApp, labelApp, err := unmarshalJSONMaps[json.RawMessage](baseRaw, labelRaw)
	if err != nil {
		return nil, err
	}

	for k, v := range labelApp {
		if k != "servers" {
			baseApp[k] = v
			continue
		}
		if err := mergeRawMapKey(baseApp, "servers", v, mergeHTTPServers); err != nil {
			return nil, err
		}
	}

	return json.Marshal(baseApp)
}

func mergeHTTPServers(baseRaw, labelRaw json.RawMessage) (json.RawMessage, error) {
	baseServers, labelServers, err := unmarshalJSONMaps[map[string]json.RawMessage](baseRaw, labelRaw)
	if err != nil {
		return nil, err
	}

	for _, srvName := range sortedMapKeys(labelServers) {
		labelSrv := labelServers[srvName]
		matchName, err := findMatchingServerByListen(baseServers, labelSrv)
		if err != nil {
			return nil, err
		}
		if matchName != "" {
			mergedSrv, err := mergeSingleHTTPServer(baseServers[matchName], labelSrv)
			if err != nil {
				return nil, err
			}
			baseServers[matchName] = mergedSrv
			continue
		}

		destName := srvName
		if _, collision := baseServers[destName]; collision {
			destName = uniqueServerName(baseServers, "podman_"+srvName)
		}
		baseServers[destName] = labelSrv
	}

	return json.Marshal(baseServers)
}

func findMatchingServerByListen(servers map[string]map[string]json.RawMessage, target map[string]json.RawMessage) (string, error) {
	targetListen, err := decodeListenAddrs(target["listen"])
	if err != nil {
		return "", err
	}
	if len(targetListen) == 0 {
		return "", nil
	}

	for _, name := range sortedMapKeys(servers) {
		candListen, err := decodeListenAddrs(servers[name]["listen"])
		if err != nil {
			return "", err
		}
		if slices.Equal(candListen, targetListen) {
			return name, nil
		}
	}
	return "", nil
}

func decodeListenAddrs(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var addrs []string
	if err := json.Unmarshal(raw, &addrs); err != nil {
		return nil, err
	}
	slices.Sort(addrs)
	return addrs, nil
}

func mergeSingleHTTPServer(baseSrv, labelSrv map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	merged := make(map[string]json.RawMessage, len(baseSrv)+len(labelSrv))
	maps.Copy(merged, baseSrv)

	for k, v := range labelSrv {
		switch k {
		case "routes", "tls_connection_policies":
			combined, err := concatJSONArrays(merged[k], v)
			if err != nil {
				return nil, err
			}
			merged[k] = combined
		default:
			if _, ok := merged[k]; !ok {
				merged[k] = v
			}
		}
	}
	return merged, nil
}

func uniqueServerName(servers map[string]map[string]json.RawMessage, base string) string {
	if _, exists := servers[base]; !exists {
		return base
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if _, exists := servers[cand]; !exists {
			return cand
		}
	}
}
