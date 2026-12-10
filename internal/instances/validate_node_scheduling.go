package instances

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/util/validation"
)

// maxNodeSelectorEntries is the maximum number of node selector entries.
const maxNodeSelectorEntries = 20

// maxTolerations is the maximum number of toleration entries.
const maxTolerations = 20

// validateNodeScheduling validates nodeSelector and tolerations values.
// It checks label key/value rules, operator/effect enums, and size limits.
func validateNodeScheduling(ns map[string]string, tolerations []Toleration) error {
	if len(ns) > maxNodeSelectorEntries {
		return fmt.Errorf("nodeSelector has %d entries (maximum %d)", len(ns), maxNodeSelectorEntries)
	}
	for k, v := range ns {
		if errs := validation.IsQualifiedName(k); len(errs) > 0 {
			return fmt.Errorf("nodeSelector key %q: %s", k, quoteComma(errs))
		}
		if errs := validation.IsValidLabelValue(v); len(errs) > 0 {
			return fmt.Errorf("nodeSelector[%q] value: %s", k, quoteComma(errs))
		}
	}
	if len(tolerations) > maxTolerations {
		return fmt.Errorf("tolerations has %d entries (maximum %d)", len(tolerations), maxTolerations)
	}
	for i, t := range tolerations {
		if err := validateToleration(i, t); err != nil {
			return err
		}
	}
	return nil
}

func validateToleration(idx int, t Toleration) error {
	prefix := fmt.Sprintf("tolerations[%d]", idx)

	// Operator validation.
	op := t.Operator
	if op == "" {
		op = "Equal"
	}
	if op != "Equal" && op != "Exists" {
		return fmt.Errorf("%s.operator: must be Equal or Exists", prefix)
	}

	// Empty key requires Exists operator.
	if t.Key == "" && op != "Exists" {
		return fmt.Errorf("%s.key: empty key requires operator Exists", prefix)
	}

	// Value only with Equal.
	if t.Value != "" && op != "Equal" {
		return fmt.Errorf("%s.value: only valid with operator Equal", prefix)
	}

	// Value must be empty with Exists.
	if op == "Exists" && t.Value != "" {
		return fmt.Errorf("%s.value: must be empty with operator Exists", prefix)
	}

	// Effect validation.
	effect := t.Effect
	allowedEffects := []string{"", "NoSchedule", "PreferNoSchedule", "NoExecute"}
	if !slices.Contains(allowedEffects, effect) {
		return fmt.Errorf("%s.effect: must be NoSchedule, PreferNoSchedule, or NoExecute", prefix)
	}

	// tolerationSeconds only with NoExecute.
	if t.TolerationSeconds != nil && effect != "NoExecute" {
		return fmt.Errorf("%s.tolerationSeconds: only valid with effect NoExecute", prefix)
	}

	return nil
}

func quoteComma(errs []string) string {
	quoted := make([]string, len(errs))
	for i, e := range errs {
		quoted[i] = e
	}
	return joinStrings(quoted, ", ")
}

func joinStrings(ss []string, sep string) string {
	if len(ss) == 0 {
		return ""
	}
	out := ss[0]
	for i := 1; i < len(ss); i++ {
		out += sep + ss[i]
	}
	return out
}
