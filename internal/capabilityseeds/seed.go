package capabilityseeds

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"text/template/parse"
	"unicode"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	"github.com/vadimzharov/agenthive/internal/platformenv"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"
)

const (
	seededSpecHashAnnotation = crdseed.SeededSpecHashAnnotation
	validConditionType       = "Valid"
)

//go:embed seeds/k8s-awareness.yaml
var k8sAwarenessSeed string

//go:embed seeds/code-server.yaml
var codeServerSeed string

//go:embed seeds/k8s-sandbox.yaml
var k8sSandboxSeed string

//go:embed seeds/registry.yaml
var registrySeed string

//go:embed seeds/web-share.yaml
var webShareSeed string

//go:embed seeds/telegram.yaml
var telegramSeed string

func Seeds() []Seed {
	return []Seed{
		{ID: "k8s-awareness", YAML: k8sAwarenessSeed},
		{ID: "code-server", YAML: codeServerSeed},
		{ID: "k8s-sandbox", YAML: k8sSandboxSeed},
		{ID: "registry", YAML: registrySeed},
		{ID: "web-share", YAML: webShareSeed},
		{ID: "telegram", YAML: telegramSeed},
	}
}

type Seed struct {
	ID   string
	YAML string
}

func SeedCapabilities(ctx context.Context, c client.Client, namespace string) error {
	for _, seed := range Seeds() {
		if err := seedOne(ctx, c, namespace, seed); err != nil {
			return fmt.Errorf("seeding %s: %w", seed.ID, err)
		}
	}
	return nil
}

func seedOne(ctx context.Context, c client.Client, namespace string, seed Seed) error {
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		return fmt.Errorf("parsing embedded YAML: %w", err)
	}
	desired.Namespace = namespace
	return crdseed.SeedOne(ctx, c, &desired, hash(seed.YAML), crdseed.Accessors[*v1alpha1.AgentCapability]{
		SpecHash:                   func(cap *v1alpha1.AgentCapability) (string, error) { return SpecHash(cap.Spec) },
		SpecValue:                  func(cap *v1alpha1.AgentCapability) any { return cap.Spec },
		SetSpec:                    func(cap, source *v1alpha1.AgentCapability) { cap.Spec = source.Spec },
		SeedHash:                   func(cap *v1alpha1.AgentCapability) string { return cap.Status.SeededHash },
		SetSeedHash:                func(cap *v1alpha1.AgentCapability, value string) { cap.Status.SeededHash = value },
		Newer:                      func(cap *v1alpha1.AgentCapability) bool { return cap.Status.NewerBuiltInAvailable },
		SetNewer:                   func(cap *v1alpha1.AgentCapability, value bool) { cap.Status.NewerBuiltInAvailable = value },
		IncrementBuiltInGeneration: func(cap *v1alpha1.AgentCapability) { cap.Status.BuiltInGeneration++ },
	})
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func SpecHash(spec v1alpha1.AgentCapabilitySpec) (string, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	return hash(string(data)), nil
}

func SeedHash(name string) string {
	for _, seed := range Seeds() {
		if seed.ID == name {
			return hash(seed.YAML)
		}
	}
	return ""
}

func IsSeed(name string) bool {
	for _, seed := range Seeds() {
		if seed.ID == name {
			return true
		}
	}
	return false
}

// HarnessSkillOverrideMigrator migrates a saved Harness skill override into
// the AgentCapability CR's spec.skill.content and removes the override from
// the settings store. Call once after SeedCapabilities.
type HarnessSkillOverrideMigrator interface {
	// GetHarnessSkillOverride returns the saved override content for the
	// given skill name, or ("", false) if there is none.
	GetHarnessSkillOverride(context.Context, string) (string, bool)
	// RemoveHarnessSkillOverride removes the saved override for the given
	// skill name from the settings store.
	RemoveHarnessSkillOverride(context.Context, string) error
}

// MigrateHarnessSkillOverrides iterates seeded capabilities that have a
// skill, checks for a saved Harness override, and if found, copies the
// override content into the CR's spec.skill.content (marking it as edited
// so future built-in upgrades preserve it), then removes the override.
func MigrateHarnessSkillOverrides(ctx context.Context, c client.Client, namespace string, migrator HarnessSkillOverrideMigrator) error {
	for _, seed := range Seeds() {
		var cap v1alpha1.AgentCapability
		_ = yaml.Unmarshal([]byte(seed.YAML), &cap)
		if cap.Spec.Skill == nil {
			continue
		}
		skillName := cap.Spec.Skill.Name
		override, ok := migrator.GetHarnessSkillOverride(ctx, skillName)
		if !ok || override == "" {
			continue
		}
		// Read the live CR.
		key := types.NamespacedName{Namespace: namespace, Name: seed.ID}
		var live v1alpha1.AgentCapability
		if err := c.Get(ctx, key, &live); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return fmt.Errorf("getting %s for harness migration: %w", seed.ID, err)
		}
		// Copy override into spec.skill.content and mark as edited.
		if live.Spec.Skill == nil {
			live.Spec.Skill = &v1alpha1.SkillSpec{Name: skillName}
		}
		live.Spec.Skill.Content = override
		if live.Annotations == nil {
			live.Annotations = map[string]string{}
		}
		live.Annotations[seededSpecHashAnnotation] = ""
		if err := c.Update(ctx, &live); err != nil {
			return fmt.Errorf("updating %s with harness override: %w", seed.ID, err)
		}
		if err := migrator.RemoveHarnessSkillOverride(ctx, skillName); err != nil {
			return fmt.Errorf("removing harness override for %s: %w", skillName, err)
		}
	}
	return nil
}

type Validator struct {
	client.Client
}

func (v *Validator) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	var cap v1alpha1.AgentCapability
	if err := v.Get(ctx, req.NamespacedName, &cap); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	var all v1alpha1.AgentCapabilityList
	if err := v.List(ctx, &all, client.InNamespace(cap.Namespace)); err != nil {
		return reconcile.Result{}, err
	}
	condition := ValidateCapability(&cap, all.Items)
	condition.ObservedGeneration = cap.Generation
	if previous := apiMeta.FindStatusCondition(cap.Status.Conditions, validConditionType); previous != nil && previous.Status == condition.Status && previous.Reason == condition.Reason && previous.Message == condition.Message && previous.ObservedGeneration == condition.ObservedGeneration {
		return reconcile.Result{}, nil
	}
	apiMeta.SetStatusCondition(&cap.Status.Conditions, condition)
	return reconcile.Result{}, v.Status().Update(ctx, &cap)
}

func SetupValidator(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.AgentCapability{}, builder.WithPredicates(predicate.Funcs{
			CreateFunc:  func(event.CreateEvent) bool { return true },
			UpdateFunc:  func(e event.UpdateEvent) bool { return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() },
			DeleteFunc:  func(event.DeleteEvent) bool { return false },
			GenericFunc: func(event.GenericEvent) bool { return false },
		})).
		Complete(&Validator{Client: mgr.GetClient()})
}

// ValidateCapability validates the given AgentCapability against schema
// rules and returns a Valid condition. Exported for the admin API.
func ValidateCapability(cap *v1alpha1.AgentCapability, all []v1alpha1.AgentCapability) metav1.Condition {
	condition := metav1.Condition{Type: validConditionType, Status: metav1.ConditionTrue, Reason: "Valid", Message: "Capability definition is valid"}
	if cap.Name == "agent" {
		condition.Status = metav1.ConditionFalse
		condition.Reason = "ReservedName"
		condition.Message = "capability name \"agent\" is reserved by the AgentHive web UI surface"
		return condition
	}
	if !IsSeed(cap.Name) {
		condition.Status = metav1.ConditionFalse
		condition.Reason = "CustomCapabilitiesNotEnabled"
		condition.Message = "custom capabilities are not enabled"
		return condition
	}

	errs := validateSpec(cap.Spec)
	shortNames := map[string]string{}
	for _, other := range all {
		if other.Name != cap.Name && other.Spec.ShortName != "" {
			shortNames[other.Spec.ShortName] = other.Name
		}
	}
	if cap.Spec.ShortName != "" {
		if names := validation.IsDNS1123Label(cap.Spec.ShortName); len(names) > 0 {
			errs = append(errs, "shortName must be a DNS label: "+strings.Join(names, ", "))
		}
		if len(cap.Spec.ShortName) > 20 {
			errs = append(errs, "shortName must be at most 20 characters")
		}
		if cap.Spec.ShortName == "build" {
			errs = append(errs, "shortName \"build\" is reserved")
		}
		if other, ok := shortNames[cap.Spec.ShortName]; ok {
			errs = append(errs, fmt.Sprintf("shortName %q is already used by %s", cap.Spec.ShortName, other))
		}
	}
	if len(errs) == 0 {
		return condition
	}
	condition.Status = metav1.ConditionFalse
	condition.Reason = "SchemaInvalid"
	condition.Message = strings.Join(errs, "; ")
	return condition
}

var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateSpec(spec v1alpha1.AgentCapabilitySpec) []string {
	var errs []string
	toolNames := map[string]bool{}
	if spec.Requires != nil {
		for _, tool := range spec.Requires.Tools {
			if tool == "" || strings.TrimSpace(tool) != tool || strings.IndexFunc(tool, unicode.IsSpace) >= 0 || strings.Contains(tool, "/") {
				errs = append(errs, fmt.Sprintf("invalid required tool name %q", tool))
			}
			if toolNames[tool] {
				errs = append(errs, fmt.Sprintf("duplicate required tool name: %s", tool))
			}
			toolNames[tool] = true
		}
	}
	if spec.Requires != nil {
		seen := map[string]bool{}
		for _, key := range spec.Requires.EnvCredentialKeys {
			if !envKeyPattern.MatchString(key) {
				errs = append(errs, fmt.Sprintf("invalid envCredentialKeys name %q", key))
			} else if seen[key] {
				errs = append(errs, fmt.Sprintf("duplicate envCredentialKeys name: %s", key))
			}
			seen[key] = true
			if platformenv.IsManaged(key) {
				errs = append(errs, fmt.Sprintf("envCredentialKeys name %q is managed by AgentHive", key))
			}
		}
	}
	if spec.Agent != nil {
		for _, env := range spec.Agent.Env {
			if platformenv.IsManaged(env.Name) {
				errs = append(errs, fmt.Sprintf("environment variable %q is managed by AgentHive", env.Name))
			}
		}
		if len(spec.Agent.Egress) > 32 {
			errs = append(errs, "agent.egress may contain at most 32 entries")
		}
		seenEgress := map[string]bool{}
		for i, entry := range spec.Agent.Egress {
			where := fmt.Sprintf("agent.egress[%d]", i)
			targetJSON, _ := json.Marshal(entry.To)
			kindCount := 0
			if entry.To.KubeAPIServer != nil {
				kindCount++
			}
			if entry.To.Selector != nil {
				kindCount++
			}
			if strings.TrimSpace(entry.To.CIDR) != "" {
				kindCount++
			}
			if len(entry.To.Hosts) > 0 {
				kindCount++
				if len(entry.To.Hosts) > 32 {
					errs = append(errs, where+" hosts may contain at most 32 names")
				}
				seenHosts := map[string]bool{}
				for _, host := range entry.To.Hosts {
					wildcard := strings.HasPrefix(host, "*.")
					plain := strings.TrimPrefix(host, "*.")
					if (strings.Contains(host, "*") && !wildcard) || len(validation.IsDNS1123Subdomain(plain)) > 0 {
						errs = append(errs, where+fmt.Sprintf(" has invalid host name %q", host))
					}
					if netipAddr, err := netip.ParseAddr(plain); err == nil && netipAddr.IsValid() {
						errs = append(errs, where+fmt.Sprintf(" host %q is an IP literal", host))
					}
					if seenHosts[host] {
						errs = append(errs, where+fmt.Sprintf(" has duplicate host name %q", host))
					}
					seenHosts[host] = true
				}
			}
			if kindCount != 1 {
				errs = append(errs, where+" must specify exactly one target kind")
			}
			if entry.To.CIDR != "" {
				prefix, err := netip.ParsePrefix(entry.To.CIDR)
				if err != nil || prefix != prefix.Masked() {
					errs = append(errs, where+" cidr must be a valid canonical network prefix")
				}
			}
			if selector := entry.To.Selector; selector != nil {
				ns := selector.NamespaceSelector
				if len(ns.MatchLabels) == 0 && len(ns.MatchExpressions) == 0 {
					errs = append(errs, where+" selector requires a non-empty namespaceSelector")
				}
				if _, err := metav1.LabelSelectorAsSelector(&ns); err != nil {
					errs = append(errs, where+" selector has an invalid namespaceSelector: "+err.Error())
				}
				if selector.PodSelector != nil {
					if _, err := metav1.LabelSelectorAsSelector(selector.PodSelector); err != nil {
						errs = append(errs, where+" selector has an invalid podSelector: "+err.Error())
					}
				}
			}
			if len(entry.Ports) == 0 || len(entry.Ports) > 16 {
				errs = append(errs, where+" ports must contain between 1 and 16 entries")
			}
			portsSeen := map[string]bool{}
			for _, port := range entry.Ports {
				if port.Port < 1 || port.Port > 65535 {
					errs = append(errs, where+" port must be between 1 and 65535")
				}
				if port.Protocol != "TCP" && port.Protocol != "UDP" && port.Protocol != "SCTP" {
					errs = append(errs, where+" protocol must be TCP, UDP, or SCTP")
				}
				key := fmt.Sprintf("%s/%d", port.Protocol, port.Port)
				if portsSeen[key] {
					errs = append(errs, where+" contains duplicate ports")
				}
				portsSeen[key] = true
			}
			if entry.To.KubeAPIServer != nil && (len(entry.Ports) != 1 || entry.Ports[0].Protocol != "TCP" || entry.Ports[0].Port != 6443) {
				errs = append(errs, where+" kubeAPIServer target requires only TCP port 6443")
			}
			key := string(targetJSON)
			for _, port := range entry.Ports {
				key += fmt.Sprintf("|%s/%d", port.Protocol, port.Port)
			}
			if seenEgress[key] {
				errs = append(errs, where+" duplicates another egress requirement")
			}
			seenEgress[key] = true
		}
	}
	// Validate secret names are unique.
	secretNames := make(map[string]bool)
	for _, s := range spec.Secrets {
		if s.Name == "" {
			errs = append(errs, "secret name is required")
		} else if secretNames[s.Name] {
			errs = append(errs, fmt.Sprintf("duplicate secret name: %s", s.Name))
		} else {
			secretNames[s.Name] = true
		}
		if s.Length <= 0 {
			s.Length = 32
		}
	}
	if strings.TrimSpace(spec.DisplayName) == "" {
		errs = append(errs, "displayName is required")
	}
	if strings.TrimSpace(spec.Category) == "" {
		errs = append(errs, "category is required")
	}
	if strings.TrimSpace(spec.Summary) == "" {
		errs = append(errs, "summary is required")
	}
	if spec.ShortName == "build" {
		errs = append(errs, "shortName \"build\" is reserved")
	}
	checkSettings := func(label string, settings []v1alpha1.SettingSpec) {
		seen := map[string]bool{}
		for _, setting := range settings {
			if setting.Key == "" {
				errs = append(errs, label+" setting key is required")
			} else if seen[setting.Key] {
				errs = append(errs, fmt.Sprintf("duplicate %s setting key: %s", label, setting.Key))
			}
			seen[setting.Key] = true
			if !knownSettingType(setting.Type) {
				errs = append(errs, fmt.Sprintf("unknown %s setting type: %s", label, setting.Type))
			}
			if setting.DefaultExternal && setting.Type != "surface" {
				errs = append(errs, fmt.Sprintf("%s setting %q: defaultExternal is only valid for surface settings", label, setting.Key))
			}
		}
	}
	checkSettings("instance", spec.Settings)
	checkSettings("fleet", spec.FleetSettings)
	if spec.Namespace != nil {
		errs = append(errs, validateNamespaceQuota(spec.Namespace.Quota)...)
	}
	if spec.Agent == nil {
		return errs
	}
	unique := func(label string, names []string) {
		seen := map[string]bool{}
		for _, name := range names {
			if seen[name] {
				errs = append(errs, fmt.Sprintf("duplicate %s name: %s", label, name))
			}
			seen[name] = true
		}
	}
	var sidecars, volumes, surfaces []string
	for _, sidecar := range spec.Agent.Sidecars {
		sidecars = append(sidecars, sidecar.Name)
	}
	for _, volume := range spec.Agent.Volumes {
		volumes = append(volumes, volume.Name)
	}
	for _, surface := range spec.Agent.Surfaces {
		surfaces = append(surfaces, surface.Key)
		if surface.SignIn == nil {
			continue
		}
		if len(spec.Agent.Surfaces) != 1 {
			errs = append(errs, "signIn is not allowed when the capability has more than one surface")
		}
		if surface.SignIn.Method != "basic" {
			errs = append(errs, fmt.Sprintf("surface %q signIn method must be basic", surface.Key))
		}
		settingFound := false
		for _, setting := range spec.Settings {
			if setting.Key == surface.Key && setting.Type == "surface" {
				settingFound = true
				if !setting.Password {
					errs = append(errs, fmt.Sprintf("surface %q signIn requires a password surface setting", surface.Key))
				}
			}
		}
		if !settingFound {
			errs = append(errs, fmt.Sprintf("surface %q signIn requires a matching surface setting", surface.Key))
		}
	}
	unique("sidecar", sidecars)
	unique("volume", volumes)
	unique("surface", surfaces)
	// Proxy is only allowed when the capability has exactly one surface,
	// so the proxy path /api/instances/{id}/surfaces/{cap}/{key}/ is
	// unambiguous and the Service name (shared across all surfaces of
	// a capability) can be reached.
	if len(spec.Agent.Surfaces) > 1 {
		for _, surface := range spec.Agent.Surfaces {
			if surface.Proxy {
				errs = append(errs, "proxy is not allowed when the capability has more than one surface")
			}
		}
	}
	validateAgentTemplates(spec.Agent, &errs)
	return errs
}

func knownSettingType(kind string) bool {
	switch kind {
	case "string", "bool", "int", "enum", "image", "resources", "surface", "quantity", "credentialRefs", "quota":
		return true
	default:
		return false
	}
}

func validateAgentTemplates(agent *v1alpha1.AgentSpec, errs *[]string) {
	parse := func(path, value string) {
		if _, err := template.New(path).Funcs(template.FuncMap{
			"quote": func(value string) string { return value },
			"default": func(fallback, value any) any {
				if value == nil || value == "" {
					return fallback
				}
				return value
			},
			"b64enc": func(value string) string { return value },
			"toYaml": func(value any) string { return fmt.Sprint(value) },
			"trunc":  func(_ int, value string) string { return value },
			"lower":  strings.ToLower,
			"upper":  strings.ToUpper,
		}).Parse(value); err != nil {
			*errs = append(*errs, fmt.Sprintf("%s: %v", path, err))
		}
	}
	for i, env := range agent.Env {
		parse(fmt.Sprintf("agent.env[%d].value", i), env.Value)
	}
	for i, sidecar := range agent.Sidecars {
		parse(fmt.Sprintf("agent.sidecars[%d].image", i), sidecar.Image)
		for j, env := range sidecar.Env {
			parse(fmt.Sprintf("agent.sidecars[%d].env[%d].value", i, j), env.Value)
		}
	}
	for i, file := range agent.Files {
		parse(fmt.Sprintf("agent.files[%d].content", i), file.Content)
	}
	// Validate that secret references only appear in env values,
	// not in other fields (image, args, files, etc.).
	validateSecretRefPlacement(agent, errs)
	// Validate that template field names are lowercase (design requirement).
	validateTemplateFieldCase(agent, errs)
}

// validTemplateFields is the set of allowed top-level lowercase template fields.
var validTemplateFields = map[string]struct{}{
	"instance": {}, "release": {}, "agentNamespace": {}, "namespace": {},
	"settings": {}, "fleet": {}, "secrets": {}, "surfaces": {},
}

func validateTemplateFieldCase(agent *v1alpha1.AgentSpec, errs *[]string) {
	checkTemplate := func(path, value string) {
		if value == "" {
			return
		}
		tmpl, err := template.New(path).Parse(value)
		if err != nil {
			return
		}
		for _, t := range tmpl.Templates() {
			checkFieldNode(t.Tree.Root, path, errs)
		}
	}
	for i, env := range agent.Env {
		checkTemplate(fmt.Sprintf("agent.env[%d].value", i), env.Value)
	}
	for i, sidecar := range agent.Sidecars {
		checkTemplate(fmt.Sprintf("agent.sidecars[%d].image", i), sidecar.Image)
		for j, env := range sidecar.Env {
			checkTemplate(fmt.Sprintf("agent.sidecars[%d].env[%d].value", i, j), env.Value)
		}
		for j, arg := range sidecar.Args {
			checkTemplate(fmt.Sprintf("agent.sidecars[%d].args[%d]", i, j), arg)
		}
		for j, cmd := range sidecar.Command {
			checkTemplate(fmt.Sprintf("agent.sidecars[%d].command[%d]", i, j), cmd)
		}
	}
	for i, initC := range agent.InitContainers {
		checkTemplate(fmt.Sprintf("agent.initContainers[%d].image", i), initC.Image)
		for j, env := range initC.Env {
			checkTemplate(fmt.Sprintf("agent.initContainers[%d].env[%d].value", i, j), env.Value)
		}
	}
	for i, file := range agent.Files {
		checkTemplate(fmt.Sprintf("agent.files[%d].content", i), file.Content)
	}
}

func checkFieldNode(node parse.Node, path string, errs *[]string) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *parse.FieldNode:
		// Check top-level field (first element of Ident after the dot).
		if len(n.Ident) >= 1 {
			field := n.Ident[0]
			if _, ok := validTemplateFields[field]; !ok {
				*errs = append(*errs, fmt.Sprintf("%s: invalid template field %q (template fields must be lowercase: instance, release, agentNamespace, namespace, settings, fleet, secrets, surfaces)", path, field))
			}
		}
		if len(n.Ident) >= 3 && n.Ident[0] == "surfaces" {
			switch n.Ident[2] {
			case "host", "url", "auth", "password":
			default:
				*errs = append(*errs, fmt.Sprintf("%s: invalid surface template field %q (use host, url, auth, or password)", path, n.Ident[2]))
			}
		}
	case *parse.ListNode:
		for _, child := range n.Nodes {
			checkFieldNode(child, path, errs)
		}
	case *parse.ActionNode:
		checkFieldNode(n.Pipe, path, errs)
	case *parse.BranchNode:
		checkFieldNode(n.Pipe, path, errs)
		checkFieldNode(n.List, path, errs)
		if n.ElseList != nil {
			checkFieldNode(n.ElseList, path, errs)
		}
	case *parse.IfNode:
		checkFieldNode(n.Pipe, path, errs)
		checkFieldNode(n.List, path, errs)
		if n.ElseList != nil {
			checkFieldNode(n.ElseList, path, errs)
		}
	case *parse.WithNode:
		checkFieldNode(n.Pipe, path, errs)
		checkFieldNode(n.List, path, errs)
		if n.ElseList != nil {
			checkFieldNode(n.ElseList, path, errs)
		}
	case *parse.RangeNode:
		checkFieldNode(n.Pipe, path, errs)
		checkFieldNode(n.List, path, errs)
		if n.ElseList != nil {
			checkFieldNode(n.ElseList, path, errs)
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			checkFieldNode(arg, path, errs)
		}
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			checkFieldNode(cmd, path, errs)
		}
	}
}

func validateSecretRefPlacement(agent *v1alpha1.AgentSpec, errs *[]string) {
	// Check non-env fields for secret references using AST parsing.
	checkField := func(path, value string, isEnv bool) {
		if value == "" {
			return
		}
		if isEnv {
			return
		}
		tmpl, err := template.New(path).Parse(value)
		if err != nil {
			return
		}
		refs := detectSecretRefsInTemplate(tmpl)
		if len(refs) > 0 {
			*errs = append(*errs, fmt.Sprintf("%s contains secret reference (%v) but is not an env field", path, refs))
		}
	}
	for i, sidecar := range agent.Sidecars {
		checkField(fmt.Sprintf("agent.sidecars[%d].image", i), sidecar.Image, false)
		for j, arg := range sidecar.Args {
			checkField(fmt.Sprintf("agent.sidecars[%d].args[%d]", i, j), arg, false)
		}
		for j, cmd := range sidecar.Command {
			checkField(fmt.Sprintf("agent.sidecars[%d].command[%d]", i, j), cmd, false)
		}
	}
	for i, initC := range agent.InitContainers {
		checkField(fmt.Sprintf("agent.initContainers[%d].image", i), initC.Image, false)
		for j, arg := range initC.Args {
			checkField(fmt.Sprintf("agent.initContainers[%d].args[%d]", i, j), arg, false)
		}
		for j, cmd := range initC.Command {
			checkField(fmt.Sprintf("agent.initContainers[%d].command[%d]", i, j), cmd, false)
		}
	}
	for i, file := range agent.Files {
		checkField(fmt.Sprintf("agent.files[%d].content", i), file.Content, false)
	}
}

func detectSecretRefsInTemplate(tmpl *template.Template) []string {
	var refs []string
	for _, t := range tmpl.Templates() {
		var buf []string
		walkNodeForSecretRefs(t.Tree.Root, &buf)
		refs = append(refs, buf...)
	}
	return refs
}

func walkNodeForSecretRefs(node parse.Node, refs *[]string) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *parse.FieldNode:
		ident := n.Ident
		if len(ident) >= 2 && ident[0] == "secrets" {
			*refs = append(*refs, ident[1])
		}
		if len(ident) >= 3 && ident[0] == "surfaces" && ident[2] == "password" {
			*refs = append(*refs, ident[1]+".password")
		}
	case *parse.ListNode:
		for _, child := range n.Nodes {
			walkNodeForSecretRefs(child, refs)
		}
	case *parse.ActionNode:
		walkNodeForSecretRefs(n.Pipe, refs)
	case *parse.BranchNode:
		walkNodeForSecretRefs(n.Pipe, refs)
		walkNodeForSecretRefs(n.List, refs)
		if n.ElseList != nil {
			walkNodeForSecretRefs(n.ElseList, refs)
		}
	case *parse.IfNode:
		walkNodeForSecretRefs(n.Pipe, refs)
		walkNodeForSecretRefs(n.List, refs)
		if n.ElseList != nil {
			walkNodeForSecretRefs(n.ElseList, refs)
		}
	case *parse.WithNode:
		walkNodeForSecretRefs(n.Pipe, refs)
		walkNodeForSecretRefs(n.List, refs)
		if n.ElseList != nil {
			walkNodeForSecretRefs(n.ElseList, refs)
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			walkNodeForSecretRefs(arg, refs)
		}
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			walkNodeForSecretRefs(cmd, refs)
		}
	}
}

// quotaShortToCanonicalSeed maps short-form quota keys to canonical names.
var quotaShortToCanonicalSeed = map[string]string{
	"cpu":     "requests.cpu",
	"memory":  "requests.memory",
	"storage": "requests.storage",
	"pvcs":    "persistentvolumeclaims",
}

// validQuotaKeysSeed is the set of allowed quota resource names.
var validQuotaKeysSeed = map[string]bool{
	"pods":                   true,
	"requests.cpu":           true,
	"requests.memory":        true,
	"limits.memory":          true,
	"requests.storage":       true,
	"persistentvolumeclaims": true,
}

// validateNamespaceQuota validates the namespace.quota map in a definition.
// Returns error messages for unknown keys or values that don't parse as
// Kubernetes quantities. Keys are sorted for deterministic output.
func validateNamespaceQuota(quota map[string]string) []string {
	if quota == nil {
		return nil
	}
	keys := make([]string, 0, len(quota))
	for k := range quota {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var errs []string
	for _, k := range keys {
		v := quota[k]
		canonical := quotaShortToCanonicalSeed[k]
		if canonical == "" {
			canonical = k
		}
		if !validQuotaKeysSeed[canonical] {
			errs = append(errs, fmt.Sprintf("namespace.quota: unknown key %q", k))
			continue
		}
		if v == "" {
			continue
		}
		if strings.Contains(v, "{{") {
			continue
		}
		if _, err := resource.ParseQuantity(v); err != nil {
			errs = append(errs, fmt.Sprintf("namespace.quota[%s]: %v", k, err))
		}
	}
	return errs
}
