package instances

import (
	"reflect"
	"testing"
)

func TestValidateTags(t *testing.T) {
	got, err := ValidateTags([]string{"Team:Payments", "experimental"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"experimental", "team:payments"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ValidateTags() = %v, want %v", got, want)
	}
	for _, tags := range [][]string{{"team:payments", "team:search"}, {"team", "team:payments"}, {"type:claude"}, {"bad tag"}} {
		if _, err := ValidateTags(tags); err == nil {
			t.Errorf("ValidateTags(%q) succeeded", tags)
		}
	}
}

func TestTagsRoundTripThroughCRLabels(t *testing.T) {
	want := StoredSpec{ID: "bcdfghjklmnp", Name: "tagged", Tags: []string{"experimental", "team:payments"}}
	cr := specToCR(want, "agenthive")
	if cr.Labels["tag.agenthive.io/team"] != "payments" || cr.Labels["tag.agenthive.io/experimental"] != "" {
		t.Fatalf("tag labels = %#v", cr.Labels)
	}
	got := crToSpec(cr)
	if !reflect.DeepEqual(got.Tags, want.Tags) {
		t.Fatalf("round-trip tags = %v, want %v", got.Tags, want.Tags)
	}
}
