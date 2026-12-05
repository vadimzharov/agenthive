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
