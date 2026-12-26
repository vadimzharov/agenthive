package instances

import (
	"slices"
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

func TestExtensionSurfaceAuthModesFollowSignInDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name      string
		signIn    *v1alpha1.SurfaceSignInSpec
		wantModes []string
	}{
		{name: "supported", signIn: &v1alpha1.SurfaceSignInSpec{Method: "basic"}, wantModes: []string{"password", "agenthive"}},
		{name: "password only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &v1alpha1.AgentCapability{Spec: v1alpha1.AgentCapabilitySpec{
				Settings: []v1alpha1.SettingSpec{{Key: "share", Type: "surface"}},
				Agent:    &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "share", Port: 8080, SignIn: tc.signIn}}},
			}}
			got := capabilityToInfo(cap, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
			if len(got.Settings) != 1 {
				t.Fatalf("settings = %+v", got.Settings)
			}
			if !slices.Equal(got.Settings[0].AuthModes, tc.wantModes) {
				t.Fatalf("authModes = %v, want %v", got.Settings[0].AuthModes, tc.wantModes)
			}
		})
	}
}
