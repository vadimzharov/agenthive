package apiserver

import (
	"testing"
)

func TestParseShellAs(t *testing.T) {
	tests := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"", "root", false},
		{"root", "root", false},
		{"agent", "agent", false},
		{"bogus", "", true},
		{"ROOT", "", true},
		{"AGENT", "", true},
		{"admin", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parseShellAs(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Errorf("parseShellAs(%q) = %q, nil; want error", tt.input, got)
				}
				return
			}
			if err != nil {
				t.Errorf("parseShellAs(%q) returned unexpected error: %v", tt.input, err)
				return
			}
			if got != tt.want {
				t.Errorf("parseShellAs(%q) = %q; want %q", tt.input, got, tt.want)
			}
		})
	}
}
