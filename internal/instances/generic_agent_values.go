package instances

import (
	"context"
	"fmt"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/capabilityrender"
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

func (p *Provisioner) validAgentDefinition(ctx context.Context, agentType AgentType) (*v1alpha1.AgentDefinition, bool) {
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

func definitionTemplateContext(spec StoredSpec, s v1alpha1.AgentDefinitionSpec, llm map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"instance": map[string]interface{}{"id": spec.ID, "name": spec.Name, "mode": spec.Mode, "timezone": instanceTimezone},
		"paths":    map[string]interface{}{"config": s.Paths.Config, "data": s.Paths.Data, "uploads": s.Paths.Uploads, "skills": s.Paths.Skills, "skillsMount": s.Paths.SkillsMount},
		"user":     map[string]interface{}{"name": s.User.Name, "home": s.User.Home},
		"llm":      llm,
	}
}

func renderDefinitionString(raw string, context map[string]interface{}) (string, error) {
	return capabilityrender.RenderTemplate(raw, context)
}

func (p *Provisioner) buildAgentValues(ctx context.Context, spec StoredSpec) (map[string]interface{}, error) {
	if spec.AgentType == "" {
		// Records from before agentType existed are opencode agents
		// (resolveAgentType's default).
		spec.AgentType = AgentOpenCode
	}
	d, ok := p.validAgentDefinition(ctx, spec.AgentType)
	if !ok {
		var seed string
		for _, candidate := range agentseeds.Seeds() {
			if candidate.ID == string(spec.AgentType) {
				seed = candidate.YAML
				break
			}
		}
		if seed == "" {
			return nil, fmt.Errorf("no valid agent definition for non-built-in type %q", spec.AgentType)
		}
		var fallback v1alpha1.AgentDefinition
		if err := k8syaml.Unmarshal([]byte(seed), &fallback); err != nil {
			return nil, fmt.Errorf("decode embedded agent definition %q: %w", spec.AgentType, err)
		}
		d = &fallback
	}
	s := d.Spec
	repo, tag := "", ""
	if parts := strings.SplitN(s.Install.Image, ":", 2); len(parts) == 2 {
		repo, tag = parts[0], parts[1]
	} else {
		repo = s.Install.Image
	}
	llmEnabled := spec.LLMBaseURL != ""
	model := firstOrEmpty(spec.LLMModels)
	if llmEnabled && model == "" && s.LLM != nil && s.LLM.RequiresModel {
		return nil, fmt.Errorf("llmModels must have at least one entry to configure Codex's default model")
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
	templateContext := definitionTemplateContext(spec, s, llm)
	env := make([]map[string]string, 0, len(s.Env)+len(llmEnv))
	for _, e := range append(append([]v1alpha1.AgentEnvSpec{}, s.Env...), llmEnv...) {
		value, err := renderDefinitionString(e.Value, templateContext)
		if err != nil {
			return nil, fmt.Errorf("render agent env %s: %w", e.Name, err)
		}
		if e.OmitEmpty && value == "" {
			continue
		}
		env = append(env, map[string]string{"name": e.Name, "value": value})
	}
	files := make([]map[string]interface{}, 0, len(s.Files))
	for _, f := range s.Files {
		content := f.Content
		if !f.FromAdapter && content != "" {
			var err error
			content, err = renderDefinitionString(content, templateContext)
			if err != nil {
				return nil, fmt.Errorf("render agent file %s: %w", f.Path, err)
			}
		}
		files = append(files, map[string]interface{}{"path": f.Path, "mode": f.Mode, "content": content, "fromAdapter": f.FromAdapter})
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
	return map[string]interface{}{
		"image": map[string]interface{}{"repository": repo, "tag": tag},
		"user":  map[string]interface{}{"name": s.User.Name, "home": s.User.Home},
		"paths": map[string]interface{}{"config": s.Paths.Config, "data": s.Paths.Data, "uploads": s.Paths.Uploads, "skills": s.Paths.Skills, "skillsMount": s.Paths.SkillsMount},
		"env":   env, "llm": llm, "files": files, "interactive": interactive,
		"task": map[string]interface{}{"command": shellCommand(s.Task.Command)}, "setupScript": s.Setup, "resources": s.Resources,
		"toolchainCli": legacyRuntimeCLI[d.Name],
	}, nil
}

// legacyRuntimeCLI names the agent-runtime folder whose bin/ the chart puts
// on PATH for the built-ins whose CLI still ships in agent-runtime.
// TODO(#640): removed when Claude Code and Codex install from npm.
var legacyRuntimeCLI = map[string]string{"claude": "claude-cli", "codex": "codex-cli"}

func stringsToInterfaces(in []string) []interface{} {
	out := make([]interface{}, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}
