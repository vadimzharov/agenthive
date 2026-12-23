package instances

import (
	"encoding/json"
	"testing"
)

func TestSandboxPermissionSetsCapabilitySetting(t *testing.T) {
	info := &CapabilityInfo{ID: "k8s-sandbox"}
	for _, raw := range []string{`{"permissionSets":["routes"]}`, `{"permissionSets":[]}`} {
		if err := validateCapabilitySettingsFromInfo("k8s-sandbox", json.RawMessage(raw), info); err != nil {
			t.Errorf("valid %s: %v", raw, err)
		}
	}
	for _, raw := range []string{`{"permissionSets":"routes"}`, `{"permissionSets":[1]}`} {
		if err := validateCapabilitySettingsFromInfo("k8s-sandbox", json.RawMessage(raw), info); err == nil {
			t.Errorf("accepted invalid %s", raw)
		}
	}
}
