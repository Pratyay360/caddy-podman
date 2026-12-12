package caddypodman

import (
	"encoding/json"
	"slices"
)

func mergeTLSApps(baseRaw, labelRaw json.RawMessage) (json.RawMessage, error) {
	baseTLS, labelTLS, err := unmarshalJSONMaps[json.RawMessage](baseRaw, labelRaw)
	if err != nil {
		return nil, err
	}

	for k, v := range labelTLS {
		switch k {
		case "certificates":
			err = mergeRawMapKey(baseTLS, k, v, mergeTLSCertificates)
		case "automation":
			err = mergeRawMapKey(baseTLS, k, v, mergeTLSAutomation)
		default:
			baseTLS[k] = v
			err = nil
		}
		if err != nil {
			return nil, err
		}
	}

	return json.Marshal(baseTLS)
}

func mergeTLSCertificates(baseRaw, labelRaw json.RawMessage) (json.RawMessage, error) {
	baseCerts, labelCerts, err := unmarshalJSONMaps[json.RawMessage](baseRaw, labelRaw)
	if err != nil {
		return nil, err
	}

	for k, v := range labelCerts {
		if k == "automate" {
			raw, err := mergeUniqueStringArrays(baseCerts[k], v)
			if err != nil {
				return nil, err
			}
			baseCerts[k] = raw
			continue
		}
		if existing, ok := baseCerts[k]; ok {
			if combined, err := concatJSONArrays(existing, v); err == nil {
				baseCerts[k] = combined
				continue
			}
		}
		baseCerts[k] = v
	}

	return json.Marshal(baseCerts)
}

func mergeUniqueStringArrays(baseRaw, extraRaw json.RawMessage) (json.RawMessage, error) {
	var baseList, extraList []string
	if len(baseRaw) > 0 {
		if err := json.Unmarshal(baseRaw, &baseList); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(extraRaw, &extraList); err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(baseList)+len(extraList))
	combined := make([]string, 0, len(baseList)+len(extraList))
	for _, s := range slices.Concat(baseList, extraList) {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		combined = append(combined, s)
	}
	slices.Sort(combined)
	return json.Marshal(combined)
}

func mergeTLSAutomation(baseRaw, labelRaw json.RawMessage) (json.RawMessage, error) {
	baseAuto, labelAuto, err := unmarshalJSONMaps[json.RawMessage](baseRaw, labelRaw)
	if err != nil {
		return nil, err
	}

	for k, v := range labelAuto {
		if k != "policies" {
			baseAuto[k] = v
			continue
		}
		if err := mergeRawMapKey(baseAuto, "policies", v, mergeAutomationPolicies); err != nil {
			return nil, err
		}
	}

	return json.Marshal(baseAuto)
}

func mergeAutomationPolicies(basePoliciesRaw, labelPoliciesRaw json.RawMessage) (json.RawMessage, error) {
	var basePolicies, labelPolicies []json.RawMessage
	if err := json.Unmarshal(basePoliciesRaw, &basePolicies); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(labelPoliciesRaw, &labelPolicies); err != nil {
		return nil, err
	}

	// Subject-specific policies must come before catch-all policies so
	// per-site overrides are matched before global defaults.
	var withSubjects, catchAll []json.RawMessage
	for _, p := range slices.Concat(labelPolicies, basePolicies) {
		hasSubj, err := policyHasSubjects(p)
		if err != nil {
			return nil, err
		}
		if hasSubj {
			withSubjects = append(withSubjects, p)
		} else {
			catchAll = append(catchAll, p)
		}
	}
	return json.Marshal(slices.Concat(withSubjects, catchAll))
}

func policyHasSubjects(raw json.RawMessage) (bool, error) {
	var obj struct {
		Subjects []string `json:"subjects"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false, err
	}
	return len(obj.Subjects) > 0, nil
}
