package instances

import (
	"fmt"
	"strings"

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
