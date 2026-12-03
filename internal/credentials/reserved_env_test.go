package credentials

import (
	"encoding/base64"
	"testing"
)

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

func TestValidateFileCredential(t *testing.T) {
	if _, err := ValidateFileCredential("kubeconfig.yaml", "KUBECONFIG", "aGVsbG8="); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, env, data string }{{"../escape", "", ""}, {"bad/name", "", ""}, {"safe", "HOME", ""}, {"safe", "", "!!!!"}} {
		if _, err := ValidateFileCredential(tc.name, tc.env, tc.data); err == nil {
			t.Errorf("accepted invalid file credential %+v", tc)
		}
	}
	large := base64.StdEncoding.EncodeToString(make([]byte, MaxFileCredentialBytes+1))
	if _, err := ValidateFileCredential("safe", "", large); err == nil {
		t.Fatal("accepted oversized file")
	}
	boundary := base64.StdEncoding.EncodeToString(make([]byte, MaxFileCredentialBytes))
	if decoded, err := ValidateFileCredential("safe", "", boundary); err != nil || len(decoded) != MaxFileCredentialBytes {
		t.Fatalf("64 KiB boundary rejected: size=%d err=%v", len(decoded), err)
	}
}
