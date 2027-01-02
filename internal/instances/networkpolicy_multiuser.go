package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/discovery"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	networkingv1 "k8s.io/api/networking/v1"
)

// ciliumNetworkPolicyGVR is the CiliumNetworkPolicy resource.
var ciliumNetworkPolicyGVR = schema.GroupVersionResource{
	Group:    "cilium.io",
	Version:  "v2",
	Resource: "ciliumnetworkpolicies",
}

// exposedPortsMode returns the effective exposedPorts mode for the given
// auth mode. Under auth.mode=none, restricted is ignored and "open" is used.
func exposedPortsMode(authMode, configured string) string {
	if authMode == "none" && configured != "open" {
		return "open"
	}
	return configured
}

// ensureNetworkPolicies isolates each instance's namespace from every other
// one. When exposedPorts is "restricted" (multi-user mode), the allow-exposed-ports
// policy is scoped to specific source namespaces. When "open" (single-user or
// auth.mode=none), the policy allows from any source (current behavior).
//
// The sandbox namespace also gets policies in restricted mode:
// default-deny-ingress + allow from parent instance namespace + same namespace.
func (p *Provisioner) ensureNetworkPolicies(ctx context.Context, namespace, workloadName string) error {
	p.networkPolicyMu.Lock()
	defer p.networkPolicyMu.Unlock()
	return p.ensureNetworkPoliciesUnlocked(ctx, namespace, workloadName)
}

func (p *Provisioner) ensureNetworkPoliciesUnlocked(ctx context.Context, namespace, workloadName string) error {
	setting := p.networkPolicySetting.Load()
	configured := "open"
	if setting != nil {
		configured = setting.Mode
	}
	mode := exposedPortsMode(p.cfg.AuthMode, configured)

	if mode == "restricted" || mode == "restricted-cilium" {
		return p.ensureNetworkPoliciesRestricted(ctx, namespace, workloadName)
	}

	// Open mode: current unrestricted behavior.
	return p.ensureNetworkPoliciesOpen(ctx, namespace, workloadName)
}

// exposedPortsForSpec resolves the ports served by this workload. Custom
// capability surfaces are read from their definitions, while browser's
// noVNC endpoint and the built-in terminal use fixed ports.
func (p *Provisioner) exposedPortsForSpec(ctx context.Context, spec StoredSpec) ([]int32, error) {
	if spec.Mode == "task" {
		return nil, nil
	}
	enabled := map[string]v1alpha1.AgentCapability{}
	typ := spec.AgentType
	if typ == "" {
		typ = AgentOpenCode
	}
	definition, err := p.agentDefinition(ctx, typ)
	if err != nil {
		return nil, err
	}
	for id, raw := range spec.Capabilities {
		var settings map[string]interface{}
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if err := json.Unmarshal(raw, &settings); err != nil {
			continue
		}
		if enabled, ok := settings["enabled"].(bool); ok && !enabled {
			continue
		}
		if id == "browser" {
			enabled[id] = v1alpha1.AgentCapability{}
			continue
		}
		if p.extensionRenderer == nil || p.extensionRenderer.capClient == nil {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := p.extensionRenderer.capClient.Get(ctx, client.ObjectKey{Namespace: p.extensionRenderer.capNamespace, Name: id}, &cap); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		enabled[id] = cap
	}
	return computeExposedPorts(spec, definition, enabled), nil
}

// computeExposedPorts is pure so policy port selection can be tested without
// Kubernetes clients. Capability entries are only those enabled on the spec.
func computeExposedPorts(spec StoredSpec, definition *v1alpha1.AgentDefinition, enabledCapabilities map[string]v1alpha1.AgentCapability) []int32 {
	if spec.Mode == "task" {
		return nil
	}
	ports := []int32{}
	// Mirror the chart's agent container (statefulset.yaml): a definition
	// with a web UI serves it on its own port, plus ttyd on 7681 when the
	// optional terminal is on; any other definition serves ttyd on 7681.
	if definition != nil {
		if web := definitionWeb(definition); web != nil {
			ports = append(ports, web.Port)
			if spec.OpencodeTerminalEnabled {
				ports = append(ports, 7681)
			}
		} else {
			ports = append(ports, 7681)
		}
	} else {
		terminalAlwaysOn := definition != nil && definition.Spec.Interactive != nil && definition.Spec.Interactive.Terminal != nil
		if terminalAlwaysOn || spec.OpencodeTerminalEnabled {
			ports = append(ports, 7681)
		}
	}
	for id, capability := range enabledCapabilities {
		if id == "browser" {
			ports = append(ports, 5800)
			continue
		}
		if capability.Spec.Agent == nil {
			continue
		}
		for _, surface := range capability.Spec.Agent.Surfaces {
			ports = append(ports, surface.Port)
		}
	}
	return normalizeExposedPorts(ports)
}

func definitionWeb(definition *v1alpha1.AgentDefinition) *v1alpha1.AgentInteractiveWebSpec {
	if definition.Spec.Interactive == nil {
		return nil
	}
	return definition.Spec.Interactive.Web
}

func normalizeExposedPorts(ports []int32) []int32 {
	seen := map[int32]bool{}
	out := make([]int32, 0, len(ports))
	for _, port := range ports {
		if port > 0 && !seen[port] {
			seen[port] = true
			out = append(out, port)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (p *Provisioner) ensureNetworkPoliciesForSpec(ctx context.Context, spec StoredSpec) error {
	p.networkPolicyMu.Lock()
	defer p.networkPolicyMu.Unlock()
	return p.ensureNetworkPoliciesForSpecUnlocked(ctx, spec)
}

func (p *Provisioner) ensureNetworkPoliciesForSpecUnlocked(ctx context.Context, spec StoredSpec) error {
	ports, err := p.exposedPortsForSpec(ctx, spec)
	if err != nil {
		return err
	}
	setting := p.networkPolicySetting.Load()
	configured := "open"
	if setting != nil {
		configured = setting.Mode
	}
	if exposedPortsMode(p.cfg.AuthMode, configured) == "restricted" || exposedPortsMode(p.cfg.AuthMode, configured) == "restricted-cilium" {
		err = p.ensureNetworkPoliciesRestrictedPorts(ctx, spec.Namespace, spec.workloadName(), ports)
	} else {
		err = p.ensureNetworkPoliciesOpenPorts(ctx, spec.Namespace, spec.workloadName(), ports)
	}
	if err == nil {
		err = p.applyEgress(ctx, spec)
	}
	if err == nil {
		p.updateEgressProxyAvailability(ctx, spec)
	}
	if err != nil && p.store != nil {
		_ = p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
			apiMeta.SetStatusCondition(&status.Conditions, metav1.Condition{Type: "EgressPoliciesApplied", Status: metav1.ConditionFalse, Reason: "ApplyFailed", Message: err.Error(), ObservedGeneration: status.ObservedGeneration})
		})
	}
	return err
}

func (p *Provisioner) updateEgressProxyAvailability(ctx context.Context, spec StoredSpec) {
	if p.store == nil {
		return
	}
	if !proxied(spec) {
		_ = p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
			apiMeta.RemoveStatusCondition(&status.Conditions, "EgressProxyAvailable")
		})
		return
	}
	deployment, err := p.k8s.AppsV1().Deployments(p.cfg.AgentHiveNamespace).Get(ctx, egressproxyapi.Name, metav1.GetOptions{})
	condition := metav1.Condition{Type: "EgressProxyAvailable", Status: metav1.ConditionTrue, Reason: "ProxyReady", Message: "egress proxy is ready", ObservedGeneration: 0}
	if apierrors.IsNotFound(err) {
		condition.Status = metav1.ConditionFalse
		condition.Reason = "ProxyNotInstalled"
		condition.Message = "egress proxy is not installed; direct egress remains blocked"
	} else if err != nil {
		condition.Status = metav1.ConditionUnknown
		condition.Reason = "ProxyStatusUnavailable"
		condition.Message = "could not read egress proxy status; direct egress remains blocked"
	} else if deployment.Status.ReadyReplicas == 0 {
		condition.Status = metav1.ConditionFalse
		condition.Reason = "ProxyNotReady"
		condition.Message = "egress proxy is not ready; direct egress remains blocked"
	}
	_ = p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		apiMeta.SetStatusCondition(&status.Conditions, condition)
	})
}

// SetCiliumAvailableForTest sets the result of the CiliumNetworkPolicy CRD
// check, which only a real cluster connection can update.
func (p *Provisioner) SetCiliumAvailableForTest(available bool) {
	p.ciliumCRDExists.Store(available)
}

// NetworkPolicySettings initializes the persisted policy from chart defaults
// once, and returns the saved operator choice thereafter.
func (p *Provisioner) NetworkPolicySettings(ctx context.Context) (NetworkPolicySetting, bool, error) {
	p.CheckCiliumCRD(ctx)
	if !p.networkPolicyInitialized.Load() {
		p.networkPolicyMu.Lock()
		defer p.networkPolicyMu.Unlock()
		if !p.networkPolicyInitialized.Load() {
			if err := p.initNetworkPolicySetting(ctx); err != nil {
				log.Printf("ERROR network policy settings initialization: %v", err)
				return NetworkPolicySetting{}, false, err
			}
		}
	}
	setting := p.networkPolicySetting.Load()
	return *setting, p.ciliumCRDExists.Load(), nil
}

// CiliumDiscoveryKnown reports whether discovery has confirmed presence or absence.
func (p *Provisioner) CiliumDiscoveryKnown() bool { return p.ciliumDiscoveryKnown.Load() }

// initNetworkPolicySetting loads or seeds the setting. Caller holds networkPolicyMu.
func (p *Provisioner) initNetworkPolicySetting(ctx context.Context) error {
	if p.agentSettings == nil {
		return fmt.Errorf("network policy settings store is unavailable")
	}
	setting, err := p.agentSettings.GetNetworkPolicySetting(ctx)
	if err != nil {
		return err
	}
	if setting == nil {
		mode := p.cfg.NetworkPolicyMode
		if mode == "" {
			mode = "open"
		}
		setting = &NetworkPolicySetting{Mode: mode, IngressFrom: append([]NetworkPolicyPeer(nil), p.cfg.IngressFrom...), AgentEgress: "open", EgressProxyMode: "off"}
		if err := p.agentSettings.SetNetworkPolicySetting(ctx, *setting); err != nil {
			return err
		}
		p.networkPolicyInitialized.Store(true)
	} else {
		chartMode := p.cfg.NetworkPolicyMode
		if chartMode == "" {
			chartMode = "open"
		}
		if setting.Mode != chartMode || !sameNetworkPolicyPeers(setting.IngressFrom, p.cfg.IngressFrom) {
			if p.networkPolicyInitialized.CompareAndSwap(false, true) {
				log.Printf("network policy: chart values differ from the stored setting; the stored setting wins; change it on the Settings page")
			}
		}
	}
	p.networkPolicySetting.Store(setting)
	p.networkPolicyInitialized.Store(true)
	return nil
}

func sameNetworkPolicyPeers(a, b []NetworkPolicyPeer) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

// ValidateNetworkPolicySetting checks a proposed setting without persisting it.
func (p *Provisioner) ValidateNetworkPolicySetting(ctx context.Context, setting NetworkPolicySetting) error {
	p.CheckCiliumCRD(ctx)
	if setting.EgressProxyMode == "" {
		setting.EgressProxyMode = "off"
	}
	if setting.EgressProxyMode != "off" && setting.EgressProxyMode != "optional" && setting.EgressProxyMode != "default" && setting.EgressProxyMode != "required" {
		return NetworkPolicyValidationError{fmt.Errorf("egressProxyMode must be off, optional, default, or required")}
	}
	if err := p.validateEgressProxyMode(ctx, setting.EgressProxyMode); err != nil {
		return err
	}
	if setting.Mode != "open" && setting.Mode != "restricted" && setting.Mode != "restricted-cilium" {
		return NetworkPolicyValidationError{fmt.Errorf("mode must be open, restricted, or restricted-cilium")}
	}
	if setting.AgentEgress != "open" && setting.AgentEgress != "restricted" {
		return NetworkPolicyValidationError{fmt.Errorf("agentEgress must be open or restricted")}
	}
	if setting.Mode == "restricted-cilium" && !p.ciliumCRDExists.Load() {
		return NetworkPolicyValidationError{fmt.Errorf("restricted-cilium requires the CiliumNetworkPolicy CRD")}
	}
	if err := p.validateNetworkPolicyPeers(ctx, setting.IngressFrom); err != nil {
		return NetworkPolicyValidationError{err}
	}
	return nil
}

func (p *Provisioner) validateEgressProxyMode(ctx context.Context, mode string) error {
	if mode != "off" && mode != "optional" && mode != "default" && mode != "required" {
		return NetworkPolicyValidationError{fmt.Errorf("egressProxyMode must be off, optional, default, or required")}
	}
	if mode == "off" {
		return nil
	}
	current, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		return err
	}
	if current.EgressProxyMode == mode {
		return nil
	}
	_, err = p.k8s.AppsV1().Deployments(p.cfg.AgentHiveNamespace).Get(ctx, egressproxyapi.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return EgressProxyNotInstalledError{}
	}
	return err
}

func (p *Provisioner) SetNetworkPolicySettings(ctx context.Context, setting NetworkPolicySetting) (int, []NetworkPolicyFailure, error) {
	return p.setNetworkPolicySettings(ctx, setting, nil)
}

// SetNetworkPolicySettingsWithAttach uses proposed preset attach modes when adding defaults.
func (p *Provisioner) SetNetworkPolicySettingsWithAttach(ctx context.Context, setting NetworkPolicySetting, attach map[string]string) (int, []NetworkPolicyFailure, error) {
	return p.setNetworkPolicySettings(ctx, setting, attach)
}

func (p *Provisioner) setNetworkPolicySettings(ctx context.Context, setting NetworkPolicySetting, attach map[string]string) (int, []NetworkPolicyFailure, error) {
	if setting.EgressProxyMode == "" {
		setting.EgressProxyMode = "off"
	}
	if setting.AgentEgress == "" {
		setting.AgentEgress = "open"
	}
	if err := p.ValidateNetworkPolicySetting(ctx, setting); err != nil {
		return 0, nil, err
	}
	p.networkPolicyMu.Lock()
	defer p.networkPolicyMu.Unlock()
	if !p.networkPolicyInitialized.Load() {
		if err := p.initNetworkPolicySetting(ctx); err != nil {
			log.Printf("ERROR network policy settings initialization: %v", err)
			return 0, nil, err
		}
	}
	previous := p.networkPolicySetting.Load()
	type presetDefaults struct {
		agent StoredSpec
		names []string
	}
	var defaultsToSave []presetDefaults
	if setting.AgentEgress == "restricted" && (previous == nil || previous.AgentEgress != "restricted") && p.store != nil {
		agents, err := p.store.List(ctx)
		if err != nil {
			return 0, nil, fmt.Errorf("loading agents before applying restricted egress defaults: %w", err)
		}
		for _, agent := range skipRestored(agents) {
			defaults, err := p.defaultEgressPresetNamesForAgent(ctx, agent, attach, setting.EgressProxyMode)
			if err != nil {
				return 0, nil, fmt.Errorf("selecting default egress presets for %s: %w", agent.Name, err)
			}
			if len(agent.EgressPresets) == 0 && len(defaults) > 0 {
				defaultsToSave = append(defaultsToSave, presetDefaults{agent: agent, names: defaults})
			}
		}
	}
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, setting); err != nil {
		return 0, nil, err
	}
	p.networkPolicySetting.Store(&setting)
	p.networkPolicyInitialized.Store(true)
	for _, defaults := range defaultsToSave {
		defaults.agent.EgressPresets = append([]string(nil), defaults.names...)
		if err := p.store.SaveSpec(ctx, defaults.agent, ""); err != nil {
			log.Printf("egress defaults: instance %q: %v", defaults.agent.Name, err)
		}
	}
	return p.reconcileNetworkPolicies(ctx)
}

type NetworkPolicyValidationError struct{ Err error }

func (e NetworkPolicyValidationError) Error() string { return e.Err.Error() }
func (e NetworkPolicyValidationError) Unwrap() error { return e.Err }

type NetworkPolicyFailure struct {
	Namespace string `json:"namespace"`
	Error     string `json:"error"`
}

func (p *Provisioner) validateNetworkPolicyPeers(ctx context.Context, peers []NetworkPolicyPeer) error {
	for i, peer := range peers {
		np := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-peer-validation", Namespace: p.cfg.AgentHiveNamespace}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{peer.toPeer()}}}}}
		_, err := p.k8s.NetworkingV1().NetworkPolicies(p.cfg.AgentHiveNamespace).Create(ctx, np, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		if err != nil {
			return fmt.Errorf("ingressFrom[%d]: %w", i, err)
		}
	}
	return nil
}

// buildkitdPeer matches the instance's own buildkitd, which runs in
// hive-<id>-build (#281) and pushes to the registry in
// hive-<id>-registry.
func buildkitdPeer(namespace string) networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"kubernetes.io/metadata.name": namespace + buildNamespaceSuffix},
		},
		PodSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"app": namespace + "-buildkitd"},
		},
	}
}

// ensureNetworkPoliciesOpen is the current unrestricted behavior (auth.mode=none).
func (p *Provisioner) ensureNetworkPoliciesOpen(ctx context.Context, namespace, workloadName string) error {
	return p.ensureNetworkPoliciesOpenPorts(ctx, namespace, workloadName, []int32{4096, 7681, 8080, 8081, 5800})
}
func buildOpenIngressPolicies(namespace, workloadName string, exposed []int32) []*networkingv1.NetworkPolicy {
	denyAll := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "default-deny-ingress", Namespace: namespace, Labels: map[string]string{managedByLabel: managedByValue}},
		Spec:       networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}},
	}
	allowIngress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports", Namespace: namespace, Labels: map[string]string{managedByLabel: managedByValue}},
		Spec:       networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": workloadName}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: exposedIngressRules(exposed)},
	}
	return []*networkingv1.NetworkPolicy{denyAll, allowIngress}
}

// PreviewIngressPolicyObjects returns the ingress policies for the given setting without writing them.
func (p *Provisioner) PreviewIngressPolicyObjects(namespace, workloadName, mode string, peers []NetworkPolicyPeer, ports []int32) []*networkingv1.NetworkPolicy {
	if exposedPortsMode(p.cfg.AuthMode, mode) == "open" {
		return buildOpenIngressPolicies(namespace, workloadName, ports)
	}
	return buildRestrictedIngressPolicies(namespace, workloadName, p.cfg.AgentHiveNamespace, peers, ports)
}

func (p *Provisioner) ensureNetworkPoliciesOpenPorts(ctx context.Context, namespace, workloadName string, exposed []int32) error {
	// Remove the stale registry rule left by releases before registry moved to its own namespace.
	_ = p.deleteAgentHivePolicy(ctx, namespace, "allow-registry-from-same-namespace")
	for _, np := range buildOpenIngressPolicies(namespace, workloadName, exposed) {
		np := np
		if err := upsert(ctx, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
			return err
		}, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
			return err
		}); err != nil {
			return fmt.Errorf("applying NetworkPolicy %q: %w", np.Name, err)
		}
	}
	return nil
}

// ensureNetworkPoliciesRestricted applies policies scoped to allowed sources
// only. The allow-exposed-ports policy restricts ingress to:
// - AgentHive's namespace (terminal/browser proxies)
// - Same namespace (in-namespace traffic)
// - Sandbox namespace (sandbox pods → agent services)
// - Configured ingressFrom peers
//
// Buildkitd/registry policies are extended with the sandbox namespace selector.
func (p *Provisioner) ensureNetworkPoliciesRestricted(ctx context.Context, namespace, workloadName string) error {
	return p.ensureNetworkPoliciesRestrictedPorts(ctx, namespace, workloadName, []int32{4096, 7681, 8080, 8081, 5800})
}
func buildRestrictedIngressPolicies(namespace, workloadName, agentHiveNamespace string, peers []NetworkPolicyPeer, ports []int32) []*networkingv1.NetworkPolicy {
	denyAll := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "default-deny-ingress", Namespace: namespace, Labels: map[string]string{managedByLabel: managedByValue}},
		Spec:       networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}},
	}
	exposedPorts := networkPolicyPorts(ports)
	var ingressRules []networkingv1.NetworkPolicyIngressRule
	if len(exposedPorts) > 0 {
		// AgentHive proxies (terminal and browser) connect from its namespace.
		ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": agentHiveNamespace}}}}, Ports: exposedPorts})
		// Same-namespace pods and the instance's sandbox retain internal access.
		ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}, Ports: exposedPorts})
		ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": namespace + "-sandbox"}}}}, Ports: exposedPorts})
		// Fleet ingress peers are the only configured external sources.
		for _, peer := range peers {
			ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{From: []networkingv1.NetworkPolicyPeer{peer.toPeer()}, Ports: exposedPorts})
		}
	}
	allowIngress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports", Namespace: namespace, Labels: map[string]string{managedByLabel: managedByValue}},
		Spec:       networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": workloadName}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: ingressRules},
	}
	return []*networkingv1.NetworkPolicy{denyAll, allowIngress}
}

func (p *Provisioner) ensureNetworkPoliciesRestrictedPorts(ctx context.Context, namespace, workloadName string, ports []int32) error {
	// Remove the stale registry rule left by releases before registry moved to its own namespace.
	_ = p.deleteAgentHivePolicy(ctx, namespace, "allow-registry-from-same-namespace")
	var peers []NetworkPolicyPeer
	if setting := p.networkPolicySetting.Load(); setting != nil {
		peers = setting.IngressFrom
	}
	policies := buildRestrictedIngressPolicies(namespace, workloadName, p.cfg.AgentHiveNamespace, peers, ports)
	exposedPorts := networkPolicyPorts(ports)

	for _, np := range policies {
		np := np
		if err := upsert(ctx, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
			return err
		}, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
			return err
		}); err != nil {
			return fmt.Errorf("applying NetworkPolicy %q: %w", np.Name, err)
		}
	}

	// Cilium Gateway add-on (only when the CRD was detected and mode is auto).
	// A failure here is logged, not returned: the standard policies above are
	// in place, and only public hostnames through Cilium's Gateway are affected.
	if err := p.ensureCiliumGatewayPolicy(ctx, namespace, exposedPorts); err != nil {
		log.Printf("network policy: namespace %q: %v", namespace, err)
	}

	return nil
}

func networkPolicyPorts(ports []int32) []networkingv1.NetworkPolicyPort {
	out := make([]networkingv1.NetworkPolicyPort, 0, len(ports))
	for _, p := range ports {
		out = append(out, networkingv1.NetworkPolicyPort{Port: ptrIntOrString(intstr.FromInt32(p))})
	}
	return out
}
func exposedIngressRules(ports []int32) []networkingv1.NetworkPolicyIngressRule {
	if len(ports) == 0 {
		return nil
	}
	return []networkingv1.NetworkPolicyIngressRule{{Ports: networkPolicyPorts(ports)}}
}

// ensureCiliumGatewayPolicy creates a CiliumNetworkPolicy with fromEntities:[ingress]
// to allow Gateway traffic in restricted mode. Standard NetworkPolicy cannot match
// Cilium Gateway traffic (the envoy runs hostNetwork). It's skipped when
// ciliumGatewayIngress is "false" or the CRD wasn't detected at startup; with
// nil ports (sandbox namespaces) the rule allows every port.
func (p *Provisioner) ensureCiliumGatewayPolicy(ctx context.Context, namespace string, exposedPorts []networkingv1.NetworkPolicyPort) error {
	setting := p.networkPolicySetting.Load()
	if setting == nil || setting.Mode != "restricted-cilium" {
		return nil
	}
	if !p.ciliumCRDExists.Load() {
		return nil
	}
	if exposedPorts != nil && len(exposedPorts) == 0 {
		return p.deleteCiliumGatewayPolicy(ctx, namespace)
	}
	rule := map[string]interface{}{"fromEntities": []interface{}{"ingress"}}
	if len(exposedPorts) > 0 {
		rule["toPorts"] = []interface{}{map[string]interface{}{"ports": portsToCiliumPorts(exposedPorts)}}
	}

	// Build CiliumNetworkPolicy as unstructured.
	cnp := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "cilium.io/v2",
			"kind":       "CiliumNetworkPolicy",
			"metadata": map[string]interface{}{
				"name":      "allow-gateway-ingress",
				"namespace": namespace,
				"labels": map[string]interface{}{
					managedByLabel: managedByValue,
				},
			},
			"spec": map[string]interface{}{
				"endpointSelector": map[string]interface{}{},
				"ingress":          []interface{}{rule},
			},
		},
	}

	if err := p.upsertUnstructured(ctx, namespace, cnp); err != nil {
		return fmt.Errorf("applying CiliumNetworkPolicy: %w", err)
	}
	return nil
}

// Sandbox namespaces are optional and may not exist for instances without a
// sandbox capability. Reconciliation should apply the Cilium policy when the
// namespace exists, while treating its absence as a normal state.
func (p *Provisioner) ensureCiliumGatewayPolicyIfNamespaceExists(ctx context.Context, namespace string, exposedPorts []networkingv1.NetworkPolicyPort) error {
	if p.k8s != nil {
		_, err := p.k8s.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("checking namespace %s: %w", namespace, err)
		}
	}
	return p.ensureCiliumGatewayPolicy(ctx, namespace, exposedPorts)
}

func portsToCiliumPorts(ports []networkingv1.NetworkPolicyPort) []interface{} {
	out := make([]interface{}, 0, len(ports))
	for _, p := range ports {
		port := map[string]interface{}{
			"port":     fmt.Sprintf("%d", p.Port.IntValue()),
			"protocol": "TCP",
		}
		out = append(out, port)
	}
	return out
}

func (p *Provisioner) upsertUnstructured(ctx context.Context, namespace string, obj *unstructured.Unstructured) error {
	if p.dyn == nil {
		return fmt.Errorf("dynamic client not available")
	}
	client := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace(namespace)
	_, err := client.Create(ctx, obj, metav1.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	// Custom resources don't accept an unconditional update: carry over the
	// live resourceVersion. Never take over a same-named policy someone else
	// created (no AgentHive label).
	existing, err := client.Get(ctx, obj.GetName(), metav1.GetOptions{})
	if err != nil {
		return err
	}
	if existing.GetLabels()[managedByLabel] != managedByValue {
		return fmt.Errorf("%s/%s exists without the %s=%s label; leaving it alone", namespace, obj.GetName(), managedByLabel, managedByValue)
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	_, err = client.Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

// ReconcileNetworkPolicies iterates over all instances and ensures their
// network policies match the current configuration. Called at startup.
// Errors on one instance don't stop processing the rest.
func (p *Provisioner) ReconcileNetworkPolicies(ctx context.Context) {
	p.networkPolicyMu.Lock()
	defer p.networkPolicyMu.Unlock()
	_, _, _ = p.reconcileNetworkPolicies(ctx)
}

func (p *Provisioner) reconcileNetworkPolicies(ctx context.Context) (int, []NetworkPolicyFailure, error) {
	setting := p.networkPolicySetting.Load()
	configured := "open"
	if setting != nil {
		configured = setting.Mode
	}
	mode := exposedPortsMode(p.cfg.AuthMode, configured)
	if p.ciliumCRDExists.Load() && (mode == "open" || setting == nil || setting.Mode != "restricted-cilium") {
		// Clean up any leftover CiliumNetworkPolicy objects from a previous
		// restricted run.
		p.deleteCiliumGatewayPolicies(ctx)
	}

	instances, err := p.store.List(ctx)
	if err != nil {
		return 0, nil, err
	}
	// Agents restored from a backup and not connected have no namespace
	// AgentHive may change yet (#994).
	instances = skipRestored(instances)
	failed := []NetworkPolicyFailure{}
	for _, spec := range instances {
		if err := p.ensureNetworkPoliciesForSpecUnlocked(ctx, spec); err != nil {
			log.Printf("network policy reconcile: instance %q: %v", spec.Name, err)
			failed = append(failed, NetworkPolicyFailure{Namespace: spec.Namespace, Error: err.Error()})
		}
		if spec.ID != "" {
			namespaces, listErr := p.k8s.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + spec.ID})
			if listErr != nil {
				failed = append(failed, NetworkPolicyFailure{Namespace: spec.Namespace, Error: listErr.Error()})
			} else {
				byName := make(map[string]corev1.Namespace, len(namespaces.Items)+1)
				for _, ns := range namespaces.Items {
					byName[ns.Name] = ns
				}
				// Older sandbox namespaces may not have the capability label.
				if _, ok := byName[spec.Namespace+"-sandbox"]; !ok {
					if ns, getErr := p.k8s.CoreV1().Namespaces().Get(ctx, spec.Namespace+"-sandbox", metav1.GetOptions{}); getErr == nil {
						byName[ns.Name] = *ns
					} else if !apierrors.IsNotFound(getErr) {
						failed = append(failed, NetworkPolicyFailure{Namespace: spec.Namespace + "-sandbox", Error: getErr.Error()})
					}
				}
				for _, ns := range byName {
					if ns.Name != spec.Namespace && ns.DeletionTimestamp == nil && (ns.Labels["agenthive.io/capability"] != "" || ns.Name == spec.Namespace+"-sandbox") {
						if err := p.reconcileCapabilityNamespaceFleetPeers(ctx, spec.Namespace, ns); err != nil {
							failed = append(failed, NetworkPolicyFailure{Namespace: ns.Name, Error: err.Error()})
						}
					}
					if mode != "open" && p.ciliumCRDExists.Load() && ns.Name != spec.Namespace && ns.Name != spec.Namespace+"-sandbox" {
						if err := p.ensureCiliumGatewayPolicy(ctx, ns.Name, nil); err != nil {
							failed = append(failed, NetworkPolicyFailure{Namespace: ns.Name, Error: err.Error()})
						}
					}
				}
			}
		}
		if mode != "open" && p.ciliumCRDExists.Load() {
			if err := p.ensureCiliumGatewayPolicyIfNamespaceExists(ctx, spec.Namespace+"-sandbox", nil); err != nil {
				failed = append(failed, NetworkPolicyFailure{Namespace: spec.Namespace + "-sandbox", Error: err.Error()})
			}
		}
		if setting != nil && setting.Mode != "restricted-cilium" && p.ciliumCRDExists.Load() {
			if err := p.deleteCiliumGatewayPolicy(ctx, spec.Namespace+"-sandbox"); err != nil {
				failed = append(failed, NetworkPolicyFailure{Namespace: spec.Namespace + "-sandbox", Error: err.Error()})
			}
		}
	}
	return len(instances), failed, nil
}

func (p *Provisioner) reconcileCapabilityNamespaceFleetPeers(ctx context.Context, instanceNS string, ns corev1.Namespace) error {
	capID := ns.Labels["agenthive.io/capability"]
	if capID == "" && ns.Name == instanceNS+"-sandbox" {
		capID = "k8s-sandbox"
	}
	var cap *v1alpha1.AgentCapability
	var err error
	if capID == "k8s-sandbox" {
		cap, err = p.getSandboxCapability(ctx)
	} else if p.extensionRenderer != nil {
		cap, err = p.extensionRenderer.GetCapabilityCR(ctx, capID)
	} else {
		err = fmt.Errorf("capability definition %q is unavailable", capID)
	}
	if err != nil || cap == nil {
		// Preserve the prior best-effort behavior when a capability definition
		// cannot be loaded: update or remove managed fleet policies already there.
		return p.reconcileCapabilityFleetPeers(ctx, ns.Name)
	}
	if cap.Spec.Namespace == nil || !cap.Spec.Namespace.IngressFromFleetPeers {
		return p.deleteAgentHivePolicy(ctx, ns.Name, "allow-"+cap.Spec.ShortName+"-from-fleet-peers")
	}
	return p.ensureCapabilityFleetPeersPolicy(ctx, ns.Name, cap)
}

func (p *Provisioner) reconcileCapabilityFleetPeers(ctx context.Context, namespace string) error {
	policies, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return err
	}
	setting := p.networkPolicySetting.Load()
	var peers []NetworkPolicyPeer
	if setting != nil {
		peers = setting.IngressFrom
	}
	for i := range policies.Items {
		np := policies.Items[i].DeepCopy()
		if !strings.HasSuffix(np.Name, "-from-fleet-peers") {
			continue
		}
		if len(peers) == 0 {
			if err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Delete(ctx, np.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
			continue
		}
		np.Spec.Ingress = make([]networkingv1.NetworkPolicyIngressRule, 0, len(peers))
		for _, peer := range peers {
			np.Spec.Ingress = append(np.Spec.Ingress, networkingv1.NetworkPolicyIngressRule{From: []networkingv1.NetworkPolicyPeer{peer.toPeer()}})
		}
		if _, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{}); err != nil {
			return err
		}
	}
	return nil
}

// deleteAgentHivePolicy deletes a NetworkPolicy if it's AgentHive-labelled.
func (p *Provisioner) deleteAgentHivePolicy(ctx context.Context, namespace, name string) error {
	np, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if np.Labels[managedByLabel] != managedByValue {
		return nil
	}
	return p.k8s.NetworkingV1().NetworkPolicies(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// deleteCiliumGatewayPolicy deletes the allow-gateway-ingress
// CiliumNetworkPolicy, but only when it carries AgentHive's managed-by label:
// an admin's own policy of the same name is left alone.
func (p *Provisioner) deleteCiliumGatewayPolicy(ctx context.Context, namespace string) error {
	if p.dyn == nil {
		return nil
	}
	client := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace(namespace)
	obj, err := client.Get(ctx, "allow-gateway-ingress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading CiliumNetworkPolicy: %w", err)
	}
	if obj.GetLabels()[managedByLabel] != managedByValue {
		return nil
	}
	err = client.Delete(ctx, "allow-gateway-ingress", metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting CiliumNetworkPolicy: %w", err)
	}
	return nil
}

// deleteCiliumGatewayPolicies removes all AgentHive-labelled allow-gateway-ingress
// CiliumNetworkPolicies across all instance namespaces.
func (p *Provisioner) deleteCiliumGatewayPolicies(ctx context.Context) {
	if p.dyn == nil {
		return
	}
	objects, err := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			log.Printf("network policy reconcile: listing Cilium policies: %v", err)
		}
		return
	}
	for _, obj := range objects.Items {
		if obj.GetName() != "allow-gateway-ingress" || obj.GetLabels()[managedByLabel] != managedByValue {
			continue
		}
		if err := p.deleteCiliumGatewayPolicy(ctx, obj.GetNamespace()); err != nil {
			log.Printf("network policy reconcile: namespace %q: %v", obj.GetNamespace(), err)
		}
	}
}

// CheckCiliumCRD checks whether the CiliumNetworkPolicy CRD exists on the
// cluster, using the discovery client. Called once at startup.
func (p *Provisioner) CheckCiliumCRD(ctx context.Context) bool {
	if p.restConfig == nil {
		return false
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(p.restConfig)
	if err != nil {
		log.Printf("network policy: cannot create discovery client: %v", err)
		return false
	}
	apiResources, err := discoveryClient.ServerResourcesForGroupVersion("cilium.io/v2")
	confirmed, available := ciliumDiscoveryState(apiResources, err, p.ciliumCRDExists.Load())
	if !confirmed {
		log.Printf("network policy: Cilium discovery failed; keeping last known state: %v", err)
		return false
	}
	changed := ciliumStateChanged(p.ciliumDiscoveryKnown.Load(), p.ciliumCRDExists.Load(), available)
	p.ciliumCRDExists.Store(available)
	p.ciliumDiscoveryKnown.Store(true)
	if changed {
		if available {
			log.Printf("network policy: CiliumNetworkPolicy resource found")
		} else {
			log.Printf("network policy: CiliumNetworkPolicy resource is absent")
		}
	}
	return changed
}

func ciliumStateChanged(known, previous, next bool) bool { return !known || previous != next }

// ciliumDiscoveryState distinguishes confirmed absence from transient errors.
func ciliumDiscoveryState(resources *metav1.APIResourceList, err error, previous bool) (confirmed, available bool) {
	if err != nil {
		if apierrors.IsNotFound(err) {
			return true, false
		}
		return false, previous
	}
	for _, resource := range resources.APIResources {
		if resource.Name == "ciliumnetworkpolicies" {
			return true, true
		}
	}
	return true, false
}

// AgentHiveNamespace returns the namespace selected by the applied ingress policies.
func (p *Provisioner) AgentHiveNamespace() string { return p.cfg.AgentHiveNamespace }
