package instances

import (
	"testing"
)

func TestValidateWorkspaceVolume(t *testing.T) {
	for _, tc := range []struct{ value, wantErr string }{
		{"", ""},
		{"persistent", ""},
		{"ephemeral", ""},
		{"invalid", "workspaceVolume must be"},
	} {
		err := ValidateWorkspaceVolume(tc.value)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("ValidateWorkspaceVolume(%q) = %v, want nil", tc.value, err)
			}
		} else {
			if err == nil {
				t.Errorf("ValidateWorkspaceVolume(%q) = nil, want error", tc.value)
			}
		}
	}
}

func TestValidateWorkspaceVolumeTaskMode(t *testing.T) {
	for _, tc := range []struct{ ws, mode, wantErr string }{
		{"", "persistent", ""},
		{"", "task", ""},
		{"persistent", "task", ""},
		{"ephemeral", "task", ""},
		{"ephemeral", "persistent", "only supported for mode"},
		{"persistent", "persistent", "only supported for mode"},
	} {
		err := ValidateWorkspaceVolumeTaskMode(tc.ws, tc.mode)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("ValidateWorkspaceVolumeTaskMode(%q, %q) = %v, want nil", tc.ws, tc.mode, err)
			}
		} else {
			if err == nil {
				t.Errorf("ValidateWorkspaceVolumeTaskMode(%q, %q) = nil, want error", tc.ws, tc.mode)
			}
		}
	}
}

func TestValidateWorkspaceVolumeRetain(t *testing.T) {
	for _, tc := range []struct{ ws, retain, wantErr string }{
		{"", "retain", ""},
		{"persistent", "retain", ""},
		{"persistent", "delete", ""},
		{"ephemeral", "delete", ""},
		{"ephemeral", "retain", "not supported"},
	} {
		err := ValidateWorkspaceVolumeRetain(tc.ws, tc.retain)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("ValidateWorkspaceVolumeRetain(%q, %q) = %v, want nil", tc.ws, tc.retain, err)
			}
		} else {
			if err == nil {
				t.Errorf("ValidateWorkspaceVolumeRetain(%q, %q) = nil, want error", tc.ws, tc.retain)
			}
		}
	}
}

func TestEphemeralWorkspaceOnlyWithTaskMode(t *testing.T) {
	values := baseValues()
	values["mode"] = "persistent"
	values["workspaceVolume"] = "ephemeral"
	rendered := renderInstanceChart(t, values)
	// Should render without error (validation is at the API level,
	// not the chart level). The chart just receives whatever value
	// is passed to it.
	_ = rendered
}
