// Package actor provides a context key for the actor string that identifies
// who made an API call, used by store write paths to stamp updatedBy/updatedAt
// annotations (issue #223).
package actor

import "context"

// Key is the context key for the actor string.
type key struct{}

// With returns a context carrying the actor string.
func With(ctx context.Context, a string) context.Context {
	return context.WithValue(ctx, key{}, a)
}

// From returns the actor string from ctx, or "" if not set.
func From(ctx context.Context) string {
	if a, ok := ctx.Value(key{}).(string); ok {
		return a
	}
	return ""
}
