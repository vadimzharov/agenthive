package agenthivetls

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

const (
	SwitchGracePeriod = 5 * time.Minute
	SwitchRetireAfter = 24 * time.Hour
)

// SwitchPhase is persisted in the control namespace so a process restart
// resumes the same trust-before-serve transition.
type SwitchPhase string

const (
	SwitchStable   SwitchPhase = "stable"
	SwitchOverlap  SwitchPhase = "overlap"
	SwitchRetiring SwitchPhase = "retiring"
)

type SwitchState struct {
	Phase        SwitchPhase
	ActiveSource string
	TargetSource string
	OldCA        string
	NewCA        string
	StartedAt    time.Time
	PublishedAt  time.Time
}

// NormalizeBundle keeps complete chains while making whitespace-only changes
// immaterial to state-machine comparisons.
func NormalizeBundle(bundle []byte) string {
	parts := strings.Split(strings.TrimSpace(string(bundle)), "-----END CERTIFICATE-----")
	var normalized []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			normalized = append(normalized, part+"\n-----END CERTIFICATE-----")
		}
	}
	if len(normalized) == 0 {
		return ""
	}
	return strings.Join(normalized, "\n") + "\n"
}

func BundleHash(bundle []byte) string {
	sum := sha256.Sum256([]byte(NormalizeBundle(bundle)))
	return hex.EncodeToString(sum[:])
}

// AdvanceSwitch computes the next durable phase. Callers persist the returned
// state before publishing its bundle or changing the active serving Secret.
// RetireNow ends a retiring switch at once: only the new CA stays trusted.
func RetireNow(state SwitchState) (SwitchState, []byte, bool) {
	if state.Phase != SwitchRetiring {
		return state, nil, false
	}
	state.Phase, state.OldCA, state.TargetSource = SwitchStable, "", ""
	return state, []byte(state.NewCA), true
}

func AdvanceSwitch(state SwitchState, targetSource string, targetCA []byte, now time.Time, grace, retire time.Duration) (SwitchState, []byte, bool) {
	if grace <= 0 {
		grace = SwitchGracePeriod
	}
	if retire <= 0 {
		retire = SwitchRetireAfter
	}
	newCA := NormalizeBundle(targetCA)
	if state.Phase == "" {
		state.Phase = SwitchStable
	}
	switch state.Phase {
	case SwitchStable:
		if state.ActiveSource == "" {
			state.ActiveSource = targetSource
			state.NewCA = newCA
			return state, []byte(newCA), false
		}
		if state.ActiveSource != targetSource || BundleHash([]byte(state.NewCA)) != BundleHash([]byte(newCA)) {
			state.Phase, state.TargetSource, state.OldCA, state.NewCA, state.StartedAt, state.PublishedAt = SwitchOverlap, targetSource, NormalizeBundle([]byte(state.NewCA)), newCA, now, time.Time{}
			return state, []byte(state.OldCA + state.NewCA), false
		}
		state.NewCA = newCA
		return state, []byte(newCA), false
	case SwitchOverlap:
		if state.TargetSource != targetSource || BundleHash([]byte(state.NewCA)) != BundleHash([]byte(newCA)) {
			// ActiveSource is still serving during overlap. Keep its CA trusted
			// while replacing the pending target and restarting the grace clock.
			state.Phase, state.TargetSource, state.NewCA, state.StartedAt, state.PublishedAt = SwitchOverlap, targetSource, newCA, now, time.Time{}
			return state, []byte(state.OldCA + state.NewCA), false
		}
		if state.PublishedAt.IsZero() || now.Sub(state.PublishedAt) < grace {
			return state, []byte(state.OldCA + state.NewCA), false
		}
		state.ActiveSource, state.Phase, state.StartedAt = state.TargetSource, SwitchRetiring, now
		return state, []byte(state.OldCA + state.NewCA), true
	case SwitchRetiring:
		if state.ActiveSource != targetSource || BundleHash([]byte(state.NewCA)) != BundleHash([]byte(newCA)) {
			state.Phase, state.TargetSource, state.OldCA, state.NewCA, state.StartedAt, state.PublishedAt = SwitchOverlap, targetSource, NormalizeBundle([]byte(state.NewCA)), newCA, now, time.Time{}
			return state, []byte(state.OldCA + state.NewCA), false
		}
		if now.Sub(state.StartedAt) < retire {
			return state, []byte(state.OldCA + state.NewCA), false
		}
		state.Phase, state.OldCA, state.TargetSource = SwitchStable, "", ""
		return state, []byte(newCA), false
	default:
		state.Phase = SwitchStable
		return AdvanceSwitch(state, targetSource, targetCA, now, grace, retire)
	}
}
