package agenthivetls

import (
	"strings"
	"testing"
	"time"
)

func TestReadRotationPolicy(t *testing.T) {
	values := map[string]string{"AGENTHIVE_INTERNAL_TLS_CA_VALIDITY": "10m", "AGENTHIVE_INTERNAL_TLS_CA_RENEW_BEFORE": "2m", "AGENTHIVE_INTERNAL_TLS_SWITCH_GRACE": "3s", "AGENTHIVE_INTERNAL_TLS_SWITCH_RETIRE": "5s"}
	p, set, err := ReadRotationPolicy(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	if err != nil || !set {
		t.Fatalf("ReadRotationPolicy() = (%+v, %v, %v)", p, set, err)
	}
	if p.CAValidity != 10*time.Minute || p.RenewBefore != 2*time.Minute || p.Grace != 3*time.Second || p.Retire != 5*time.Second {
		t.Fatalf("unexpected policy: %+v", p)
	}
	defaults, set, err := ReadRotationPolicy(func(string) (string, bool) { return "", false })
	if err != nil || set || defaults.CAValidity != CAValidity || defaults.Grace != SwitchGracePeriod || defaults.Retire != SwitchRetireAfter {
		t.Fatalf("unexpected defaults: %+v set=%v err=%v", defaults, set, err)
	}
}

func TestReadRotationPolicyRejectsInvalidDurations(t *testing.T) {
	for _, value := range []string{"nonsense", "0s", "-1m"} {
		t.Run(strings.ReplaceAll(value, "/", "_"), func(t *testing.T) {
			_, _, err := ReadRotationPolicy(func(k string) (string, bool) { return value, k == "AGENTHIVE_INTERNAL_TLS_CA_VALIDITY" })
			if err == nil || !strings.Contains(err.Error(), "AGENTHIVE_INTERNAL_TLS_CA_VALIDITY") {
				t.Fatalf("expected clear validation error, got %v", err)
			}
		})
	}
}

func TestReadRotationPolicyRequiresRenewalThresholdBelowValidity(t *testing.T) {
	values := map[string]string{"AGENTHIVE_INTERNAL_TLS_CA_VALIDITY": "1h", "AGENTHIVE_INTERNAL_TLS_CA_RENEW_BEFORE": "1h"}
	_, _, err := ReadRotationPolicy(func(k string) (string, bool) { v, ok := values[k]; return v, ok })
	if err == nil || !strings.Contains(err.Error(), "must be less than") {
		t.Fatalf("expected renewal threshold validation error, got %v", err)
	}
}

func TestGenerateWithCAValidity(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sec, err := GenerateWithCAValidity("agenthive", "control", "cluster.local", now, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	expiry, err := CAExpiry(sec)
	if err != nil {
		t.Fatal(err)
	}
	if !expiry.Equal(now.Add(10 * time.Minute)) {
		t.Fatalf("CA expiry = %s", expiry)
	}
	if _, err := GenerateWithCAValidity("agenthive", "control", "cluster.local", now, 0); err == nil {
		t.Fatal("expected non-positive validity error")
	}
}
