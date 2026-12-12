package instances

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
)

// Instance identity (issue #110). An instance's name is a display and
// lookup attribute only. Everything AgentHive creates in the cluster for
// it lives in namespace hive-<id>, where <id> is random and assigned once
// at Create, so a user-chosen name never becomes a cluster-scoped object
// name and two instances can never contend for the same namespace.

const (
	liveLabelsLabel = "agenthive.io/live-labels"
	// instanceNamespacePrefix is the prefix of every instance namespace.
	instanceNamespacePrefix = "hive-"
	// sandboxNamespaceSuffix is appended to an instance's namespace to
	// form its k8s-sandbox namespace (hive-<id>-sandbox).
	sandboxNamespaceSuffix = "-sandbox"
	// buildNamespaceSuffix is appended to an instance's namespace to
	// form its buildkit namespace (hive-<id>-build).
	buildNamespaceSuffix = "-build"

	// instanceIDAlphabet is the same alphabet Kubernetes uses for
	// generateName suffixes: lowercase, DNS-safe, no vowels (so an ID can't
	// spell a word) and no look-alike characters (0/o, 1/l).
	instanceIDAlphabet = "bcdfghjklmnpqrstvwxz2456789"
	// instanceIDLength gives 27^12 ~= 1.5e17 possible IDs. Collisions are
	// caught anyway (Create checks the namespace is free before using an
	// ID), so this only has to make retries rare. The longest derived name,
	// hive-<id>-sandbox, is 25 chars -- well within the 63-char limit.
	instanceIDLength = 12
)

// newInstanceID returns a fresh random instance ID.
func newInstanceID() (string, error) {
	max := big.NewInt(int64(len(instanceIDAlphabet)))
	buf := make([]byte, instanceIDLength)
	for i := range buf {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("generating instance ID: %w", err)
		}
		buf[i] = instanceIDAlphabet[n.Int64()]
	}
	return string(buf), nil
}

// NewID returns an identifier using the same generator as agent resources.
// It is used by other API resources that share AgentHive's random ID format.
func NewID() (string, error) { return newInstanceID() }

// instanceNamespace is the namespace an instance with this ID lives in.
func instanceNamespace(id string) string { return instanceNamespacePrefix + id }

// releaseName is this instance's Helm release name. Same as its namespace:
// unique cluster-wide, immutable, and independent of the display name, so
// the chart's {{ .Release.Name }}-derived object names never go stale.
func (s StoredSpec) releaseName() string { return s.Namespace }

// sandboxNamespace is the namespace this instance's k8s sandbox uses when
// enabled. Derived, never user-chosen (see issue #110 / #111).
func (s StoredSpec) sandboxNamespace() string { return s.Namespace + sandboxNamespaceSuffix }

// buildNamespace is the namespace this instance's buildkitd uses when
// buildkit is enabled. Derived, never user-chosen.
func (s StoredSpec) buildNamespace() string { return s.Namespace + buildNamespaceSuffix }

// defaultHost returns the suggested public hostname for one of this
// instance's exposed endpoints, hive-<id>-<suffix>.<domain>, or "" when no
// default domain is configured.
func (s StoredSpec) defaultHost(suffix, domain string) string {
	if domain == "" {
		return ""
	}
	return s.Namespace + "-" + suffix + "." + domain
}

// Hostname suffixes for defaultHost.
const (
	hostSuffixUI         = "ui"      // opencode's own web UI
	hostSuffixTerminal   = "tty"     // a ttyd terminal (Claude/Codex main UI, opencode's extra terminal)
	hostSuffixBrowser    = "browser" // browser sidecar's web UI
	hostSuffixCodeServer = "code"    // code-server
)

// mainHostSuffix is the suffix of IngressHost's default: opencode's main
// UI is its web app, Claude's and Codex's is their ttyd terminal.
func mainHostSuffix(agentType AgentType) string {
	if !isTerminalAgent(agentType) {
		return hostSuffixUI
	}
	return hostSuffixTerminal
}

// ownerKey returns the first 12 hex chars of SHA-256(subject).
// Used for per-owner name claims and the owner label.
func ownerKey(subject string) string {
	sum := sha256.Sum256([]byte(subject))
	return hex.EncodeToString(sum[:])[:12]
}

// effectiveOwner returns the effective owner string for a spec.
// Empty owner is treated as "none:".
func effectiveOwner(owner string) string {
	if owner == "" {
		return "none:"
	}
	return owner
}

// EffectiveOwner is the exported version for use in apiserver.
func EffectiveOwner(owner string) string {
	return effectiveOwner(owner)
}

// OwnerKey is the label-safe hash of an owner subject used in
// agenthive.io/owner labels and per-owner name-claim names.
func OwnerKey(subject string) string {
	return ownerKey(effectiveOwner(subject))
}
