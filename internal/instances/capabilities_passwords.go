package instances

import (
	"encoding/json"
	"fmt"
	"sort"
)

// surfacePasswordTargets maps each hard-coded capability to the surface key
// that carries a password. Used by routeSurfacePassword to validate that a
// password is only sent on the expected surface.
var surfacePasswordTargets = map[string]string{
	"browser":     "web",
	"code-server": "ide",
}

// surfacePasswordResult holds a single extracted surface password.
type surfacePasswordResult struct {
	SurfaceKey string // e.g. "web", "ide"
	Password   string
}

// takeSurfacePasswords removes every surface "password" from capMap (in
// place) and returns the extracted passwords keyed by capability id. The
// map value is the surface->password map for that capability (a capability
// can have multiple password surfaces). A password is a write-only value:
// it must never be stored in spec.capabilities (the CR) or returned by the
// API.
func takeSurfacePasswords(capMap map[string]json.RawMessage) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	ids := make([]string, 0, len(capMap))
	for id := range capMap {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		raw := capMap[id]
		var obj map[string]json.RawMessage
		if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil || obj == nil {
			continue // null (removal) or non-object: type validation reports it
		}
		changed := false
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			var surface map[string]json.RawMessage
			if json.Unmarshal(obj[key], &surface) != nil || surface == nil {
				continue
			}
			pwRaw, ok := surface["password"]
			if !ok {
				continue
			}
			var pw string
			if err := json.Unmarshal(pwRaw, &pw); err != nil {
				return nil, fmt.Errorf("capabilities.%s.%s.password: must be a string", id, key)
			}
			delete(surface, "password")
			b, err := json.Marshal(surface)
			if err != nil {
				return nil, err
			}
			obj[key] = b
			changed = true
			if pw != "" {
				if out[id] == nil {
					out[id] = map[string]string{}
				}
				out[id][key] = pw
			}
		}
		if changed {
			b, err := json.Marshal(obj)
			if err != nil {
				return nil, err
			}
			capMap[id] = b
		}
	}
	return out, nil
}

// routeSurfacePassword moves a password taken from the map into the flat
// write-only field, refusing a different value already set there.
func routeSurfacePassword(flat *string, flatName, mapPath, fromMap string) error {
	if fromMap == "" {
		return nil
	}
	if *flat != "" && *flat != fromMap {
		return &CapabilityConflictError{FlatField: flatName, MapPath: mapPath}
	}
	*flat = fromMap
	return nil
}

// stripSurfacePasswords is the persistence guard: whatever path built the
// map, no surface password is ever stored in spec.capabilities.
func stripSurfacePasswords(capMap map[string]json.RawMessage) {
	for id, raw := range capMap {
		var obj map[string]json.RawMessage
		if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil || obj == nil {
			continue
		}
		changed := false
		for key, sraw := range obj {
			var surface map[string]json.RawMessage
			if json.Unmarshal(sraw, &surface) != nil || surface == nil {
				continue
			}
			if _, ok := surface["password"]; ok {
				delete(surface, "password")
				if b, err := json.Marshal(surface); err == nil {
					obj[key] = b
					changed = true
				}
			}
		}
		if changed {
			if b, err := json.Marshal(obj); err == nil {
				capMap[id] = b
			}
		}
	}
}
