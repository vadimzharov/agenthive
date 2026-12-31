package instances

import (
	"context"
	"crypto/sha256"
	"fmt"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"path"
	"regexp"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/capabilityrender"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8syaml "sigs.k8s.io/yaml"
)

func shArg(arg string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`").Replace(arg) + `"`
}

func shellCommand(args []string) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = shArg(arg)
	}
	return strings.Join(parts, " ")
}

// splitDigestImageReference separates a registry reference without mistaking
// a port colon for a tag separator. The chart renders the digest independently
// so digest-only references do not become the invalid "repo:@sha256:...".
func splitDigestImageReference(ref string) (repository, tag, digest string) {
	name, digest, _ := strings.Cut(ref, "@")
	lastSlash, lastColon := strings.LastIndex(name, "/"), strings.LastIndex(name, ":")
	repository, tag = name, ""
	if lastColon > lastSlash {
		repository, tag = name[:lastColon], name[lastColon+1:]
	}
	return repository, tag, digest
}

var agentFileKeySafe = regexp.MustCompile(`[^-._a-zA-Z0-9]+`)

func agentFileConfigMapKey(filePath string) string {
	base := agentFileKeySafe.ReplaceAllString(path.Base(filePath), "-")
	base = strings.Trim(base, "-._")
	if base == "" {
		base = "file"
	}
	if len(base) > 40 {
		base = base[:40]
	}
	sum := sha256.Sum256([]byte(filePath))
	return fmt.Sprintf("%s-%x", base, sum[:5])
}

func (p *Provisioner) validAgentDefinition(ctx context.Context, agentType AgentType) (*v1alpha1.AgentDefinition, bool) {
	if d := draftDefinition(agentType); d != nil {
		return d, true
	}
	if p.definitionClient == nil {
		return nil, false
	}
	var d v1alpha1.AgentDefinition
	if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: string(agentType)}, &d); err != nil {
		return nil, false
	}
	c := apiMeta.FindStatusCondition(d.Status.Conditions, "Valid")
	if c == nil || c.Status != metav1.ConditionTrue {
		return nil, false
	}
	return &d, true
}

// agentDefinition resolves a validated definition, falling back to embedded
// built-in seeds when no API definition is available (the same policy used by
// agent values rendering).
func (p *Provisioner) agentDefinition(ctx context.Context, agentType AgentType) (*v1alpha1.AgentDefinition, error) {
	if d, ok := p.validAgentDefinition(ctx, agentType); ok {
		return d, nil
	}
	for _, candidate := range agentseeds.Seeds() {
		if candidate.ID == string(agentType) {
			var d v1alpha1.AgentDefinition
			if err := k8syaml.Unmarshal([]byte(candidate.YAML), &d); err != nil {
				return nil, fmt.Errorf("decode embedded agent definition %q: %w", agentType, err)
			}
			return &d, nil
		}
	}
	return nil, fmt.Errorf("no valid agent definition for type %q", agentType)
}

// AgentAdapter returns the validated adapter for an instance's current agent definition.
func (p *Provisioner) AgentAdapter(ctx context.Context, agentType AgentType) (string, error) {
	if p.definitionClient == nil {
		definition, err := p.agentDefinition(ctx, agentType)
		if err != nil {
			return "", ErrNotFound
		}
		return definition.Spec.Adapter, nil
	}
	var definition v1alpha1.AgentDefinition
	err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: string(agentType)}, &definition)
	if apierrors.IsNotFound(err) {
		if fallback, fallbackErr := p.agentDefinition(ctx, agentType); fallbackErr == nil {
			return fallback.Spec.Adapter, nil
		}
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	condition := apiMeta.FindStatusCondition(definition.Status.Conditions, "Valid")
	if condition == nil || condition.Status != metav1.ConditionTrue {
		return "", ErrNotFound
	}
	return definition.Spec.Adapter, nil
}

func definitionTemplateContext(spec StoredSpec, s v1alpha1.AgentDefinitionSpec, llm map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"instance": map[string]interface{}{"id": spec.ID, "name": spec.Name, "mode": spec.Mode, "timezone": instanceTimezone},
		"paths":    map[string]interface{}{"config": s.Paths.Config, "data": s.Paths.Data, "uploads": s.Paths.Uploads, "skills": s.Paths.Skills, "skillsMount": s.Paths.SkillsMount},
		"user":     map[string]interface{}{"name": s.User.Name, "home": s.User.Home},
		"llm":      llm,
		"chat":     map[string]interface{}{"enabled": spec.hasChatCapability()},
	}
}

func (s StoredSpec) hasChatCapability() bool {
	_, enabled := s.Capabilities["chat"]
	return enabled
}

func renderDefinitionString(raw string, context map[string]interface{}) (string, error) {
	return capabilityrender.RenderTemplate(raw, context)
}

func (p *Provisioner) buildAgentValues(ctx context.Context, spec StoredSpec) (map[string]interface{}, error) {
	fleet := AgentDefinitionResources{}
	if p.agentSettings != nil {
		var err error
		fleet, err = p.agentSettings.GetAgentDefinitionResourceSettings(ctx, string(spec.AgentType))
		if err != nil {
			return nil, fmt.Errorf("reading resource defaults for %q: %w", spec.AgentType, err)
		}
	}
	return p.buildAgentValuesWithResources(ctx, spec, fleet)
}

func (p *Provisioner) buildAgentValuesWithResources(ctx context.Context, spec StoredSpec, fleet AgentDefinitionResources) (map[string]interface{}, error) {
	if spec.AgentType == "" {
		// Records from before agentType existed are opencode agents
		// (resolveAgentType's default).
		spec.AgentType = AgentOpenCode
	}
	d, err := p.agentDefinition(ctx, spec.AgentType)
	if err != nil {
		return nil, err
	}
	s := d.Spec
	resources := s.Resources.DeepCopy()
	if resources.Requests == nil {
		resources.Requests = corev1.ResourceList{}
	}
	if _, ok := resources.Requests[corev1.ResourceCPU]; !ok {
		resources.Requests[corev1.ResourceCPU] = resource.MustParse(defaultAgentRequestsCPU)
	}
	if _, ok := resources.Requests[corev1.ResourceMemory]; !ok {
		resources.Requests[corev1.ResourceMemory] = resource.MustParse(defaultAgentRequestsMemory)
	}
	if resources.Limits == nil {
		resources.Limits = corev1.ResourceList{}
	}
	if _, ok := resources.Limits[corev1.ResourceMemory]; !ok {
		resources.Limits[corev1.ResourceMemory] = resource.MustParse(defaultAgentLimitsMemory)
	}
	setResource := func(isLimit bool, name corev1.ResourceName, definition, fleetValue, instanceValue string) {
		value := firstNonEmpty(instanceValue, fleetValue, definition)
		if value == "" {
			return
		}
		q, e := resource.ParseQuantity(value)
		if e != nil {
			return
		}
		list := resources.Requests
		if isLimit {
			list = resources.Limits
		}
		if list == nil {
			list = corev1.ResourceList{}
		}
		list[name] = q
		if isLimit {
			resources.Limits = list
		} else {
			resources.Requests = list
		}
	}
	resourceText := func(list corev1.ResourceList, name corev1.ResourceName) string {
		if q, ok := list[name]; ok {
			return q.String()
		}
		return ""
	}
	setResource(false, corev1.ResourceCPU, resourceText(s.Resources.Requests, corev1.ResourceCPU), fleet.RequestsCPU, spec.ResourceRequestsCPU)
	setResource(false, corev1.ResourceMemory, resourceText(s.Resources.Requests, corev1.ResourceMemory), fleet.RequestsMemory, spec.ResourceRequestsMemory)
	setResource(true, corev1.ResourceCPU, resourceText(s.Resources.Limits, corev1.ResourceCPU), fleet.LimitsCPU, spec.ResourceLimitsCPU)
	setResource(true, corev1.ResourceMemory, resourceText(s.Resources.Limits, corev1.ResourceMemory), fleet.LimitsMemory, spec.ResourceLimitsMemory)
	repo, tag := "", ""
	if parts := strings.SplitN(s.Install.Image, ":", 2); len(parts) == 2 {
		repo, tag = parts[0], parts[1]
	} else {
		repo = s.Install.Image
	}
	llm, llmEnv, err := agentLLMValues(spec, s)
	if err != nil {
		return nil, err
	}
	templateContext := definitionTemplateContext(spec, s, llm)
	userEnv, err := p.userCacheEnvNames(ctx, spec)
	if err != nil {
		return nil, err
	}
	env := make([]map[string]string, 0, len(s.Env)+len(llmEnv))
	for _, e := range append(append([]v1alpha1.AgentEnvSpec{}, s.Env...), llmEnv...) {
		if _, own := userEnv[e.Name]; own {
			continue
		}
		value, err := renderDefinitionString(e.Value, templateContext)
		if err != nil {
			return nil, fmt.Errorf("render agent env %s: %w", e.Name, err)
		}
		if e.OmitEmpty && value == "" {
			continue
		}
		env = append(env, map[string]string{"name": e.Name, "value": value})
	}
	if spec.hasChatCapability() && s.Interactive != nil && s.Interactive.Wake != nil {
		env = append(env, map[string]string{"name": "AGENTHIVE_SESSION_ENV", "value": s.Interactive.Wake.SessionEnv})
		if len(s.Interactive.Wake.Send) == 0 {
			// An open session only gets the answer from a waiting command.
			env = append(env, map[string]string{"name": "AGENTHIVE_SESSION_WAIT", "value": "background"})
		}
	}
	files, err := renderAgentFiles(d.Name, spec, s, templateContext)
	if err != nil {
		return nil, err
	}
	if spec.hasChatCapability() && s.Interactive != nil && s.Interactive.Wake != nil {
		files = append(files, map[string]interface{}{
			"key":  agentFileConfigMapKey("/etc/agenthive/chat/wake-check.sh"),
			"path": "/etc/agenthive/chat/wake-check.sh", "mode": "overlay", // mounted: the agent can't write to /etc
			"content": WakeCommandScript(s.Interactive.Wake.Check, false),
		})
	}
	interactive := map[string]interface{}{}
	if s.Interactive != nil {
		if w := s.Interactive.Web; w != nil {
			terminal := interface{}(nil)
			if w.Terminal != nil {
				terminal = map[string]interface{}{"command": shellCommand(w.Terminal.Command)}
			}
			interactive = map[string]interface{}{"kind": "web", "command": shellCommand(w.Command), "argv": stringsToInterfaces(w.Command), "port": w.Port, "passwordEnv": w.PasswordEnv, "terminal": terminal}
		} else if x := s.Interactive.Terminal; x != nil {
			interactive = map[string]interface{}{"kind": "terminal", "command": shellCommand(x.Command), "terminal": nil}
		}
	}
	taskCommand := ""
	taskValues := map[string]interface{}{"command": taskCommand}
	if s.Task != nil {
		taskCommand = shellCommand(s.Task.Command)
		taskValues["command"] = taskCommand
		if s.Task.Output == "adapter" && d.Spec.Adapter == "claude" {
			if adapter, ok := adapterFor(d.Spec.Adapter).(taskOutputAdapter); ok {
				taskValues["outputArgs"] = shellCommand(adapter.TaskArgs())
				taskValues["outputProjector"] = shArg(claudeProjectNode)
			}
		}
	}
	// #958: resolve the per-definition image override here, before the npm flow branches.
	// npm definitions (#640): an init container installs the pinned CLI onto
	// the data volume; its bin/ goes on PATH. The pod runs the base image.
	var cli map[string]interface{}
	valuesDigest := ""
	cliBin := ""
	if n := s.Install.NPM; n != nil {
		var imageOverride *AgentDefinitionImage
		if p.agentSettings != nil {
			all, err := p.agentSettings.GetAgentDefinitionSettings(ctx)
			if err != nil {
				return nil, fmt.Errorf("reading image override for %q: %w", spec.AgentType, err)
			}
			imageOverride = all[string(spec.AgentType)].Image
		}
		if imageOverride != nil {
			repo, tag, valuesDigest = splitDigestImageReference(imageOverride.Reference)
		} else {
			if parts := strings.SplitN(s.Install.BaseImage, ":", 2); len(parts) == 2 {
				repo, tag = parts[0], parts[1]
			} else {
				repo, tag = s.Install.BaseImage, ""
			}
			bin := n.Bin
			if bin == "" && s.Interactive != nil {
				if t := s.Interactive.Terminal; t != nil && len(t.Command) > 0 {
					bin = t.Command[0]
				} else if w := s.Interactive.Web; w != nil && len(w.Command) > 0 {
					bin = w.Command[0]
				}
			}
			cli = map[string]interface{}{
				"package": n.Package, "version": n.Version, "integrity": n.Integrity,
				"ignoreScripts": n.IgnoreScripts, "bin": bin, "baseImage": s.Install.BaseImage,
			}
			cliBin = s.Paths.Data + "/agent-cli/" + n.Package + "@" + n.Version + "/bin"
		}
		if imageOverride != nil {
			cli = nil
			cliBin = ""
		}
	}
	values := map[string]interface{}{
		"image": map[string]interface{}{"repository": repo, "tag": tag, "digest": valuesDigest},
		"user":  map[string]interface{}{"name": s.User.Name, "home": s.User.Home},
		"paths": map[string]interface{}{"config": s.Paths.Config, "data": s.Paths.Data, "uploads": s.Paths.Uploads, "skills": s.Paths.Skills, "skillsMount": s.Paths.SkillsMount},
		"env":   env, "llm": llm, "files": files, "interactive": interactive,
		"task": taskValues, "setupScript": s.Setup,
		"cli":       cli,
		"cliBin":    cliBin,
		"extraPath": stringsToInterfaces(append(append([]string(nil), s.Install.ExtraPath...), s.Paths.Data+"/go/bin")),
	}
	if len(resources.Requests) > 0 || len(resources.Limits) > 0 {
		resourceValues := map[string]interface{}{}
		if len(resources.Requests) > 0 {
			requestValues := map[string]interface{}{}
			for name, q := range resources.Requests {
				requestValues[string(name)] = q.String()
			}
			resourceValues["requests"] = requestValues
		}
		if len(resources.Limits) > 0 {
			limitValues := map[string]interface{}{}
			for name, q := range resources.Limits {
				limitValues[string(name)] = q.String()
			}
			resourceValues["limits"] = limitValues
		}
		values["resources"] = resourceValues
	}
	return values, nil
}

func stringsToInterfaces(in []string) []interface{} {
	out := make([]interface{}, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// agentLLMValues builds the `llm` template value and the gateway env of a
// definition for one agent. Shared by buildAgentValues and the harness
// fingerprint, so both see the same inputs.
func agentLLMValues(spec StoredSpec, s v1alpha1.AgentDefinitionSpec) (map[string]interface{}, []v1alpha1.AgentEnvSpec, error) {
	llmEnabled := spec.LLMBaseURL != ""
	model := firstOrEmpty(spec.LLMModels)
	if llmEnabled && model == "" && s.LLM != nil && s.LLM.RequiresModel {
		return nil, nil, fmt.Errorf("llmModels must have at least one entry to configure Codex's default model")
	}
	llm := map[string]interface{}{"enabled": llmEnabled, "baseUrl": spec.LLMBaseURL, "defaultModel": model, "keyEnv": ""}
	models := append([]string(nil), spec.LLMModels...)
	llm["models"] = models
	llmEnv := []v1alpha1.AgentEnvSpec(nil)
	if s.LLM != nil {
		llm["keyEnv"] = s.LLM.KeyEnv
		// The gateway env only exists while a gateway is configured, as
		// the chart rendered it before #639.
		if llmEnabled {
			llmEnv = s.LLM.Env
		}
	}
	return llm, llmEnv, nil
}

// renderAgentFiles renders a definition's files (templates and adapter
// output) as the chart's `agent.files` value. Shared by buildAgentValues and
// the harness fingerprint, so a file change always flags the agent.
func renderAgentFiles(name string, spec StoredSpec, s v1alpha1.AgentDefinitionSpec, templateContext map[string]interface{}) ([]map[string]interface{}, error) {
	adapterFiles := map[string]string{}
	for _, file := range s.Files {
		if !file.FromAdapter {
			continue
		}
		adapter := adapterFor(s.Adapter)
		if adapter == nil {
			return nil, fmt.Errorf("agent definition %q marks file %q for an unsupported adapter %q", name, file.Path, s.Adapter)
		}
		var err error
		adapterFiles, err = adapter.RenderFiles(spec, s.Files)
		if err != nil {
			return nil, err
		}
		break
	}
	files := make([]map[string]interface{}, 0, len(s.Files))
	fileBytes := 0
	for _, f := range s.Files {
		if isChatOnlyAgentFile(f.Path) && !spec.hasChatCapability() {
			continue
		}
		content := f.Content
		if f.FromAdapter {
			content = adapterFiles[f.Path]
		} else if content != "" {
			var err error
			content, err = renderDefinitionString(content, templateContext)
			if err != nil {
				return nil, fmt.Errorf("render agent file %s: %w", f.Path, err)
			}
		}
		if f.FromAdapter && content == "" {
			continue
		}
		fileBytes += len(content)
		if fileBytes > 900*1024 {
			return nil, fmt.Errorf("agent definition %q rendered file content exceeds 900 KiB", name)
		}
		files = append(files, map[string]interface{}{"key": agentFileConfigMapKey(f.Path), "path": f.Path, "mode": f.Mode, "content": content, "fromAdapter": f.FromAdapter})
	}
	return files, nil
}
