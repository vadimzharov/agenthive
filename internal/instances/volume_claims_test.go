package instances

import "testing"

func TestVolumeClaimNameDefaultsAndOverride(t *testing.T) {
	spec := StoredSpec{Namespace: "hive-abc"}
	if got := volumeClaimName(spec, "data"); got != "hive-abc-data" {
		t.Fatalf("default claim = %q", got)
	}
	spec.VolumeClaimNames = map[string]string{"data": "data-opencode-01-0"}
	if got := volumeClaimName(spec, "data"); got != "data-opencode-01-0" {
		t.Fatalf("overridden claim = %q", got)
	}
}
