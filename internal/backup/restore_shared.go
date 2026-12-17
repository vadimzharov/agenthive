package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// HoldAnnotation marks an AgentInstance written by a restore: the
// controller only connects it (#994). Values: HoldPending, HoldNotDeployed.
const (
	HoldAnnotation  = "agenthive.io/restored"
	HoldPending     = "pending"
	HoldNotDeployed = "not-deployed"
)

// NeedsValueAnnotation marks a credential restored without its values, and
// NeedsSecretAnnotation a webhook restored without its signing secret.
const (
	NeedsValueAnnotation  = "agenthive.io/needs-value"
	NeedsSecretAnnotation = "agenthive.io/needs-secret"
)

// TemplateNameClaim is the ConfigMap that reserves a template's name for its
// owner. The API creates it with the template; a restore creates it again.
func TemplateNameClaim(owner, name string) string {
	if owner == "" {
		owner = "none:"
	}
	sum := sha256.Sum256([]byte(owner + "\x00" + strings.ToLower(strings.TrimSpace(name))))
	return "template-name-" + hex.EncodeToString(sum[:12])
}
