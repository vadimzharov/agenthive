// Package backup collects the Kubernetes objects that make up AgentHive's
// control-plane configuration.
package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"
)

// Decision describes how a registered object is handled by a backup.
type Decision string

const (
	Included Decision = "included"
	Secret   Decision = "secret"
	LeftOut  Decision = "left out"
)

// Entry is one registry rule. Names may be exact names or a prefix ending in
// an asterisk. StatusFields and Annotations are explicitly preserved when
// cleaning an object.
type Entry struct {
	Kind         string
	Resource     schema.GroupVersionResource
	Name         string
	Decision     Decision
	Reason       string
	Annotations  []string
	StatusFields []string
}

// Registry is the authoritative inventory of AgentHive's stored objects.
var Registry = []Entry{
	{Kind: "AgentInstance", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}, Name: "*", Decision: Included, Annotations: []string{"agenthive.io/request", "agenthive.io/deletion-protection", "agenthive.io/updated-by", "agenthive.io/updated-at"}, StatusFields: []string{"createdAt", "updatedAt", "sandboxNamespace", "appliedCustomSkills", "renderedWith", "buildkitCertExpires", "buildkitIsolation", "observedTaskRun", "taskStatus", "taskStartedAt", "taskCompletedAt", "taskEndedBy", "tasks", "taskHandoff"}},
	{Kind: "AgentCapability", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentcapabilities"}, Name: "*", Decision: Included, Annotations: []string{"agenthive.io/seeded-spec-hash", "agenthive.io/seeded-spec-hash-source"}, StatusFields: []string{"seededHash"}},
	{Kind: "AgentDefinition", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentdefinitions"}, Name: "*", Decision: Included, Annotations: []string{"agenthive.io/seeded-spec-hash", "agenthive.io/seeded-spec-hash-source", "agenthive.io/seeded-install-hash"}, StatusFields: []string{"seededHash"}},
	{Kind: "AgentTemplate", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agenttemplates"}, Name: "*", Decision: Included, Annotations: []string{"agenthive.io/seeded-spec-hash", "agenthive.io/seeded-spec-hash-source", "agenthive.io/built-in-template", "agenthive.io/template-hidden"}, StatusFields: []string{"seededHash"}},
	{Kind: "AgentWebhook", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentwebhooks"}, Name: "*", Decision: Included},
	{Kind: "EgressPreset", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "egresspresets"}, Name: "*", Decision: Included, Annotations: []string{"agenthive.io/seeded-spec-hash", "agenthive.io/seeded-spec-hash-source"}, StatusFields: []string{"seededHash"}},
	{Kind: "Team", Resource: schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "teams"}, Name: "*", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agent-settings", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-known-users", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-capability-migration", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-opencode-seed-migration", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-ca", Decision: LeftOut, Reason: "managed by the internal TLS controller"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-internal-tls-switch", Decision: LeftOut, Reason: "managed by the internal TLS controller"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-image-recipes", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-skill-*", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "credential-*", Decision: Included},
	{Kind: "ConfigMap", Resource: configMaps, Name: "template-name-*", Decision: LeftOut, Reason: "created again on restore"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-task-*", Decision: LeftOut, Reason: "task history"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-image-builds", Decision: LeftOut, Reason: "image build history"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-name-*", Decision: LeftOut, Reason: "created again on restore"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-credname-*", Decision: LeftOut, Reason: "created again on restore"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-team-lock-*", Decision: LeftOut, Reason: "temporary state"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-pending-*", Decision: LeftOut, Reason: "temporary state"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "kube-root-ca.crt", Decision: LeftOut, Reason: "cluster service-account trust bundle"},
	{Kind: "ConfigMap", Resource: configMaps, Name: "agenthive-restore", Decision: LeftOut, Reason: "state of a restore into this install"},
	{Kind: "Secret", Resource: secrets, Name: "credential-*", Decision: Secret},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-local-users", Decision: Secret},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-key-*", Decision: Secret, Reason: "personal API key digests; instance-scoped API keys are excluded", Annotations: []string{"agenthive.io/scope", "agenthive.io/owner-subject", "agenthive.io/owner-email", "agenthive.io/owner-email-verified", "agenthive.io/proxy-subject", "agenthive.io/created-at", "agenthive.io/expires-at", "agenthive.io/key-name", "agenthive.io/key-id"}},
	{Kind: "Secret", Resource: secrets, Name: "@AgentWebhook", Decision: Secret, Reason: "secret is named after its owning AgentWebhook"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-session-key", Decision: LeftOut, Reason: "generated again"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-proxy-token-key", Decision: LeftOut, Reason: "generated again"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-internal-tls*", Decision: LeftOut, Reason: "generated again"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-chat", Decision: LeftOut, Reason: "generated again"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-egress-proxy", Decision: LeftOut, Reason: "generated again"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-chat-telegram", Decision: Secret, Reason: "Telegram bot token"},
	{Kind: "Secret", Resource: secrets, Name: "agenthive-initial-admin", Decision: LeftOut, Reason: "no longer valid"},
}

var (
	configMaps = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	secrets    = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// Match returns the registry entry for a kind and object name.
func Match(kind, name string) (Entry, bool) {
	for _, entry := range Registry {
		if entry.Kind == kind && entry.Name == name {
			return entry, true
		}
	}
	for _, entry := range Registry {
		if entry.Kind == kind && strings.HasSuffix(entry.Name, "*") && strings.HasPrefix(name, strings.TrimSuffix(entry.Name, "*")) {
			return entry, true
		}
	}
	for _, entry := range Registry {
		if entry.Kind == kind && entry.Name == "*" {
			return entry, true
		}
	}
	return Entry{}, false
}

// ValidateCRDs ensures every AgentHive CRD in the chart has a registry entry.
func ValidateCRDs(dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return err
	}
	for _, file := range files {
		name := filepath.Base(file)
		if !strings.HasPrefix(name, "agenthive.io_") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("read CRD %s: %w", name, err)
		}
		var document map[string]interface{}
		if err := yaml.Unmarshal(data, &document); err != nil {
			return fmt.Errorf("parse CRD %s: %w", name, err)
		}
		spec, _ := document["spec"].(map[string]interface{})
		names, _ := spec["names"].(map[string]interface{})
		kind, _ := names["kind"].(string)
		if kind == "" {
			return fmt.Errorf("CRD %s has no spec.names.kind", name)
		}
		if _, ok := Match(kind, "registry-test"); !ok {
			return fmt.Errorf("CRD %s (%s) has no backup registry entry", name, kind)
		}
	}
	return nil
}
