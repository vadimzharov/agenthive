package credentials

import "testing"

func TestReservedEnvNames(t *testing.T) {
	for _, k := range []string{"HOME", "PATH", "TZ", "AGENTHIVE_ANYTHING"} {
		if !IsReservedEnvName(k) {
			t.Errorf("%q not reserved", k)
		}
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL", "CUSTOM_VALUE"} {
		if IsReservedEnvName(k) {
			t.Errorf("%q unexpectedly reserved", k)
		}
	}
	if err := ValidateEnvValues(map[string]string{"HOME": "x"}); err == nil {
		t.Fatal("accepted HOME")
	}
	if err := ValidateEnvValues(map[string]string{"ANTHROPIC_API_KEY": "x", "ANTHROPIC_BASE_URL": "x"}); err != nil {
		t.Fatal(err)
	}
}
