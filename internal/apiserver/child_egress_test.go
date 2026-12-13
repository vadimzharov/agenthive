package apiserver

import (
	"reflect"
	"testing"
)

func TestChildEgressSelection(t *testing.T) {
	allowed := []string{"internet-only", "private-registry"}
	defaulted, rejected := childEgressSelection(nil, allowed)
	if len(rejected) != 0 || !reflect.DeepEqual(*defaulted, allowed) {
		t.Fatalf("default child selection = %v, rejected=%v", defaulted, rejected)
	}
	requested := []string{"private-registry"}
	selected, rejected := childEgressSelection(&requested, allowed)
	if len(rejected) != 0 || !reflect.DeepEqual(*selected, requested) {
		t.Fatalf("allowed child selection = %v, rejected=%v", selected, rejected)
	}
	outside := []string{"internet-only", "outside"}
	selected, rejected = childEgressSelection(&outside, allowed)
	if selected != nil || !reflect.DeepEqual(rejected, []string{"outside"}) {
		t.Fatalf("outside child selection = %v, rejected=%v", selected, rejected)
	}
}
