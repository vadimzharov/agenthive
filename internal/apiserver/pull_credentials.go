package apiserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// adminOwnedPullCredential reports whether a registry credential may be
// copied into tenant namespaces. Only caller-owned, auth-off, or positively
// configured admin-owned credentials qualify; proxy group membership cannot
// be resolved offline and therefore grants no ownership here.
func (s *Server) adminOwnedPullCredential(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	cred, found, err := s.creds.CredentialByID(ctx, id)
	if err != nil {
		return fmt.Errorf("checking pull credential %q: %w", id, err)
	}
	if !found {
		return fmt.Errorf("pull credential %q does not exist", id)
	}
	if cred.Kind != string(credentials.KindRegistry) {
		return fmt.Errorf("pull credential %q must be a registry credential", id)
	}
	owner := strings.TrimSpace(cred.Owner)
	if owner == "none:" || owner == instances.EffectiveOwner(actor.From(ctx)) {
		return nil
	}
	for _, admin := range s.configuredAdminUsers {
		admin = strings.TrimSpace(admin)
		if s.authMode == AuthModeLocal {
			if !strings.Contains(admin, ":") {
				admin = "local:" + admin
			}
			if owner == admin {
				return nil
			}
		} else if owner == admin {
			return nil
		}
	}
	return fmt.Errorf("pull credential %q must be owned by an admin", id)
}
