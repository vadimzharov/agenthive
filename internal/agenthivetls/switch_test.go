package agenthivetls

import (
	"testing"
	"time"
)

func TestAdvanceSwitchPublishesBeforeServingAndRetiresAfterGrace(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	state := SwitchState{Phase: SwitchStable, ActiveSource: "builtin", NewCA: "builtin-ca\n"}
	state, bundle, activate := AdvanceSwitch(state, "cert-manager", []byte("external-ca"), now, time.Minute, 2*time.Hour)
	if activate || state.Phase != SwitchOverlap || bundle == nil {
		t.Fatalf("first step = %#v, activate %v", state, activate)
	}
	state.PublishedAt = now // successful publication completed
	state, _, activate = AdvanceSwitch(state, "cert-manager", []byte("external-ca"), now.Add(time.Minute-time.Second), time.Minute, 2*time.Hour)
	if activate || state.ActiveSource != "builtin" {
		t.Fatalf("served too early: %#v", state)
	}
	state, _, activate = AdvanceSwitch(state, "cert-manager", []byte("external-ca"), now.Add(time.Minute), time.Minute, 2*time.Hour)
	if !activate || state.ActiveSource != "cert-manager" || state.Phase != SwitchRetiring {
		t.Fatalf("did not commit source: %#v activate=%v", state, activate)
	}
	state, bundle, _ = AdvanceSwitch(state, "cert-manager", []byte("external-ca"), now.Add(2*time.Hour+time.Minute), time.Minute, 2*time.Hour)
	if state.Phase != SwitchStable || string(bundle) != NormalizeBundle([]byte("external-ca")) {
		t.Fatalf("did not retire old CA: %#v bundle=%q", state, bundle)
	}
}

func TestRetireNow(t *testing.T) {
	state := SwitchState{Phase: SwitchRetiring, ActiveSource: "cert-manager", TargetSource: "cert-manager", OldCA: "old", NewCA: "new"}
	got, bundle, changed := RetireNow(state)
	if !changed || got.Phase != SwitchStable || got.OldCA != "" || got.TargetSource != "" || string(bundle) != "new" {
		t.Fatalf("RetireNow = %#v, %q, %v", got, bundle, changed)
	}
	if _, _, changed := RetireNow(SwitchState{Phase: SwitchStable}); changed {
		t.Fatal("RetireNow changed stable state")
	}
}

func TestAdvanceSwitchTargetChangeDuringOverlapKeepsServingCA(t *testing.T) {
	now := time.Now()
	state := SwitchState{Phase: SwitchOverlap, ActiveSource: "builtin", TargetSource: "cert-manager", OldCA: "ca-a", NewCA: "ca-b", StartedAt: now}
	next, bundle, activate := AdvanceSwitch(state, "cert-manager", []byte("ca-c"), now.Add(time.Second), time.Minute, time.Hour)
	if activate || next.OldCA != "ca-a" || next.NewCA != NormalizeBundle([]byte("ca-c")) {
		t.Fatalf("unexpected transition: %#v activate=%v", next, activate)
	}
	if string(bundle) != next.OldCA+next.NewCA {
		t.Fatalf("bundle does not include serving and pending CAs")
	}
}

func TestBundleHashIncludesWholeChain(t *testing.T) {
	a := []byte("-----BEGIN CERTIFICATE-----\na\n-----END CERTIFICATE-----\n-----BEGIN CERTIFICATE-----\nb\n-----END CERTIFICATE-----")
	b := []byte("-----BEGIN CERTIFICATE-----\na\n-----END CERTIFICATE-----\n-----BEGIN CERTIFICATE-----\nc\n-----END CERTIFICATE-----")
	if BundleHash(a) == BundleHash(b) {
		t.Fatal("bundle hash ignored a chain member")
	}
	if BundleHash(a) != BundleHash([]byte(" \n"+string(a)+"\n")) {
		t.Fatal("bundle hash changed with surrounding whitespace")
	}
}
