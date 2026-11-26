package instances

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ValidateName checks an instance name's shape. Since issue #110 a name is
// no longer a namespace or Helm release name (see StoredSpec.ID/
// Namespace), so there are no reserved namespace names to protect -- but
// it still appears in API paths, ConfigMap names and label values, so it
// stays a DNS-1123 label.
func ValidateName(name string) error {
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid instance name %q: %s", name, strings.Join(errs, "; "))
	}
	return nil
}

// ValidateVolumeRetentionPolicy checks that policy is one of the allowed
// values. Empty string ("") is normalized to "delete" and accepted.
func ValidateVolumeRetentionPolicy(policy string) error {
	switch policy {
	case "", "delete", "retain":
		return nil
	}
	return fmt.Errorf("volumeRetentionPolicy must be \"delete\" or \"retain\", got %q", policy)
}

// normalizeRetention maps empty string to "delete" (the default).
func normalizeRetention(policy string) string {
	if policy == "" {
		return "delete"
	}
	return policy
}

func validateQuantities(fields map[string]string, requiredFields ...string) error {
	required := make(map[string]bool, len(requiredFields))
	for _, field := range requiredFields {
		required[field] = true
	}
	for field, value := range fields {
		if value == "" && !required[field] {
			continue
		}
		quantity, err := resource.ParseQuantity(value)
		if err != nil {
			return fmt.Errorf("%s %q: must be a Kubernetes quantity like 5Gi", field, value)
		}
		if quantity.Sign() <= 0 {
			return fmt.Errorf("%s %q: must be greater than zero", field, value)
		}
	}
	return nil
}

