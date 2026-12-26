// Package capabilityrender renders an AgentCapability's agent spec block
// into typed structs that become podadditions.Addition objects. Templates
// in the spec are evaluated against a context built from the instance spec,
// fleet settings, and generated secrets. Secret references (.secrets.*,
// .surfaces.*.password) are detected from the parsed template AST and
// rendered as secretKeyRef instead of inline values.
package capabilityrender

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"
)

// RenderAgentBlock renders the entire spec.agent block of an AgentCapability
// into an AdditionResult. The agent spec is first marshalled to YAML, then
// templated with the provided context (lowercase map per design), then
// decoded into typed structs.
func RenderTemplate(raw string, data map[string]interface{}) (string, error) {
	return renderTemplate(raw, data, false)
}

// RenderTemplateStrict rejects missing map keys. Use it for draft validation;
// production rendering intentionally retains text/template's default behavior.
func RenderTemplateStrict(raw string, data map[string]interface{}) (string, error) {
	return renderTemplate(raw, data, true)
}

func renderTemplate(raw string, data map[string]interface{}, strict bool) (string, error) {
	builder := template.New("capability").Funcs(templateFunctions())
	if strict {
		builder = builder.Option("missingkey=error")
	}
	tmpl, err := builder.Parse(raw)
	if err != nil {
		return "", err
	}
	var output bytes.Buffer
	if err := tmpl.Execute(&output, data); err != nil {
		return "", err
	}
	return output.String(), nil
}

func templateFunctions() template.FuncMap {
	return template.FuncMap{
		"quote": func(s string) string { return fmt.Sprintf("%q", s) },
		"default": func(fallback, value any) any {
			if value == nil || value == "" {
				return fallback
			}
			return value
		},
		"b64enc": func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) },
		"toYaml": func(v any) string { b, _ := yaml.Marshal(v); return strings.TrimSpace(string(b)) },
		"toJson": func(v any) string { b, _ := json.Marshal(v); return string(b) },
		"trunc": func(n int, s string) string {
			if len(s) > n {
				return s[:n]
			}
			return s
		},
		"lower": strings.ToLower,
		"upper": strings.ToUpper,
		"nindent": func(n int, s string) string {
			return "\n" + strings.Repeat(" ", n) + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n"+strings.Repeat(" ", n))
		},
	}
}

func RenderAgentBlock(
	cap *v1alpha1.AgentCapability,
	id string,
	namespace string,
	instanceName string,
	agentType string,
	mode string,
	timezone string,
	settings map[string]interface{},
	fleet map[string]interface{},
	secrets map[string]string,
	surfaces map[string]SurfaceContext,
	capabilityNamespace string,
	storageClassName string,
) (*AdditionResult, error) {
	if cap.Spec.Agent == nil {
		return nil, nil
	}

	agentYAML, err := yaml.Marshal(cap.Spec.Agent)
	if err != nil {
		return nil, fmt.Errorf("marshalling agent spec: %w", err)
	}

	// Build lowercase map context per docs/design/capabilities.md.
	surfacesMap := make(map[string]interface{}, len(surfaces))
	for k, sc := range surfaces {
		surfacesMap[k] = map[string]interface{}{
			"host":     sc.Host,
			"url":      sc.URL,
			"auth":     sc.Auth,
			"password": sc.Password,
		}
	}
	// .namespace is this capability's own namespace (hive-<id>-<shortName>);
	// a capability without one gets the agent's namespace (design note).
	capNS := capabilityNamespace
	if capNS == "" {
		capNS = namespace
	}
	ctx := map[string]interface{}{
		"instance": map[string]interface{}{
			"id":        id,
			"name":      instanceName,
			"agentType": agentType,
			"mode":      mode,
			"timezone":  timezone,
		},
		"release":        namespace,
		"agentNamespace": namespace,
		"namespace":      capNS,
		"settings":       settings,
		"fleet":          fleet,
		"secrets":        secrets,
		"surfaces":       surfacesMap,
	}

	tmpl, err := template.New("agent").Funcs(templateFunctions()).Parse(string(agentYAML))
	if err != nil {
		return nil, fmt.Errorf("parsing agent template: %w", err)
	}

	// Detect secret references from the parsed template AST.
	secretRefs := detectSecretRefs(tmpl)

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, ctx); err != nil {
		return nil, fmt.Errorf("rendering agent template: %w", err)
	}

	// Decode back into typed structs.
	var rendered RenderedAgentSpec
	if err := yaml.Unmarshal(buf.Bytes(), &rendered); err != nil {
		return nil, fmt.Errorf("decoding rendered agent spec: %w", err)
	}

	result := &AdditionResult{
		SecretRefs: secretRefs,
	}

	// Build env vars with secretKeyRef for secret references.
	result.Env = buildEnvVars(rendered.Env, secretRefs, id, namespace)
	for _, sc := range rendered.Sidecars {
		c := corev1.Container{
			Name:         sc.Name,
			Image:        sc.Image,
			Command:      sc.Command,
			Args:         sc.Args,
			Env:          buildEnvVars(sc.Env, secretRefs, id, namespace),
			EnvFrom:      buildEnvFrom(sc.EnvFrom),
			Ports:        buildContainerPorts(sc.Ports),
			VolumeMounts: buildVolumeMounts(sc.VolumeMounts, id),
		}
		if sc.ReadinessProbe != nil {
			c.ReadinessProbe = buildProbe(sc.ReadinessProbe)
		}
		if sc.LivenessProbe != nil {
			c.LivenessProbe = buildProbe(sc.LivenessProbe)
		}
		if sc.Resources != "" {
			if res, err := parseResources(sc.Resources); err == nil {
				c.Resources = res
			}
		}
		if len(sc.SecurityContext.Raw) > 0 {
			var scCtx corev1.SecurityContext
			if err := json.Unmarshal(sc.SecurityContext.Raw, &scCtx); err == nil {
				c.SecurityContext = &scCtx
			}
		}
		result.Sidecars = append(result.Sidecars, c)
	}

	for _, ic := range rendered.InitContainers {
		c := corev1.Container{
			Name:         ic.Name,
			Image:        ic.Image,
			Command:      ic.Command,
			Args:         ic.Args,
			Env:          buildEnvVars(ic.Env, secretRefs, id, namespace),
			Ports:        buildContainerPorts(ic.Ports),
			VolumeMounts: buildVolumeMounts(ic.VolumeMounts, id),
		}
		if len(ic.SecurityContext.Raw) > 0 {
			var scCtx corev1.SecurityContext
			if err := json.Unmarshal(ic.SecurityContext.Raw, &scCtx); err == nil {
				c.SecurityContext = &scCtx
			}
		}
		result.InitContainers = append(result.InitContainers, c)
	}

	// Build volumes.
	for _, vs := range rendered.Volumes {
		vol := corev1.Volume{Name: volName(id, vs.Name)}
		if vs.Persistent != nil && vs.Persistent.Size != "" {
			claimName := pvcName(namespace, id, vs.Name)
			vol.VolumeSource.PersistentVolumeClaim = &corev1.PersistentVolumeClaimVolumeSource{
				ClaimName: claimName,
			}
			qty, err := resource.ParseQuantity(vs.Persistent.Size)
			if err != nil {
				return nil, fmt.Errorf("invalid persistent volume size %q for volume %q: %w", vs.Persistent.Size, vs.Name, err)
			}
			claim := corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{
					Name:      claimName,
					Namespace: namespace,
					Annotations: map[string]string{
						"helm.sh/resource-policy": "keep",
					},
				},
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					StorageClassName: optionalString(storageClassName),
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceStorage: qty,
						},
					},
				},
			}
			if vs.Persistent.GrowExisting == "true" {
				claim.Annotations[GrowExistingAnnotation] = "true"
			}
			// The post-renderer turns VolumeClaims into the one PVC object
			// (and applies the legacy claim-template rule); emitting another
			// PVC here made a fresh install create the claim twice.
			result.VolumeClaims = append(result.VolumeClaims, claim)
		}
		result.Volumes = append(result.Volumes, vol)
	}

	// Build files as ConfigMap.
	if len(rendered.Files) > 0 {
		data := make(map[string]string)
		for _, f := range rendered.Files {
			data[f.Path] = f.Content
		}
		cm := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]interface{}{
				"name":      cmName(id),
				"namespace": namespace,
			},
			"data": data,
		}}
		result.Objects = append(result.Objects, cm)
		result.Volumes = append(result.Volumes, corev1.Volume{
			Name: volName(id, "files"),
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: cmName(id)},
				},
			},
		})
		for _, f := range rendered.Files {
			result.AgentMounts = append(result.AgentMounts, corev1.VolumeMount{
				Name:      volName(id, "files"),
				MountPath: f.Path,
				SubPath:   baseName(f.Path),
			})
		}
	}

	// Build secret object for secret references.
	// Surface passwords are excluded: they are wired directly to the
	// managed extension secret, not a Helm-rendered copy.
	if len(secretRefs) > 0 {
		secretData := make(map[string]string)
		for ref := range secretRefs {
			if strings.HasPrefix(ref, "surface.") {
				// Surface password: skip (managed by extension secret).
				continue
			}
			if val, ok := secrets[ref]; ok {
				secretData[ref] = val
			} else if parts := splitSurfaceRef(ref); len(parts) == 2 {
				if sc, ok := surfaces[parts[0]]; ok && parts[1] == "password" {
					secretData[ref] = sc.Password
				}
			}
		}
		if len(secretData) > 0 {
			encodedData := make(map[string]interface{})
			for k, v := range secretData {
				encodedData[k] = base64.StdEncoding.EncodeToString([]byte(v))
			}
			secret := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "Secret",
				"metadata": map[string]interface{}{
					"name":      secretName(id),
					"namespace": namespace,
				},
				"data": encodedData,
			}}
			result.Objects = append(result.Objects, secret)
		}
	}

	// envFrom Secrets are never rendered into the Helm release. AgentHive
	// writes them itself, outside Helm.

	result.PodSecurity = rendered.PodSecurity

	return result, nil
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// SurfaceContext holds the context for a surface (host, URL, auth, password).
type SurfaceContext struct {
	Host     string
	URL      string
	Auth     string
	Password string
}

// AdditionResult is the rendered output of an agent block.
type AdditionResult struct {
	Env            []corev1.EnvVar
	InitContainers []corev1.Container
	Sidecars       []corev1.Container
	Volumes        []corev1.Volume
	VolumeClaims   []corev1.PersistentVolumeClaim
	AgentMounts    []corev1.VolumeMount
	Objects        []*unstructured.Unstructured
	SecretRefs     map[string]struct{}
	PodSecurity    string
}

// RenderedAgentSpec is the YAML-decoded form of the rendered agent block.
type RenderedAgentSpec struct {
	Env            []RenderedEnvEntry  `json:"env,omitempty"`
	InitContainers []RenderedContainer `json:"initContainers,omitempty"`
	Sidecars       []RenderedContainer `json:"sidecars,omitempty"`
	Volumes        []RenderedVolume    `json:"volumes,omitempty"`
	Files          []RenderedFile      `json:"files,omitempty"`
	PodSecurity    string              `json:"podSecurity,omitempty"`
}

// RenderedEnvEntry is a rendered environment variable.
type RenderedEnvEntry struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// RenderedContainer is a rendered container spec.
type RenderedContainer struct {
	Name            string             `json:"name"`
	Image           string             `json:"image"`
	Command         []string           `json:"command,omitempty"`
	Args            []string           `json:"args,omitempty"`
	Env             []RenderedEnvEntry `json:"env,omitempty"`
	EnvFrom         []RenderedEnvFrom  `json:"envFrom,omitempty"`
	Ports           []ContainerPort    `json:"ports,omitempty"`
	VolumeMounts    []VolumeMount      `json:"volumeMounts,omitempty"`
	Resources       string             `json:"resources,omitempty"`
	SecurityContext RawJSON            `json:"securityContext,omitempty"`
	ReadinessProbe  *RenderedProbe     `json:"readinessProbe,omitempty"`
	LivenessProbe   *RenderedProbe     `json:"livenessProbe,omitempty"`
}

// RenderedVolume is a rendered volume spec.
type RenderedVolume struct {
	Name       string                `json:"name"`
	Persistent *PersistentVolumeSpec `json:"persistent,omitempty"`
}

// PersistentVolumeSpec is the persistent volume config.
type PersistentVolumeSpec struct {
	Size         string `json:"size,omitempty"`
	GrowExisting string `json:"growExisting,omitempty"`
}

// RenderedFile is a rendered file spec.
type RenderedFile struct {
	Path    string `json:"path"`
	Content string `json:"content,omitempty"`
}

// ContainerPort is a rendered container port.
type ContainerPort struct {
	Name          string `json:"name,omitempty"`
	ContainerPort int32  `json:"containerPort"`
}

// VolumeMount is a rendered volume mount.
type VolumeMount struct {
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// RawJSON is a raw JSON field.
type RawJSON struct {
	Raw json.RawMessage
}

// RenderedEnvFrom is a rendered env-from source.
type RenderedEnvFrom struct {
	SecretRef    *RenderedEnvFromSecretRef    `json:"secretRef,omitempty"`
	ConfigMapRef *RenderedEnvFromConfigMapRef `json:"configMapRef,omitempty"`
}

// RenderedEnvFromSecretRef is a reference to a Secret for env-from.
type RenderedEnvFromSecretRef struct {
	Name string `json:"name"`
}

// RenderedEnvFromConfigMapRef is a reference to a ConfigMap for env-from.
type RenderedEnvFromConfigMapRef struct {
	Name string `json:"name"`
}

// RenderedProbe is a rendered container probe.
type RenderedProbe struct {
	TCPSocket           *RenderedProbeTCPSocket `json:"tcpSocket,omitempty"`
	InitialDelaySeconds int32                   `json:"initialDelaySeconds,omitempty"`
	PeriodSeconds       int32                   `json:"periodSeconds,omitempty"`
}

// RenderedProbeTCPSocket describes a TCP socket probe.
type RenderedProbeTCPSocket struct {
	Port string `json:"port"`
}

func (r *RawJSON) UnmarshalJSON(data []byte) error {
	r.Raw = data
	return nil
}

// detectSecretRefs walks the parsed template AST to find references to
// .secrets.* or .surfaces.*.password. Uses parse.FieldNode to detect
// these from the tree structure, not from string matching.
func detectSecretRefs(tmpl *template.Template) map[string]struct{} {
	refs := make(map[string]struct{})
	for _, t := range tmpl.Templates() {
		walkNode(t.Tree.Root, refs)
	}
	return refs
}

func walkNode(node parse.Node, refs map[string]struct{}) {
	if node == nil {
		return
	}

	switch n := node.(type) {
	case *parse.FieldNode:
		// Only lowercase field names are valid (design: .secrets.*, .surfaces.*.password).
		ident := n.Ident
		if len(ident) >= 2 && ident[0] == "secrets" {
			refs[ident[1]] = struct{}{}
		}
		if len(ident) >= 3 && ident[0] == "surfaces" && ident[2] == "password" {
			refs["surface."+ident[1]] = struct{}{}
		}
		// FieldNode is a leaf node; no children to walk.

	case *parse.ListNode:
		for _, child := range n.Nodes {
			walkNode(child, refs)
		}

	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			walkNode(cmd, refs)
		}

	case *parse.ActionNode:
		walkNode(n.Pipe, refs)

	case *parse.BranchNode:
		walkNode(n.Pipe, refs)
		walkNode(n.List, refs)
		if n.ElseList != nil {
			walkNode(n.ElseList, refs)
		}

	case *parse.RangeNode:
		// RangeNode embeds BranchNode.
		walkNode(n.Pipe, refs)
		walkNode(n.List, refs)
		if n.ElseList != nil {
			walkNode(n.ElseList, refs)
		}

	case *parse.IfNode:
		walkNode(n.Pipe, refs)
		walkNode(n.List, refs)
		if n.ElseList != nil {
			walkNode(n.ElseList, refs)
		}

	case *parse.WithNode:
		// WithNode embeds BranchNode.
		walkNode(n.Pipe, refs)
		walkNode(n.List, refs)
		if n.ElseList != nil {
			walkNode(n.ElseList, refs)
		}

	case *parse.DotNode, *parse.VariableNode:
		// Leaf nodes, nothing to extract.

	case *parse.CommandNode:
		for _, arg := range n.Args {
			walkNode(arg, refs)
		}
	}
}

// buildEnvVars creates EnvVar slices, using secretKeyRef for secret references.
// Surface passwords (ref starts with "surface.") use the managed extension secret
// (namespace-capID-ext) with key "surface-<key>-password". Other secret refs
// (.secrets.*) use the rendered secret (capID-secret) with the ref as the key.
func buildEnvVars(envs []RenderedEnvEntry, secretRefs map[string]struct{}, capID, namespace string) []corev1.EnvVar {
	var result []corev1.EnvVar
	for _, e := range envs {
		ev := corev1.EnvVar{Name: e.Name}
		ref := findSecretRef(e.Value, secretRefs)
		if ref != "" {
			if strings.HasPrefix(ref, "surface.") {
				// Surface password: wire directly to the managed extension secret.
				surfaceKey := strings.TrimPrefix(ref, "surface.")
				ev.ValueFrom = &corev1.EnvVarSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: extensionSecretName(namespace, capID),
						},
						Key: "surface-" + surfaceKey + "-password",
					},
				}
			} else {
				// .secrets.* ref: use the rendered secret.
				ev.ValueFrom = &corev1.EnvVarSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: secretName(capID),
						},
						Key: ref,
					},
				}
			}
		} else {
			ev.Value = e.Value
		}
		result = append(result, ev)
	}
	return result
}

func findSecretRef(value string, refs map[string]struct{}) string {
	for ref := range refs {
		// Only lowercase template field names are valid.
		if strings.HasPrefix(ref, "surface.") {
			surfaceKey := strings.TrimPrefix(ref, "surface.")
			patterns := []string{
				"{{ .surfaces." + surfaceKey + ".password }}",
				"{{.surfaces." + surfaceKey + ".password}}",
			}
			for _, p := range patterns {
				if value == p {
					return ref
				}
			}
		} else {
			patterns := []string{
				"{{ .secrets." + ref + " }}",
				"{{.secrets." + ref + "}}",
			}
			for _, p := range patterns {
				if value == p {
					return ref
				}
			}
		}
	}
	return ""
}

func buildContainerPorts(ports []ContainerPort) []corev1.ContainerPort {
	var result []corev1.ContainerPort
	for _, p := range ports {
		result = append(result, corev1.ContainerPort{
			Name:          p.Name,
			ContainerPort: p.ContainerPort,
		})
	}
	return result
}

func buildVolumeMounts(mounts []VolumeMount, capID string) []corev1.VolumeMount {
	var result []corev1.VolumeMount
	for _, m := range mounts {
		name := m.Name
		if name != "workspace" {
			name = volName(capID, name)
		}
		result = append(result, corev1.VolumeMount{
			Name:      name,
			MountPath: m.MountPath,
			ReadOnly:  m.ReadOnly,
		})
	}
	return result
}

func parseResources(s string) (corev1.ResourceRequirements, error) {
	var res corev1.ResourceRequirements
	if err := yaml.Unmarshal([]byte(s), &res); err != nil {
		return res, err
	}
	return res, nil
}

func volName(capID, volName string) string {
	return capID + "-" + volName
}

// pvcName is an extension volume's claim: <release>-<id>-<volume>. An agent's
// Helm release name is its namespace (hive-<id>), so code-server's data claim
// stays <release>-code-server-data, the name the chart used before #325.
// GrowExistingAnnotation marks a capability claim whose size was set
// explicitly, so the post-renderer may grow an existing, smaller claim to it.
// Without it an existing claim keeps its live size.
const GrowExistingAnnotation = "agenthive.io/grow-existing"

func pvcName(release, capID, volName string) string {
	return release + "-" + capID + "-" + volName
}

func cmName(capID string) string {
	return capID + "-files"
}

func secretName(capID string) string {
	return capID + "-secret"
}

// extensionSecretName returns the managed extension secret name
// for surface passwords and generated secrets.
func extensionSecretName(namespace, capID string) string {
	return namespace + "-" + capID + "-ext"
}

func baseName(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}

func splitSurfaceRef(ref string) []string {
	for i := len(ref) - 1; i >= 0; i-- {
		if ref[i] == '.' {
			return []string{ref[:i], ref[i+1:]}
		}
	}
	return []string{ref}
}

func buildEnvFrom(envFrom []RenderedEnvFrom) []corev1.EnvFromSource {
	result := make([]corev1.EnvFromSource, 0, len(envFrom))
	for _, source := range envFrom {
		item := corev1.EnvFromSource{}
		if source.SecretRef != nil {
			item.SecretRef = &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: source.SecretRef.Name}}
		}
		if source.ConfigMapRef != nil {
			item.ConfigMapRef = &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: source.ConfigMapRef.Name}}
		}
		result = append(result, item)
	}
	return result
}

func buildProbe(probe *RenderedProbe) *corev1.Probe {
	result := &corev1.Probe{
		InitialDelaySeconds: probe.InitialDelaySeconds,
		PeriodSeconds:       probe.PeriodSeconds,
	}
	if probe.TCPSocket != nil {
		result.TCPSocket = &corev1.TCPSocketAction{Port: intstr.FromString(probe.TCPSocket.Port)}
	}
	return result
}

// Unused
var _ = metav1.Now
