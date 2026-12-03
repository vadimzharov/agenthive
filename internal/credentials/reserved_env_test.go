package credentials

import "testing"

func TestReservedEnvNames(t *testing.T) {
	for _, k := range []string{"HOME", "PATH", "TZ", "ANTHROPIC_BASE_URL", "AGENTHIVE_ANYTHING"} {
		if !IsReservedEnvName(k) {
			t.Errorf("%q not reserved", k)
		}
	}
	for _, k := range []string{"ANTHROPIC_API_KEY", "CUSTOM_VALUE"} {
		if IsReservedEnvName(k) {
			t.Errorf("%q unexpectedly reserved", k)
		}
	}
	if err := ValidateEnvValues(map[string]string{"HOME": "x"}); err == nil {
		t.Fatal("accepted HOME")
	}
	if err := ValidateEnvValues(map[string]string{"ANTHROPIC_API_KEY": "x"}); err != nil {
		t.Fatal(err)
	}
}
