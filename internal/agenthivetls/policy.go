package agenthivetls

import (
	"fmt"
	"os"
	"time"
)

// RotationPolicy contains the environment-configurable CA and switch timings.
type RotationPolicy struct{ CAValidity, RenewBefore, Grace, Retire time.Duration }

// ReadRotationPolicy parses test-only timing overrides. Invalid configured
// values are startup errors rather than silently changing rotation behavior.
func ReadRotationPolicy(lookup func(string) (string, bool)) (RotationPolicy, bool, error) {
	p := RotationPolicy{CAValidity: CAValidity, RenewBefore: 365 * 24 * time.Hour, Grace: SwitchGracePeriod, Retire: SwitchRetireAfter}
	set := false
	for _, item := range []struct {
		name   string
		target *time.Duration
	}{
		{"AGENTHIVE_TLS_CA_VALIDITY", &p.CAValidity}, {"AGENTHIVE_TLS_CA_RENEW_BEFORE", &p.RenewBefore},
		{"AGENTHIVE_TLS_SWITCH_GRACE", &p.Grace}, {"AGENTHIVE_TLS_SWITCH_RETIRE_AFTER", &p.Retire},
	} {
		value, ok := lookup(item.name)
		if !ok {
			continue
		}
		set = true
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return RotationPolicy{}, set, fmt.Errorf("%s must be a positive Go duration", item.name)
		}
		*item.target = d
	}
	return p, set, nil
}

func rotationPolicyFromEnv() (RotationPolicy, bool, error) { return ReadRotationPolicy(os.LookupEnv) }
