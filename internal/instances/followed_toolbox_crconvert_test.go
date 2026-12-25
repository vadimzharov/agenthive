package instances

import "testing"

func TestFollowedToolboxImageIDCRRoundTrip(t *testing.T) {
	want := "stable-catalog-id"
	spec := StoredSpec{ID: "abc123", Name: "agent", Namespace: "hive-abc123", FollowedToolboxImageID: want}
	got := crToSpec(specToCR(spec, spec.Namespace))
	if got.FollowedToolboxImageID != want {
		t.Fatalf("followed toolbox image ID = %q, want %q", got.FollowedToolboxImageID, want)
	}
}
