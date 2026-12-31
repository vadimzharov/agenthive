package restore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// Cluster describes the read-only view needed to preview a restore.
type Cluster struct {
	Kubernetes kubernetes.Interface
	Dynamic    dynamic.Interface
	Namespace  string
	Service    string
	AuthMode   string
	// LocalUsersSecret is this install's Secret with the local accounts
	// (the chart's auth.local.usersSecret). Empty means the default.
	LocalUsersSecret string
}

// Options contains administrator choices applied to preview calculations.
type Options struct {
	LeaveOutAPIKeys bool
	// StorageClassReplacements maps a storage class the cluster lacks to the
	// one to use instead, for agents that aren't deployed and the fleet
	// default.
	StorageClassReplacements map[string]string
}

// What happens to an agent of the backup.
const (
	OutcomeConnect     = "connect"     // its namespace exists and carries its ID
	OutcomeNotDeployed = "notDeployed" // no namespace
	OutcomeConflict    = "conflict"    // the namespace belongs to something else
	OutcomeWait        = "wait"        // the namespace is being deleted
)

// Agent is one agent of the backup and what the restore does with it.
type Agent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Owner     string `json:"owner"`
	AgentType string `json:"agentType"`
	Outcome   string `json:"outcome"`
}

// Difference is a setting of the backup's install that this one lacks or
// has with another value.
type Difference struct {
	Field   string `json:"field"`
	Backup  string `json:"backup"`
	Current string `json:"current"`
}

// Plan is the preview of a restore. It holds names and reasons only, never a
// value from a Secret or a credential.
type Plan struct {
	Empty                    bool           `json:"empty"`
	Found                    []string       `json:"found"`
	Counts                   map[string]int `json:"counts"`
	CreatedAt                time.Time      `json:"createdAt"`
	AgentHiveVersion         string         `json:"agentHiveVersion"`
	FormatVersion            int            `json:"formatVersion"`
	DataVersion              int            `json:"dataVersion"`
	Agents                   []Agent        `json:"agents"`
	UnknownNamespaces        []string       `json:"unknownNamespaces"`
	StorageClasses           []string       `json:"storageClasses"`
	UnresolvedStorageClasses []string       `json:"unresolvedStorageClasses"`
	Differences              []Difference   `json:"differences"`
	APIKeys                  int            `json:"apiKeys"`
	LeaveOutAPIKeys          bool           `json:"leaveOutAPIKeys"`
	SecretValues             bool           `json:"secretValues"`
}

const (
	agentNamespacePrefix = "hive-"
	instanceIDLabel      = "agenthive.io/instance-id"
	fleetSettings        = "agent-settings"
	fleetStorageClassKey = "global.storageClassName"
)

// userKinds are the custom resources whose presence makes an install
// non-empty. For all but agents and webhooks, built-ins don't count.
var userKinds = []struct {
	kind     string
	builtIns bool
}{
	{"AgentInstance", false},
	{"AgentWebhook", false},
	{"Team", false},
	{"AgentTemplate", true},
	{"AgentDefinition", true},
	{"AgentCapability", true},
	{"EgressPreset", true},
}

// userConfigMaps and userSecrets are the name prefixes of the user's own
// data: credentials and custom skills. A new install's own admin account,
// settings and migration markers don't count.
var (
	userConfigMaps = []string{"credential-", "agenthive-skill-"}
	userSecrets    = []string{"credential-"}
)

// Plan inspects the target cluster and the backup without changing either.
func (b *Backup) Plan(ctx context.Context, c Cluster, options Options) (*Plan, error) {
	if c.Kubernetes == nil || c.Dynamic == nil || c.Namespace == "" {
		return nil, errors.New("kubernetes clients and install namespace are required")
	}
	m := b.Manifest
	p := &Plan{
		Found: []string{}, Counts: map[string]int{},
		CreatedAt: m.CreatedAt, AgentHiveVersion: m.AgentHiveVersion,
		FormatVersion: m.FormatVersion, DataVersion: m.DataVersion,
		Agents: []Agent{}, UnknownNamespaces: []string{}, StorageClasses: []string{},
		UnresolvedStorageClasses: []string{}, Differences: []Difference{},
		LeaveOutAPIKeys: options.LeaveOutAPIKeys,
	}
	if m.Includes != nil {
		p.SecretValues = m.Includes.SecretValues
	}
	for _, obj := range b.Objects {
		p.Counts[obj.GetKind()]++
		if obj.GetKind() == "Secret" && strings.HasPrefix(obj.GetName(), "agenthive-key-") {
			p.APIKeys++
		}
	}

	found, err := CurrentUserObjects(ctx, c)
	if err != nil {
		return nil, err
	}
	p.Found = found
	p.Empty = len(found) == 0

	if err := planAgents(ctx, c, b, p); err != nil {
		return nil, err
	}
	if err := planStorageClasses(ctx, c, b, p, options); err != nil {
		return nil, err
	}
	if err := planDifferences(ctx, c, b, p); err != nil {
		return nil, err
	}
	return p, nil
}

// CurrentUserObjects lists what makes the install not empty, as Kind/name.
func CurrentUserObjects(ctx context.Context, c Cluster) ([]string, error) {
	found := []string{}
	for _, k := range userKinds {
		entry, ok := backup.Match(k.kind, "*")
		if !ok {
			return nil, fmt.Errorf("no registry entry for %s", k.kind)
		}
		list, err := c.Dynamic.Resource(entry.Resource).Namespace(c.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("inspect current %s: %w", k.kind, err)
		}
		for _, obj := range list.Items {
			if k.builtIns && isBuiltIn(obj) {
				continue
			}
			found = append(found, k.kind+"/"+obj.GetName())
		}
	}
	configMaps, err := c.Kubernetes.CoreV1().ConfigMaps(c.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspect current ConfigMaps: %w", err)
	}
	for _, cm := range configMaps.Items {
		if hasAnyPrefix(cm.Name, userConfigMaps) {
			found = append(found, "ConfigMap/"+cm.Name)
		}
	}
	secrets, err := c.Kubernetes.CoreV1().Secrets(c.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspect current Secrets: %w", err)
	}
	for _, s := range secrets.Items {
		if hasAnyPrefix(s.Name, userSecrets) {
			found = append(found, "Secret/"+s.Name)
		}
	}
	sort.Strings(found)
	return found, nil
}

func planAgents(ctx context.Context, c Cluster, b *Backup, p *Plan) error {
	known := map[string]bool{}
	for _, obj := range b.Objects {
		if obj.GetKind() != "AgentInstance" {
			continue
		}
		id := obj.GetName()
		nsName := agentNamespacePrefix + id
		known[nsName] = true
		agent := Agent{
			ID:        id,
			Name:      specString(obj, "name"),
			Owner:     specString(obj, "owner"),
			AgentType: specString(obj, "agentType"),
			Outcome:   OutcomeNotDeployed,
		}
		ns, err := c.Kubernetes.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
		case err != nil:
			return fmt.Errorf("inspect namespace for AgentInstance/%s: %w", id, err)
		case ns.DeletionTimestamp != nil:
			agent.Outcome = OutcomeWait
		case ns.Labels[instanceIDLabel] != id:
			agent.Outcome = OutcomeConflict
		default:
			agent.Outcome = OutcomeConnect
		}
		p.Agents = append(p.Agents, agent)
	}
	sort.Slice(p.Agents, func(i, j int) bool {
		if p.Agents[i].Name != p.Agents[j].Name {
			return p.Agents[i].Name < p.Agents[j].Name
		}
		return p.Agents[i].ID < p.Agents[j].ID
	})
	namespaces, err := c.Kubernetes.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list namespaces: %w", err)
	}
	for _, ns := range namespaces.Items {
		if strings.HasPrefix(ns.Name, agentNamespacePrefix) && !known[ns.Name] {
			p.UnknownNamespaces = append(p.UnknownNamespaces, ns.Name)
		}
	}
	sort.Strings(p.UnknownNamespaces)
	return nil
}

// planStorageClasses lists the classes the restore will create volumes with:
// the fleet default and those of agents that will be created again. Agents
// that are connected keep their volumes and their class.
func planStorageClasses(ctx context.Context, c Cluster, b *Backup, p *Plan, options Options) error {
	outcomes := map[string]string{}
	for _, a := range p.Agents {
		outcomes[a.ID] = a.Outcome
	}
	classes := map[string]bool{}
	add := func(name string) {
		if name == "" {
			return
		}
		if replacement := options.StorageClassReplacements[name]; replacement != "" {
			name = replacement
		}
		classes[name] = true
	}
	for _, obj := range b.Objects {
		switch {
		case obj.GetKind() == "ConfigMap" && obj.GetName() == fleetSettings:
			name, _, _ := unstructured.NestedString(obj.Object, "data", fleetStorageClassKey)
			add(name)
		case obj.GetKind() == "AgentInstance":
			if o := outcomes[obj.GetName()]; o == OutcomeNotDeployed || o == OutcomeConflict {
				add(specString(obj, "storageClassName"))
			}
		}
	}
	list, err := c.Kubernetes.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list StorageClasses: %w", err)
	}
	available := map[string]bool{}
	for _, sc := range list.Items {
		available[sc.Name] = true
	}
	for name := range classes {
		p.StorageClasses = append(p.StorageClasses, name)
		if !available[name] {
			p.UnresolvedStorageClasses = append(p.UnresolvedStorageClasses, name)
		}
	}
	sort.Strings(p.StorageClasses)
	sort.Strings(p.UnresolvedStorageClasses)
	return nil
}

func planDifferences(ctx context.Context, c Cluster, b *Backup, p *Plan) error {
	list, err := c.Kubernetes.NodeV1().RuntimeClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list RuntimeClasses: %w", err)
	}
	available := map[string]bool{}
	for _, rc := range list.Items {
		available[rc.Name] = true
	}
	missing := map[string]bool{}
	for _, obj := range b.Objects {
		if obj.GetKind() != "AgentInstance" {
			continue
		}
		if name := specString(obj, "runtimeClassName"); name != "" && !available[name] {
			missing[name] = true
		}
	}
	names := make([]string, 0, len(missing))
	for name := range missing {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p.Differences = append(p.Differences, Difference{Field: "runtimeClass", Backup: name, Current: "missing"})
	}
	m := b.Manifest
	for _, d := range []Difference{
		{Field: "namespace", Backup: m.Namespace, Current: c.Namespace},
		{Field: "service", Backup: m.Service, Current: c.Service},
		{Field: "auth.mode", Backup: m.AuthMode, Current: c.AuthMode},
	} {
		if d.Backup != d.Current {
			p.Differences = append(p.Differences, d)
		}
	}
	return nil
}

func specString(obj *unstructured.Unstructured, field string) string {
	value, _, _ := unstructured.NestedString(obj.Object, "spec", field)
	return value
}

func hasAnyPrefix(name string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// isBuiltIn reports whether a template, definition, capability or egress
// preset was seeded by AgentHive rather than created by a user.
func isBuiltIn(o unstructured.Unstructured) bool {
	annotations := o.GetAnnotations()
	return annotations["agenthive.io/seeded-spec-hash"] != "" || annotations["agenthive.io/built-in-template"] == "true"
}
