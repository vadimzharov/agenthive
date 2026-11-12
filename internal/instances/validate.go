package instances

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// reservedNames can't be used as instance names: they'd collide with
// namespaces the cluster or AgentHive itself needs, which would let an
// admin accidentally (or an attacker deliberately) point an opencode
// instance's namespace at something it has no business touching.
var reservedNames = map[string]bool{
	"default":         true,
	"kube-system":     true,
	"kube-public":     true,
	"kube-node-lease": true,
}

// ValidateName checks an instance name is safe to use directly as both a
// Kubernetes namespace and a Helm release name.
func ValidateName(name string) error {
	if reservedNames[name] {
		return fmt.Errorf("%q is a reserved namespace name", name)
	}
	if strings.HasPrefix(name, "kube-") {
		return fmt.Errorf("names starting with \"kube-\" are reserved")
	}
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid instance name %q: %s", name, strings.Join(errs, "; "))
	}
	return nil
}

// validateK8sSandboxNamespace checks a k8sSandbox namespace name is safe
// to hand to ensureK8sSandbox -- same format/reserved-name rules as
// ValidateName (it's still just a Kubernetes namespace name), plus one
// more: it must not be instanceName itself. Without that check, a sandbox
// namespace equal to the instance's own name would race
// ensureK8sSandbox's existence check against ensureNamespace's own
// create -- whichever ran first would make the other fail confusingly,
// instead of this clear, specific error.
func validateK8sSandboxNamespace(namespace, instanceName string) error {
	if namespace == "" {
		return fmt.Errorf("k8sSandboxNamespace is required when k8sSandboxEnabled is true")
	}
	if namespace == instanceName {
		return fmt.Errorf("k8sSandboxNamespace can't be the instance's own namespace (%q) -- choose a different name", instanceName)
	}
	if err := ValidateName(namespace); err != nil {
		return fmt.Errorf("invalid k8sSandboxNamespace: %w", err)
	}
	return nil
}
