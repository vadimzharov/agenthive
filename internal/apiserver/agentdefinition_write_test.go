package apiserver

import (
	"strings"
	"testing"
)

func TestSanitizeDefinitionSVG(t *testing.T) {
	tests := []struct {
		name, svg string
		wantErr   bool
	}{
		{"allowed shapes", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><g fill="currentColor"><path d="M0 0h10v10z"/><circle cx="5" cy="5" r="2"/></g><title>agent</title></svg>`, false},
		{"script", `<svg><script>alert(1)</script></svg>`, true},
		{"foreign object", `<svg><foreignObject/></svg>`, true},
		{"event handler", `<svg onload="alert(1)"/>`, true},
		{"style", `<svg><path style="fill:red"/></svg>`, true},
		{"href", `<svg><a href="https://example.com"/></svg>`, true},
		{"xlink", `<svg xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="#x"/></svg>`, true},
		{"external url", `<svg><path fill="url(https://example.com/a)"/></svg>`, true},
		{"doctype", `<!DOCTYPE svg><svg/>`, true},
		{"entity", `<!DOCTYPE svg [<!ENTITY x "y">]><svg><title>&x;</title></svg>`, true},
		{"unknown element", `<svg><animate/></svg>`, true},
		{"unknown attribute", `<svg data-x="y"/>`, true},
		{"malformed", `<svg><path></svg>`, true},
		{"too large", `<svg><title>` + strings.Repeat("x", 16*1024) + `</title></svg>`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sanitizeDefinitionSVG(tt.svg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("sanitize error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && (!strings.HasPrefix(got, "<svg") || strings.Contains(strings.ToLower(got), "script")) {
				t.Fatalf("unexpected sanitized SVG: %s", got)
			}
		})
	}
}
