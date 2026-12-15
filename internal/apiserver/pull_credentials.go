package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func isCredentialSettingReference(ref string) bool {
	return strings.HasPrefix(ref, "toolbox catalog entry ") || ref == "agent-runtime" || strings.HasSuffix(ref, " image") || strings.Contains(ref, " fleet setting ") || strings.HasPrefix(ref, "AgentDefinition ")
}

func splitCredentialReferences(refs []string) (agents, settings []string) {
	for _, ref := range refs {
		if isCredentialSettingReference(ref) {
			settings = append(settings, ref)
		} else {
			agents = append(agents, ref)
		}
	}
	return agents, settings
}

func credentialUsageConflictMessage(agents, settings []string) string {
	var parts []string
	if len(agents) > 0 {
		parts = append(parts, fmt.Sprintf("used by agents: %s", strings.Join(agents, ", ")))
	}
	if len(settings) > 0 {
		parts = append(parts, fmt.Sprintf("used by settings: %s", strings.Join(settings, ", ")))
	}
	return strings.Join(parts, "; ")
}

func (s *Server) credentialReferenceUsage(ctx context.Context) (instances.ReferenceUsage, error) {
	usage, err := s.provisioner.ReferenceUsage(ctx)
	if err != nil {
		return usage, err
	}
	if s.templateClient != nil {
		var templates v1alpha1.AgentTemplateList
		if err := s.templateClient.List(ctx, &templates, client.InNamespace(s.definitionNS)); err != nil {
			return usage, err
		}
		owner := instances.EffectiveOwner(identityFromContext(ctx).Subject)
		admin := roleFromContext(ctx) == "admin"
		seen := map[string]map[string]bool{}
		seenVisibleNames := map[string]map[string]bool{}
		for _, tpl := range templates.Items {
			visible := admin || tpl.Spec.Shared || instances.EffectiveOwner(tpl.Spec.Owner) == owner
			var req instances.CreateRequest
			if json.Unmarshal(tpl.Spec.Instance.Raw, &req) != nil {
				continue
			}
			ids := instances.TemplateCredentialIDs(req)
			for _, id := range ids {
				if id != "" {
					if seen[id] == nil {
						seen[id] = map[string]bool{}
					}
					if seen[id][tpl.Name] {
						continue
					}
					seen[id][tpl.Name] = true
					if visible {
						if seenVisibleNames[id] == nil {
							seenVisibleNames[id] = map[string]bool{}
						}
						if !seenVisibleNames[id][tpl.Spec.Name] {
							usage.TemplateCredentials[id] = append(usage.TemplateCredentials[id], tpl.Spec.Name)
							seenVisibleNames[id][tpl.Spec.Name] = true
						}
					} else {
						usage.HiddenTemplateCredentials[id]++
					}
				}
			}
		}
	}
	if s.definitionClient != nil {
		var defs v1alpha1.AgentDefinitionList
		if err := s.definitionClient.List(ctx, &defs); err != nil {
			return usage, err
		}
		for _, def := range defs.Items {
			if id := def.Spec.Install.PullCredential; id != "" {
				usage.Credentials[id] = append(usage.Credentials[id], fmt.Sprintf("AgentDefinition %q", def.Name))
			}
		}
	}
	if s.capabilityClient != nil {
		var caps v1alpha1.AgentCapabilityList
		if err := s.capabilityClient.List(ctx, &caps); err != nil {
			return usage, err
		}
		for _, cap := range caps.Items {
			// Core capability images are owned and rendered through
			// HarnessCapabilityImages. Their generic fleet settings mirror is
			// not a second reference to the same credential.
			if cap.Name == "registry" || cap.Name == "code-server" {
				continue
			}
			values, err := s.agentSettings.GetExtensionFleetSettings(ctx, cap.Name)
			if err != nil {
				return usage, err
			}
			for key, id := range values {
				if id != "" && strings.HasSuffix(key, ".image.pullCredential") {
					usage.Credentials[id] = append(usage.Credentials[id], fmt.Sprintf("%s fleet setting %q", cap.Name, key))
				}
			}
		}
	}
	for _, refs := range usage.Credentials {
		sort.Strings(refs)
	}
	return usage, nil
}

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
	if owner == "none:" {
		return nil
	}
	if roleFromContext(ctx) != "admin" {
		return fmt.Errorf("pull credential %q must be owned by an admin", id)
	}
	if owner == instances.EffectiveOwner(actor.From(ctx)) {
		return nil
	}
	if strings.HasPrefix(owner, "local:") && s.localAuth != nil {
		if role, known := s.localAuth.RoleForSubject(owner); known && role == "admin" {
			return nil
		}
	} else if s.authMode == AuthModeLocal {
		for _, admin := range s.configuredAdminUsers {
			admin = strings.TrimSpace(admin)
			if !strings.Contains(admin, ":") {
				admin = "local:" + admin
			}
			if owner == admin {
				return nil
			}
		}
	} else {
		var subject string
		switch {
		case strings.HasPrefix(owner, "jwt:"):
			parts := strings.SplitN(strings.TrimPrefix(owner, "jwt:"), "#", 2)
			if len(parts) == 2 {
				subject = parts[1]
			}
		case strings.HasPrefix(owner, "proxy:"):
			subject = strings.TrimPrefix(owner, "proxy:")
		}
		email := ""
		if s.knownUsers != nil {
			if users, err := s.knownUsers.List(ctx); err == nil {
				for _, user := range users {
					if user.Subject == owner {
						email = user.Email
						break
					}
				}
			}
		}
		if subject != "" && computeProxyRole(subject, email, nil, nil, s.configuredAdminUsers) == "admin" {
			return nil
		}
	}
	return fmt.Errorf("pull credential %q must be owned by an admin", id)
}
