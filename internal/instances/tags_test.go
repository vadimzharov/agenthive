package instances

import (
	"reflect"
	"testing"
)

func TestValidateTags(t *testing.T) {
	got, err := ValidateTags([]string{" Team:Payments ", "experimental", "EXPERIMENTAL"})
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

func TestValidateTagsErrorsAndLimit(t *testing.T) {
	tests := []struct {
		tags []string
		want string
	}{
		{[]string{"bad tag"}, "tag \"bad tag\" is invalid; use a plain tag or key:value with 1-63 lowercase letters, digits, '-', '_' or '.' and alphanumeric ends"},
		{[]string{"type:claude"}, "tag key \"type\" is reserved"},
		{[]string{"team:one", "team:two"}, "tags may contain only one value for key \"team\""},
		{make([]string, 21), "tags must contain at most 20 entries"},
	}
	for _, tt := range tests {
		_, err := ValidateTags(tt.tags)
		if err == nil || err.Error() != tt.want {
			t.Errorf("ValidateTags error = %v, want %q", err, tt.want)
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
