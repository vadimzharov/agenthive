package instances

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateCustomPodLabels(t *testing.T) {
	tests := []struct {
		name   string
		labels map[string]string
		want   string
	}{
		{name: "valid", labels: map[string]string{"team": "payments", "mykubernetes.io/owner": "platform"}},
		{name: "too many", labels: map[string]string{
			"a": "1", "b": "1", "c": "1", "d": "1", "e": "1", "f": "1", "g": "1", "h": "1", "i": "1", "j": "1", "k": "1", "l": "1", "m": "1", "n": "1", "o": "1", "p": "1", "q": "1", "r": "1", "s": "1", "t": "1", "u": "1",
		}, want: "maximum 20"},
		{name: "bad key", labels: map[string]string{"bad key": "x"}, want: `label key "bad key" is invalid`},
		{name: "bad value", labels: map[string]string{"team": "bad/value"}, want: `label key "team" has invalid value`},
		{name: "reserved app", labels: map[string]string{"app": "custom"}, want: "reserved"},
		{name: "reserved subdomain", labels: map[string]string{"x.kubernetes.io/team": "payments"}, want: "reserved domain"},
		{name: "reserved builtin", labels: map[string]string{"controller-uid": "custom"}, want: "reserved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCustomPodLabels(tt.labels)
			if tt.want == "" && err != nil {
				t.Fatalf("validateCustomPodLabels() error = %v", err)
			}
			if tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("validateCustomPodLabels() error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestValidateCustomPodLabelsUsesSortedKeys(t *testing.T) {
	labels := map[string]string{"z bad": "x", "a bad": "x"}
	first := validateCustomPodLabels(labels)
	if first == nil || !strings.Contains(first.Error(), `label key "a bad"`) {
		t.Fatalf("error = %v, want the lexically first key", first)
	}
	for i := 0; i < 50; i++ {
		if err := validateCustomPodLabels(labels); err == nil || !errors.Is(err, first) && err.Error() != first.Error() {
			t.Fatalf("validation error changed: %v, want %v", err, first)
		}
	}
}
