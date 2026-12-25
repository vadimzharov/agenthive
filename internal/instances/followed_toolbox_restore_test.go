package instances

import "testing"

func TestMatchFollowedToolboxImageForRestore(t *testing.T) {
	images := []HarnessToolImage{
		{ID: "other-id", Name: "Developer", Repository: "other/tools", Tag: "v9"},
		{ID: "stable-id", Name: "Renamed", Repository: "new/tools", Tag: "v2"},
	}
	cases := []struct {
		name string
		spec StoredSpec
		want string
	}{
		{name: "same ID survives rename and wins over same-name image", spec: StoredSpec{FollowedToolboxImageID: "stable-id", FollowedToolboxImageName: "Developer"}, want: "stable-id"},
		{name: "other install matches by name", spec: StoredSpec{FollowedToolboxImageID: "missing-id", FollowedToolboxImageName: "Developer"}, want: "other-id"},
		{name: "no match stays pinned", spec: StoredSpec{FollowedToolboxImageID: "missing-id", FollowedToolboxImageName: "missing-name"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := matchFollowedToolboxImage(tc.spec, images)
			if tc.want == "" {
				if got != nil {
					t.Fatalf("match = %#v, want nil", got)
				}
				return
			}
			if got == nil || got.ID != tc.want {
				t.Fatalf("match = %#v, want ID %q", got, tc.want)
			}
		})
	}
}
