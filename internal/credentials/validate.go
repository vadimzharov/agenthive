package credentials

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// ValidateName checks a credential name is safe to use as a Kubernetes
// object name component (it becomes part of both a ConfigMap and a Secret
// name -- see store.go/manager.go). Deliberately the same DNS-1123-label
// rule instances.ValidateName uses for instance names, duplicated rather
// than imported: these two packages have no real reason to depend on each
// other, and the rule itself is simple enough that copying it is cheaper
// than the coupling.
func ValidateName(name string) error {
	if strings.HasPrefix(name, "kube-") {
		return fmt.Errorf("names starting with \"kube-\" are reserved")
	}
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid credential name %q: %s", name, strings.Join(errs, "; "))
	}
	return nil
}
