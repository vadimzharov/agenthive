// Package role provides a context key for the caller's role string
// ("admin", "user"). Used by the instances package to enforce field gating
// (issue #228) without depending on apiserver.
package role

import "context"

// Key is the context key for the role string.
type key struct{}

// With returns a context carrying the role string.
func With(ctx context.Context, r string) context.Context {
	return context.WithValue(ctx, key{}, r)
}

// IsAdmin reports whether the caller's role is "admin".
func IsAdmin(ctx context.Context) bool {
	if r, ok := ctx.Value(key{}).(string); ok {
		return r == "admin"
	}
	return false
}
