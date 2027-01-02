package podadditions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"helm.sh/helm/v3/pkg/postrender"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/pod-security-admission/api"
	"k8s.io/pod-security-admission/policy"
	"sigs.k8s.io/yaml"
)

const roleLabel = "agenthive.io/role"
const agentRole = "agent"

// Allowed apiVersion/kind combinations for extension Objects.
// Only namespace-scoped, non-RBAC, non-cluster-level resources.
var allowedObjectKinds = map[string]struct{}{
	"v1/ConfigMap":                                 {},
	"v1/Secret":                                    {},
	"v1/Service":                                   {},
	"v1/PersistentVolumeClaim":                     {},
	"networking.k8s.io/v1/Ingress":                 {},
	"gateway.networking.k8s.io/v1/HTTPRoute":       {},
	"gateway.networking.k8s.io/v1beta1/HTTPRoute":  {},
	"gateway.networking.k8s.io/v1alpha2/HTTPRoute": {},
}

// PodAdditions is one extension's typed contribution to the agent pod.
type PodAdditions struct {
	Env            []corev1.EnvVar
	InitContainers []corev1.Container
	Sidecars       []corev1.Container
	Volumes        []corev1.Volume
	VolumeClaims   []corev1.PersistentVolumeClaim
	AgentMounts    []corev1.VolumeMount
	Objects        []*unstructured.Unstructured
	// AgentServiceAccountToken, when true, causes the post-renderer to
	// add a projected volume (serviceAccountToken + kube-root-ca.crt +
	// downwardAPI namespace) mounted only on the agent container at
	// /var/run/secrets/kubernetes.io/serviceaccount. This is a trusted
	// addition: the extension-volume allowlist does not permit extensions
	// to create this volume themselves (#326, correction 1).
	AgentServiceAccountToken bool
	InheritAgentContainer    bool
	// StageOpencodeForIDE, with InheritAgentContainer, stages the
	// opencode agent's binary and an attaching wrapper for the inherited
	// code-server IDE (#1041). Set only by AgentHive's renderer.
	StageOpencodeForIDE bool
	// ManagedSecrets names Secrets AgentHive itself writes for this
	// extension outside the Helm release (its generated-secrets Secret).
	// The extension's containers may reference them like their own. Set
	// only by AgentHive's renderer, never from a capability definition.
	ManagedSecrets []string
}

// Addition associates pod additions with the extension that contributed them.
type Addition struct {
	Name string
	PodAdditions
}

// PostRenderer applies extension additions to the single marked agent workload.
type PostRenderer struct {
	namespace      string
	psaLevel       string
	adds           []Addition
	egressProxyEnv []corev1.EnvVar
	k8s            kubernetes.Interface
}

var _ postrender.PostRenderer = (*PostRenderer)(nil)

func NewPostRenderer(namespace, psaLevel string, adds []Addition, clients ...kubernetes.Interface) *PostRenderer {
	renderer := &PostRenderer{namespace: namespace, psaLevel: psaLevel, adds: adds}
	if len(clients) > 0 {
		renderer.k8s = clients[0]
	}
	return renderer
}

// WithEgressProxy applies the chart's resolved proxy settings to every
// container after capability additions have been merged.
func (r *PostRenderer) WithEgressProxy(url string, noProxy []string) *PostRenderer {
	if url == "" {
		return r
	}
	noProxyValue := strings.Join(noProxy, ",")
	r.egressProxyEnv = []corev1.EnvVar{
		{Name: "HTTP_PROXY", Value: url}, {Name: "HTTPS_PROXY", Value: url}, {Name: "NO_PROXY", Value: noProxyValue},
		{Name: "http_proxy", Value: url}, {Name: "https_proxy", Value: url}, {Name: "no_proxy", Value: noProxyValue}, {Name: "NODE_USE_ENV_PROXY", Value: "1"},
	}
	return r
}

func (r *PostRenderer) Run(input *bytes.Buffer) (*bytes.Buffer, error) {
	if input == nil {
		return nil, fmt.Errorf("post-renderer input is nil")
	}
	var output bytes.Buffer
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(input.Bytes())))
	var docs [][]byte
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("splitting rendered manifests: %w", err)
		}
		if len(bytes.TrimSpace(doc)) == 0 || bytes.Equal(bytes.TrimSpace(doc), []byte("---")) {
			continue
		}
		docs = append(docs, doc)
	}

	markerCount := 0
	targetIndex := -1
	var targetKind string
	objects := make([]*unstructured.Unstructured, len(docs))
	objectNames := make(map[string]string)
	for i, doc := range docs {
		jsonDoc, err := yaml.YAMLToJSON(doc)
		if err != nil {
			return nil, fmt.Errorf("parsing rendered manifest %d: %w", i+1, err)
		}
		var obj unstructured.Unstructured
		if err := json.Unmarshal(jsonDoc, &obj.Object); err != nil {
			return nil, fmt.Errorf("decoding rendered manifest %d: %w", i+1, err)
		}
		objects[i] = &obj
		kind := obj.GetKind()
		name := obj.GetName()
		if kind != "" && name != "" {
			objectNames[obj.GetAPIVersion()+"/"+kind+"/"+name] = "chart"
		}
		if obj.GetLabels()[roleLabel] == agentRole && (kind == "StatefulSet" || kind == "Job") {
			markerCount++
			targetIndex = i
			targetKind = kind
		}
	}
	if markerCount != 1 {
		return nil, fmt.Errorf("expected exactly one marked agent StatefulSet or Job, found %d", markerCount)
	}
	target := objects[targetIndex]
	var podMeta *metav1.ObjectMeta
	var podSpec *corev1.PodSpec
	var stateful *appsv1.StatefulSet
	var job *batchv1.Job
	jsonDoc, err := json.Marshal(target.Object)
	if err != nil {
		return nil, fmt.Errorf("encoding marked %s: %w", targetKind, err)
	}
	switch targetKind {
	case "StatefulSet":
		stateful = &appsv1.StatefulSet{}
		if err := json.Unmarshal(jsonDoc, stateful); err != nil {
			return nil, fmt.Errorf("decoding marked StatefulSet: %w", err)
		}
		podMeta = &stateful.Spec.Template.ObjectMeta
		podSpec = &stateful.Spec.Template.Spec
	case "Job":
		job = &batchv1.Job{}
		if err := json.Unmarshal(jsonDoc, job); err != nil {
			return nil, fmt.Errorf("decoding marked Job: %w", err)
		}
		podMeta = &job.Spec.Template.ObjectMeta
		podSpec = &job.Spec.Template.Spec
	}

	agentIndex := -1
	for i := range podSpec.Containers {
		if podSpec.Containers[i].Name == "agent" {
			if agentIndex != -1 {
				return nil, fmt.Errorf("marked %s has multiple containers named agent", targetKind)
			}
			agentIndex = i
		}
	}
	if agentIndex == -1 {
		return nil, fmt.Errorf("marked %s has no container named agent", targetKind)
	}
	agent := &podSpec.Containers[agentIndex]
	if len(r.adds) == 0 && len(r.egressProxyEnv) == 0 {
		return input, nil
	}
	originalAgent := *agent.DeepCopy()
	originalEnvLen := len(agent.Env)
	originalMountLen := len(agent.VolumeMounts)
	containerOwners := make(map[string]string)
	for _, container := range append(append([]corev1.Container{}, podSpec.Containers...), podSpec.InitContainers...) {
		containerOwners[container.Name] = "chart"
	}
	volumeOwners := make(map[string]string)
	for _, volume := range podSpec.Volumes {
		volumeOwners[volume.Name] = "chart"
	}
	if stateful != nil {
		for _, claim := range stateful.Spec.VolumeClaimTemplates {
			volumeOwners[claim.Name] = "chart"
		}
	}
	envOwners := make(map[string]string)
	for _, env := range agent.Env {
		envOwners[env.Name] = "chart"
	}
	var generatedPVCs []*unstructured.Unstructured

	for _, add := range r.adds {
		owner := add.Name
		if owner == "" {
			owner = "unknown"
		}
		ownSecrets := make(map[string]struct{})
		for _, name := range add.ManagedSecrets {
			ownSecrets[name] = struct{}{}
		}
		ownConfigMaps := make(map[string]struct{})
		ownClaims := make(map[string]struct{})
		for _, obj := range add.Objects {
			if obj == nil {
				return nil, fmt.Errorf("extension %q contributed a nil object", owner)
			}
			if err := validateExtensionObject(owner, obj); err != nil {
				return nil, err
			}
			switch obj.GetKind() {
			case "Secret":
				ownSecrets[obj.GetName()] = struct{}{}
			case "ConfigMap":
				ownConfigMaps[obj.GetName()] = struct{}{}
			}
		}
		for _, claim := range add.VolumeClaims {
			ownClaims[claim.Name] = struct{}{}
		}
		for _, env := range add.Env {
			if err := validateEnvReferences(owner, env, ownSecrets, ownConfigMaps); err != nil {
				return nil, err
			}
			if previous, ok := envOwners[env.Name]; ok {
				return nil, fmt.Errorf("extension %q and %s both define env %s", owner, ownerName(previous), env.Name)
			}
			envOwners[env.Name] = owner
			agent.Env = append(agent.Env, env)
		}
		ownVolumes := make(map[string]struct{}, len(add.Volumes)+len(add.VolumeClaims))
		// Register PVC volume names so mount validation passes.
		for _, claim := range add.VolumeClaims {
			ownVolumes[volNameFromClaim(claim.Name, owner)] = struct{}{}
		}
		for _, volume := range add.Volumes {
			if err := validateVolumeReferences(owner, volume, ownSecrets, ownConfigMaps, ownClaims); err != nil {
				return nil, err
			}
			if previous, ok := volumeOwners[volume.Name]; ok {
				return nil, fmt.Errorf("extension %q and %s both define volume %s", owner, ownerName(previous), volume.Name)
			}
			volumeOwners[volume.Name] = owner
			ownVolumes[volume.Name] = struct{}{}
			podSpec.Volumes = append(podSpec.Volumes, volume)
		}
		if add.InheritAgentContainer {
			if owner != "code-server" {
				return nil, fmt.Errorf("extension %q is not authorized to inherit the agent container", owner)
			}
			ideIndex := -1
			for i := range add.Sidecars {
				if add.Sidecars[i].Name == "code-server" {
					ideIndex = i
					break
				}
			}
			if ideIndex < 0 {
				return nil, fmt.Errorf("code-server inheritance requested without code-server sidecar")
			}
			ide := &add.Sidecars[ideIndex]
			ideEnv := append([]corev1.EnvVar(nil), ide.Env...)
			ideEnvNames := make(map[string]bool, len(ideEnv))
			for _, e := range ideEnv {
				ideEnvNames[e.Name] = true
			}
			ide.Env = nil
			for _, e := range agent.Env {
				if !ideEnvNames[e.Name] {
					ide.Env = append(ide.Env, e)
				}
			}
			ide.Env = append(ide.Env, ideEnv...) // explicit IDE env values win
			for _, e := range agent.Env {
				if e.Name == "AGENT_WORKDIR" && e.Value != "" {
					ide.Args = replaceCodeServerWorkspaceArg(ide.Args, e.Value)
				}
			}
			home := "/home/coder"
			for _, e := range agent.Env {
				if e.Name == "HOME" && e.Value != "" {
					home = e.Value
					break
				}
			}
			for i := range ide.VolumeMounts {
				if ide.VolumeMounts[i].Name == "code-server-data" {
					ide.VolumeMounts[i].MountPath = strings.TrimRight(home, "/") + "/.local/share/code-server"
				}
			}
			ide.EnvFrom = append(append([]corev1.EnvFromSource(nil), agent.EnvFrom...), ide.EnvFrom...)
			seen := map[string]bool{}
			for _, m := range ide.VolumeMounts {
				seen[m.Name+"\x00"+m.MountPath] = true
			}
			for _, m := range agent.VolumeMounts {
				if !m.ReadOnly && m.Name != "home" && m.Name != "config" && m.Name != "data" && m.Name != "ssh-staging" && m.Name != saTokenVolumeName {
					continue
				}
				if m.Name == saTokenVolumeName && !add.AgentServiceAccountToken {
					continue
				}
				// The SSH staging volume contains the credential copied by the
				// init container. Expose it to the inherited IDE, but never let
				// the IDE modify the agent's staged key or known-hosts files.
				if m.Name == "ssh-staging" {
					m.ReadOnly = true
				}
				key := m.Name + "\x00" + m.MountPath
				if !seen[key] {
					ide.VolumeMounts = append(ide.VolumeMounts, m)
					seen[key] = true
				}
				if !volumeOwnersHas(podSpec.Volumes, m.Name) {
					return nil, fmt.Errorf("inherited agent mount references missing volume %q", m.Name)
				}
			}
			if add.AgentServiceAccountToken && !seen[saTokenVolumeName+"\x00"+saTokenMountPath] {
				ide.VolumeMounts = append(ide.VolumeMounts, corev1.VolumeMount{Name: saTokenVolumeName, MountPath: saTokenMountPath, ReadOnly: true})
			}
			if add.StageOpencodeForIDE {
				if previous, ok := volumeOwners[opencodeIDEVolume]; ok {
					return nil, fmt.Errorf("extension %q and %s both define volume %s", owner, ownerName(previous), opencodeIDEVolume)
				}
				volumeOwners[opencodeIDEVolume] = owner
				ownVolumes[opencodeIDEVolume] = struct{}{}
				add.InitContainers = append(append([]corev1.Container(nil), add.InitContainers...), stageOpencodeForIDE(podSpec, agent, ide))
			}
		}
		// Sidecars and init containers may only mount workspace or their own volumes.
		for _, container := range append(append([]corev1.Container{}, add.InitContainers...), add.Sidecars...) {
			if previous, ok := containerOwners[container.Name]; ok {
				return nil, fmt.Errorf("extension %q and %s both define container %s", owner, ownerName(previous), container.Name)
			}
			containerOwners[container.Name] = owner
			for _, env := range container.Env {
				if add.InheritAgentContainer && container.Name == "code-server" {
					continue
				}
				if err := validateEnvReferences(owner+" container "+container.Name, env, ownSecrets, ownConfigMaps); err != nil {
					return nil, err
				}
			}
			for _, envFrom := range container.EnvFrom {
				if add.InheritAgentContainer && container.Name == "code-server" {
					continue
				}
				if envFrom.SecretRef != nil {
					if _, ok := ownSecrets[envFrom.SecretRef.Name]; !ok {
						return nil, fmt.Errorf("extension %q container %q envFrom references Secret %q not owned by the extension", owner, container.Name, envFrom.SecretRef.Name)
					}
				}
				if envFrom.ConfigMapRef != nil {
					if _, ok := ownConfigMaps[envFrom.ConfigMapRef.Name]; !ok {
						return nil, fmt.Errorf("extension %q container %q envFrom references ConfigMap %q not owned by the extension", owner, container.Name, envFrom.ConfigMapRef.Name)
					}
				}
			}
			for _, mount := range container.VolumeMounts {
				if add.InheritAgentContainer && container.Name == "code-server" {
					continue
				}
				if mount.Name == "workspace" {
					continue
				}
				if mount.Name == saTokenVolumeName {
					return nil, fmt.Errorf("extension %q container %q must not mount the agent service-account token volume %q", owner, container.Name, saTokenVolumeName)
				}
				if _, ok := ownVolumes[mount.Name]; !ok {
					return nil, fmt.Errorf("extension %q container %q mounts volume %q not owned by the extension or workspace", owner, container.Name, mount.Name)
				}
			}
		}
		podSpec.InitContainers = append(podSpec.InitContainers, add.InitContainers...)
		podSpec.Containers = append(podSpec.Containers, add.Sidecars...)
		agent = &podSpec.Containers[agentIndex]
		for _, mount := range add.AgentMounts {
			if _, ok := volumeOwners[mount.Name]; !ok {
				return nil, fmt.Errorf("extension %q agent mount references undefined volume %q", owner, mount.Name)
			}
			agent.VolumeMounts = append(agent.VolumeMounts, mount)
		}
		for _, claim := range add.VolumeClaims {
			// Standalone PVC object + persistentVolumeClaim pod volume,
			// for both StatefulSet and Job (correction 1).
			claimCopy := claim.DeepCopy()
			claimCopy.Namespace = r.namespace
			if r.k8s != nil {
				live, err := r.k8s.CoreV1().PersistentVolumeClaims(r.namespace).Get(context.Background(), claimCopy.Name, metav1.GetOptions{})
				if err != nil && !apierrors.IsNotFound(err) {
					return nil, fmt.Errorf("reading existing capability PVC %q: %w", claimCopy.Name, err)
				}
				if err == nil {
					liveSize, ok := live.Spec.Resources.Requests[corev1.ResourceStorage]
					wantedSize, wanted := claimCopy.Spec.Resources.Requests[corev1.ResourceStorage]
					// Grow only when the size was set explicitly (#1123);
					// otherwise keep the live request (#1102).
					grow := claimCopy.Annotations["agenthive.io/grow-existing"] == "true"
					if ok && (!wanted || !grow || liveSize.Cmp(wantedSize) > 0) {
						claimCopy.Spec.Resources.Requests[corev1.ResourceStorage] = liveSize.DeepCopy()
					}
				}
			}
			claimCopy.APIVersion = "v1"
			claimCopy.Kind = "PersistentVolumeClaim"
			if claimCopy.Labels == nil {
				claimCopy.Labels = map[string]string{}
			}
			claimCopy.Labels["agenthive.io/instance-id"] = strings.TrimSuffix(strings.TrimPrefix(r.namespace, "hive-"), "-build")
			key := claimCopy.Kind + "/" + claimCopy.Name
			if previous, ok := objectNames[key]; ok {
				return nil, fmt.Errorf("extension %q and %s both define object %s", owner, ownerName(previous), key)
			}
			objectNames[key] = owner
			claimObj, err := toUnstructured(claimCopy)
			if err != nil {
				return nil, fmt.Errorf("encoding extension %q PVC %q: %w", owner, claim.Name, err)
			}
			generatedPVCs = append(generatedPVCs, claimObj)
			// The addition's own Volumes may already mount this claim (a
			// capability renders "<id>-<name>" -> the claim); then that is
			// the pod volume, and adding a second one would be redundant.
			if additionMountsClaim(add.Volumes, claim.Name) {
				ownClaims[claim.Name] = struct{}{}
				continue
			}
			// Add persistentVolumeClaim pod volume.
			volName := volNameFromClaim(claim.Name, owner)
			if previous, ok := volumeOwners[volName]; ok {
				return nil, fmt.Errorf("extension %q and %s both define volume %s", owner, ownerName(previous), volName)
			}
			volumeOwners[volName] = owner
			podSpec.Volumes = append(podSpec.Volumes, corev1.Volume{
				Name: volName,
				VolumeSource: corev1.VolumeSource{
					PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
						ClaimName: claim.Name,
					},
				},
			})
			ownClaims[claim.Name] = struct{}{}
		}
		for _, obj := range add.Objects {
			if obj == nil {
				return nil, fmt.Errorf("extension %q contributed a nil object", owner)
			}
			if err := validateExtensionObject(owner, obj); err != nil {
				return nil, err
			}
			key := obj.GetAPIVersion() + "/" + obj.GetKind() + "/" + obj.GetName()
			if previous, ok := objectNames[key]; ok {
				return nil, fmt.Errorf("extension %q and %s both define object %s", owner, ownerName(previous), key)
			}
			objectNames[key] = owner
			copied, err := deepCopyObject(obj, owner)
			if err != nil {
				return nil, err
			}
			copied.SetNamespace(r.namespace)
			generatedPVCs = append(generatedPVCs, copied)
		}
	}
	if err := r.applyServiceAccountToken(podSpec, agentIndex); err != nil {
		return nil, err
	}
	agent = &podSpec.Containers[agentIndex]
	if err := validateAgentContainer(originalAgent, *agent, originalEnvLen, originalMountLen); err != nil {
		return nil, err
	}
	if err := validatePSA(*podMeta, *podSpec, r.psaLevel); err != nil {
		return nil, err
	}

	applyEgressProxyEnv(podSpec, agentIndex, r.egressProxyEnv)
	if stateful != nil {
		modified, err := yaml.Marshal(stateful)
		if err != nil {
			return nil, fmt.Errorf("encoding modified StatefulSet: %w", err)
		}
		docs[targetIndex] = modified
	} else {
		modified, err := yaml.Marshal(job)
		if err != nil {
			return nil, fmt.Errorf("encoding modified Job: %w", err)
		}
		docs[targetIndex] = modified
	}
	for _, obj := range generatedPVCs {
		modified, err := yaml.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("encoding appended object %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		docs = append(docs, modified)
	}
	for _, doc := range docs {
		trimmed := bytes.TrimSpace(doc)
		if len(trimmed) == 0 {
			continue
		}
		if output.Len() > 0 {
			output.WriteString("---\n")
		}
		output.Write(trimmed)
		output.WriteByte('\n')
	}
	return &output, nil
}

const saTokenVolumeName = "agent-sa-token"
const saTokenMountPath = "/var/run/secrets/kubernetes.io/serviceaccount"

// applyServiceAccountToken adds the projected SA token volume and mount
// to the agent container when any extension requests it. This is a trusted
// addition: extensions cannot create this volume through the normal
// extension-volume allowlist (#326, correction 1).
func (r *PostRenderer) applyServiceAccountToken(podSpec *corev1.PodSpec, agentIndex int) error {
	// Check if any extension requested the SA token.
	for _, add := range r.adds {
		if add.AgentServiceAccountToken {
			// Check that the volume name is not already taken.
			for _, vol := range podSpec.Volumes {
				if vol.Name == saTokenVolumeName {
					return fmt.Errorf("extension %q requested the agent service-account token, but a volume named %q already exists", add.Name, saTokenVolumeName)
				}
			}
			// The only permitted sidecar token mount is the trusted code-server
			// inheritance path, copied from the actual agent container above.
			for _, c := range append(podSpec.InitContainers, podSpec.Containers...) {
				if c.Name == "agent" {
					continue
				}
				inheritedIDE := c.Name == "code-server"
				if inheritedIDE {
					inheritedIDE = false
					for _, candidate := range r.adds {
						if candidate.Name == "code-server" && candidate.InheritAgentContainer {
							inheritedIDE = true
							break
						}
					}
				}
				for _, m := range c.VolumeMounts {
					if m.Name == saTokenVolumeName && !inheritedIDE {
						return fmt.Errorf("extension container %q must not mount the agent service-account token volume %q", c.Name, saTokenVolumeName)
					}
				}
			}
			// Add the projected volume.
			expirationSeconds := int64(3600)
			podSpec.Volumes = append(podSpec.Volumes, corev1.Volume{
				Name: saTokenVolumeName,
				VolumeSource: corev1.VolumeSource{
					Projected: &corev1.ProjectedVolumeSource{
						Sources: []corev1.VolumeProjection{
							{
								ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
									Path:              "token",
									ExpirationSeconds: &expirationSeconds,
								},
							},
							{
								ConfigMap: &corev1.ConfigMapProjection{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: "kube-root-ca.crt",
									},
									Items: []corev1.KeyToPath{
										{Key: "ca.crt", Path: "ca.crt"},
									},
								},
							},
							{
								DownwardAPI: &corev1.DownwardAPIProjection{
									Items: []corev1.DownwardAPIVolumeFile{
										{
											Path: "namespace",
											FieldRef: &corev1.ObjectFieldSelector{
												FieldPath: "metadata.namespace",
											},
										},
									},
								},
							},
						},
					},
				},
			})
			// Add the mount to the agent container only.
			agent := &podSpec.Containers[agentIndex]
			agent.VolumeMounts = append(agent.VolumeMounts, corev1.VolumeMount{
				Name:      saTokenVolumeName,
				MountPath: saTokenMountPath,
				ReadOnly:  true,
			})
			return nil
		}
	}
	return nil
}

func validateExtensionObject(owner string, obj *unstructured.Unstructured) error {
	av := obj.GetAPIVersion()
	kind := obj.GetKind()
	if _, ok := allowedObjectKinds[av+"/"+kind]; !ok {
		return fmt.Errorf("extension %q contributed disallowed object %q (apiVersion %q)", owner, kind, av)
	}
	// Service must not be LoadBalancer or NodePort
	if kind == "Service" {
		if svcType, found, err := unstructured.NestedString(obj.Object, "spec", "type"); err == nil && found {
			if svcType == "LoadBalancer" || svcType == "NodePort" {
				return fmt.Errorf("extension %q contributed Service with disallowed type %q (only ClusterIP and headless are allowed)", owner, svcType)
			}
		}
	}
	return nil
}

func validateEnvReferences(owner string, env corev1.EnvVar, ownSecrets, ownConfigMaps map[string]struct{}) error {
	if env.ValueFrom == nil {
		return nil
	}
	if env.ValueFrom.SecretKeyRef != nil {
		if _, ok := ownSecrets[env.ValueFrom.SecretKeyRef.Name]; !ok {
			return fmt.Errorf("extension %q env %q references Secret %q not owned by the extension", owner, env.Name, env.ValueFrom.SecretKeyRef.Name)
		}
	}
	if env.ValueFrom.ConfigMapKeyRef != nil {
		if _, ok := ownConfigMaps[env.ValueFrom.ConfigMapKeyRef.Name]; !ok {
			return fmt.Errorf("extension %q env %q references ConfigMap %q not owned by the extension", owner, env.Name, env.ValueFrom.ConfigMapKeyRef.Name)
		}
	}
	return nil
}

func validateVolumeReferences(owner string, vol corev1.Volume, ownSecrets, ownConfigMaps, ownClaims map[string]struct{}) error {
	switch {
	case vol.EmptyDir != nil:
		return nil
	case vol.DownwardAPI != nil:
		return nil
	case vol.Secret != nil:
		if _, ok := ownSecrets[vol.Secret.SecretName]; !ok {
			return fmt.Errorf("extension %q volume %q references Secret %q not owned by the extension", owner, vol.Name, vol.Secret.SecretName)
		}
		return nil
	case vol.ConfigMap != nil:
		if _, ok := ownConfigMaps[vol.ConfigMap.Name]; !ok {
			return fmt.Errorf("extension %q volume %q references ConfigMap %q not owned by the extension", owner, vol.Name, vol.ConfigMap.Name)
		}
		return nil
	case vol.PersistentVolumeClaim != nil:
		if _, ok := ownClaims[vol.PersistentVolumeClaim.ClaimName]; !ok {
			return fmt.Errorf("extension %q volume %q references PVC %q not owned by the extension", owner, vol.Name, vol.PersistentVolumeClaim.ClaimName)
		}
		return nil
	case vol.Projected != nil:
		for _, src := range vol.Projected.Sources {
			switch {
			case src.Secret != nil:
				if _, ok := ownSecrets[src.Secret.Name]; !ok {
					return fmt.Errorf("extension %q volume %q projected Secret %q not owned by the extension", owner, vol.Name, src.Secret.Name)
				}
			case src.ConfigMap != nil:
				if _, ok := ownConfigMaps[src.ConfigMap.Name]; !ok {
					return fmt.Errorf("extension %q volume %q projected ConfigMap %q not owned by the extension", owner, vol.Name, src.ConfigMap.Name)
				}
			case src.DownwardAPI != nil:
				// allowed — pod's own fields
			default:
				return fmt.Errorf("extension %q volume %q projected source is not allowed (only secret, configMap, and downwardAPI are permitted)", owner, vol.Name)
			}
		}
		return nil
	default:
		return fmt.Errorf("extension %q volume %q uses disallowed volume source", owner, vol.Name)
	}
}

func validateAgentContainer(original, current corev1.Container, envPrefix, mountPrefix int) error {
	if envPrefix > len(current.Env) || mountPrefix > len(current.VolumeMounts) {
		return fmt.Errorf("extensions removed existing agent env or volume mounts")
	}
	for i := 0; i < envPrefix; i++ {
		if !reflect.DeepEqual(original.Env[i], current.Env[i]) {
			return fmt.Errorf("extensions changed the existing agent env or volume mounts")
		}
	}
	for i := 0; i < mountPrefix; i++ {
		if !reflect.DeepEqual(original.VolumeMounts[i], current.VolumeMounts[i]) {
			return fmt.Errorf("extensions changed the existing agent env or volume mounts")
		}
	}
	expected := *original.DeepCopy()
	expected.Env = append(append([]corev1.EnvVar{}, original.Env...), current.Env[envPrefix:]...)
	expected.VolumeMounts = append(append([]corev1.VolumeMount{}, original.VolumeMounts...), current.VolumeMounts[mountPrefix:]...)
	if !reflect.DeepEqual(expected, current) {
		return fmt.Errorf("extensions changed fields on the agent container outside appended env and volume mounts")
	}
	return nil
}

func ownerName(owner string) string {
	if owner == "chart" {
		return "the chart"
	}
	return fmt.Sprintf("extension %q", owner)
}

// volNameFromClaim generates the pod volume name for a PVC claim.
// Uses <owner>-<claimName> to match the naming convention in capabilityrender.
// additionMountsClaim reports whether one of the addition's own volumes
// is a persistentVolumeClaim source for claimName.
func additionMountsClaim(volumes []corev1.Volume, claimName string) bool {
	for _, v := range volumes {
		if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == claimName {
			return true
		}
	}
	return false
}

func volNameFromClaim(claimName, owner string) string {
	return owner + "-" + claimName
}

func toUnstructured(value interface{}) (*unstructured.Unstructured, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var object map[string]interface{}
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	return &unstructured.Unstructured{Object: object}, nil
}

// deepCopyObject copies an unstructured object through a JSON round-trip
// instead of obj.DeepCopy(): DeepCopy panics on values that aren't plain
// JSON types (a []map[string]interface{} inside an extension's HTTPRoute
// crash-looped the reconcile, #401), while a round-trip accepts any value
// json.Marshal can encode and returns an error naming the extension and the
// object otherwise. Numbers come back as float64; sigs.k8s.io/yaml writes
// them the same way when the manifest is encoded.
func deepCopyObject(obj *unstructured.Unstructured, owner string) (*unstructured.Unstructured, error) {
	data, err := json.Marshal(obj.Object)
	if err != nil {
		return nil, fmt.Errorf("extension %q: encoding %s/%s for copy: %w", owner, obj.GetKind(), obj.GetName(), err)
	}
	var copied map[string]interface{}
	if err := json.Unmarshal(data, &copied); err != nil {
		return nil, fmt.Errorf("extension %q: decoding %s/%s for copy: %w", owner, obj.GetKind(), obj.GetName(), err)
	}
	return &unstructured.Unstructured{Object: copied}, nil
}

func validatePSA(meta metav1.ObjectMeta, spec corev1.PodSpec, level string) error {
	psaLevel := api.LevelRestricted
	switch strings.ToLower(level) {
	case "restricted":
	case "baseline":
		psaLevel = api.LevelBaseline
	case "privileged":
		psaLevel = api.LevelPrivileged
	default:
		return fmt.Errorf("unknown pod security admission level %q", level)
	}
	evaluator, err := policy.NewEvaluator(policy.DefaultChecks(), nil)
	if err != nil {
		return fmt.Errorf("creating pod security evaluator: %w", err)
	}
	results := evaluator.EvaluatePod(api.LevelVersion{Level: psaLevel, Version: api.LatestVersion()}, &meta, &spec)
	var failures []string
	for _, result := range results {
		if !result.Allowed {
			failures = append(failures, result.ForbiddenReason+" "+result.ForbiddenDetail)
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("modified agent pod violates %s pod security admission: %s", level, strings.Join(failures, "; "))
	}
	return nil
}

func volumeOwnersHas(volumes []corev1.Volume, name string) bool {
	for _, v := range volumes {
		if v.Name == name {
			return true
		}
	}
	return false
}

func replaceCodeServerWorkspaceArg(args []string, workdir string) []string {
	if len(args) > 0 && args[len(args)-1] == "/workspace" {
		args = append([]string(nil), args...)
		args[len(args)-1] = workdir
	}
	return args
}

var egressProxyEnvNames = []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "NODE_USE_ENV_PROXY"}

// applyEgressProxyEnv enforces only settings passed from AgentHive's chart
// values. It never infers proxy use from an arbitrary agent environment.
func applyEgressProxyEnv(spec *corev1.PodSpec, agentIndex int, required []corev1.EnvVar) {
	if len(required) == 0 {
		return
	}
	values := make(map[string]corev1.EnvVar, len(required))
	for _, item := range required {
		values[item.Name] = item
	}
	for i := range spec.InitContainers {
		spec.InitContainers[i].Env = forceEgressProxyEnv(spec.InitContainers[i].Env, values)
	}
	for i := range spec.Containers {
		spec.Containers[i].Env = forceEgressProxyEnv(spec.Containers[i].Env, values)
	}
}

func forceEgressProxyEnv(env []corev1.EnvVar, values map[string]corev1.EnvVar) []corev1.EnvVar {
	filtered := make([]corev1.EnvVar, 0, len(env)+len(values))
	for _, item := range env {
		if _, managed := values[item.Name]; !managed {
			filtered = append(filtered, item)
		}
	}
	for _, name := range egressProxyEnvNames {
		if item, ok := values[name]; ok {
			filtered = append(filtered, item)
		}
	}
	return filtered
}
