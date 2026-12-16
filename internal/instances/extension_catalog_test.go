package instances

import (
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func TestExtensionSettingSchemaPreservesDefaultExternal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setting v1alpha1.SettingSpec
		want    bool
	}{
		{name: "enabled", setting: v1alpha1.SettingSpec{Key: "ide", Type: "surface", DefaultExternal: true}, want: true},
		{name: "disabled", setting: v1alpha1.SettingSpec{Key: "share", Type: "surface", DefaultExternal: false}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := extensionSettingSchema(tc.setting).DefaultExternal; got != tc.want {
				t.Fatalf("DefaultExternal = %v, want %v", got, tc.want)
			}
		})
	}
}
