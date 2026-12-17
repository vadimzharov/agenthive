// Package credentials implements the reusable secrets library: SSH
// deploy-key sets and env-var bundles an admin creates once and attaches to
// any number of opencode instances, instead of re-pasting the same key/
// token into every instance's create form.
//
// Actual secret material lives as a Kubernetes Secret in AgentHive's
// own namespace (see Manager) -- this is a deliberate change from
// instances.StoredSpec's "never persist secret material in AgentHive's
// own storage" rule: the whole point of a reusable library is that the
// value is stored once centrally and read back many times, so it has to
// live somewhere durable. It's still a plain k8s Secret (same trust
// boundary AgentHive already operates in, same RBAC it already holds),
// not a new kind of exposure -- but it does mean AgentHive's own
// namespace is now a higher-value target than it was before this package
// existed. See this repo's docs/reference/security.md.
package credentials

import "time"

type Kind string

type FileMaterial struct {
	ID       string
	FileName string
	EnvVar   string
	Content  []byte
}

const (
	KindSSH      Kind = "ssh"
	KindEnv      Kind = "env"
	KindRegistry Kind = "registry"
	KindFile     Kind = "file"
)

// Credential is what the API/UI sees: metadata only, never the secret
// values themselves (mirrors instances.StoredSpec's HasSSHKey/
// EnvSecretKeys -- "that it's configured and what the env keys are called",
// not what they're set to).
type Credential struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   Kind   `json:"kind"`
	Owner  string `json:"owner"`
	Shared bool   `json:"shared"`
	// EnvKeys is only populated for Kind == KindEnv -- the env var names
	// this bundle sets, so the UI can show e.g. "GH_TOKEN, LLM_API_KEY"
	// without ever seeing the values.
	EnvKeys      []string `json:"envKeys,omitempty"`
	ReservedKeys []string `json:"reservedKeys,omitempty"`
	// RegistryServer is only populated for Kind == KindRegistry -- the
	// registry hostname this credential authenticates against (e.g.
	// "ghcr.io"), same "what it's for, never the value" reasoning as
	// EnvKeys above (the username/password themselves never round-trip).
	RegistryServer string    `json:"registryServer,omitempty"`
	FileName       string    `json:"fileName,omitempty"`
	Size           int       `json:"size,omitempty"`
	EnvVar         string    `json:"envVar,omitempty"`
	Description    string    `json:"description,omitempty"`
	SyncFailures   []string  `json:"syncFailures,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	// UpdatedBy is the actor who last created/modified this credential (issue #223).
	UpdatedBy string `json:"updatedBy,omitempty"`
	// UpdatedAt is when the credential was last created/modified (issue #223).
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	// NeedsValue: restored from a backup without secret values (#994).
	// Read from the ConfigMap's agenthive.io/needs-value annotation, never
	// stored in the metadata; agents that use it can't be edited, updated
	// or started until an admin gives it a value again.
	NeedsValue bool `json:"-"`
}

// CreateRequest is the payload for creating one credential. Exactly one of
// the SSH fields / EnvValues / Registry fields should be set, matching
// Kind -- enforced in Manager.Create, not here.
type CreateRequest struct {
	Name   string `json:"name"`
	Kind   Kind   `json:"kind"`
	Shared bool   `json:"shared,omitempty"`

	// Kind == KindSSH: a dedicated deploy keypair, not anyone's real
	// ~/.ssh.
	SSHPrivateKey string `json:"sshPrivateKey,omitempty"`
	SSHPublicKey  string `json:"sshPublicKey,omitempty"`
	SSHKnownHosts string `json:"sshKnownHosts,omitempty"`

	// Kind == KindEnv: arbitrary env-var name/value pairs, e.g. GH_TOKEN,
	// an LLM gateway API key.
	EnvValues map[string]string `json:"envValues,omitempty"`

	// Kind == KindRegistry: a container registry login (e.g. ghcr.io),
	// stored as a ready-to-mount `kubernetes.io/dockerconfigjson` blob --
	// see Manager.Create and GenerateDockerConfigJSON. Lets buildctl
	// (internal/instances' buildkitd sidecar) push to an authenticated
	// registry instead of only the unauthenticated in-cluster one; see
	// charts/agenthive-instance/values.yaml's dockerConfigSecretName.
	RegistryServer   string `json:"registryServer,omitempty"`
	RegistryUsername string `json:"registryUsername,omitempty"`
	RegistryPassword string `json:"registryPassword,omitempty"`
	FileName         string `json:"fileName,omitempty"`
	EnvVar           string `json:"envVar,omitempty"`
	ContentBase64    string `json:"contentBase64,omitempty"`
	Description      string `json:"description,omitempty"`
}

// UpdateRequest changes credential material without ever returning it. Nil
// fields preserve existing values; envValues is the complete desired key set.
type UpdateRequest struct {
	Name             *string            `json:"name,omitempty"`
	Kind             *Kind              `json:"kind,omitempty"`
	SSHPrivateKey    *string            `json:"sshPrivateKey,omitempty"`
	SSHPublicKey     *string            `json:"sshPublicKey,omitempty"`
	SSHKnownHosts    *string            `json:"sshKnownHosts,omitempty"`
	EnvValues        map[string]*string `json:"envValues,omitempty"`
	RegistryServer   *string            `json:"registryServer,omitempty"`
	RegistryUsername *string            `json:"registryUsername,omitempty"`
	RegistryPassword *string            `json:"registryPassword,omitempty"`
	FileName         *string            `json:"fileName,omitempty"`
	EnvVar           *string            `json:"envVar,omitempty"`
	ContentBase64    *string            `json:"contentBase64,omitempty"`
	Description      *string            `json:"description,omitempty"`
}
