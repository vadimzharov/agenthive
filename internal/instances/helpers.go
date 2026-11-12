package instances

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
)

// quantity parses a resource.Quantity from a ProvisionerConfig default.
// Panics on a malformed value -- acceptable here since these only ever come
// from hardcoded defaults or operator-supplied config at startup (see
// config.go's Defaults()), never from end-user input; a typo gets caught
// immediately on AgentHive's first request rather than silently
// producing a zero quota.
func quantity(s string) resource.Quantity {
	return resource.MustParse(s)
}

// upsert runs create, falling back to update on AlreadyExists.
func upsert(ctx context.Context, create, update func() error) error {
	err := create()
	if apierrors.IsAlreadyExists(err) {
		return update()
	}
	return err
}
