package instances

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8syaml "sigs.k8s.io/yaml"
)

// definitionLookup resolves an agent type to its AgentDefinition spec through
// the Provisioner's definition cache (installed by SetDefinitionClient).
// Missing or invalid definitions, and code with no Provisioner (tests), fall
// back to the embedded built-in seeds -- the same rule as buildAgentValues.
var definitionLookup atomic.Pointer[func(AgentType) *v1alpha1.AgentDefinitionSpec]

var (
	seedSpecsOnce sync.Once
	seedSpecs     map[AgentType]*v1alpha1.AgentDefinitionSpec
)

var draftDefinitions = struct {
	sync.RWMutex
	items map[AgentType]*v1alpha1.AgentDefinition
}{items: map[AgentType]*v1alpha1.AgentDefinition{}}

func registerDraftDefinition(d *v1alpha1.AgentDefinition) (AgentType, func(), error) {
	copy := d.DeepCopy()
	apiMeta.SetStatusCondition(&copy.Status.Conditions, metav1.Condition{Type: "Valid", Status: metav1.ConditionTrue, Reason: "DraftValidation", Message: "render validation"})
	for {
		var token [12]byte
		if _, err := rand.Read(token[:]); err != nil {
			return "", nil, err
		}
		t := AgentType("dryrun-" + hex.EncodeToString(token[:]))
		draftDefinitions.Lock()
		if _, exists := draftDefinitions.items[t]; !exists {
			draftDefinitions.items[t] = copy
			draftDefinitions.Unlock()
			return t, func() { draftDefinitions.Lock(); delete(draftDefinitions.items, t); draftDefinitions.Unlock() }, nil
		}
		draftDefinitions.Unlock()
	}
}

func draftDefinition(t AgentType) *v1alpha1.AgentDefinition {
	draftDefinitions.RLock()
	defer draftDefinitions.RUnlock()
	if d := draftDefinitions.items[t]; d != nil {
		return d.DeepCopy()
	}
	return nil
}

func builtInSeedSpec(t AgentType) *v1alpha1.AgentDefinitionSpec {
	seedSpecsOnce.Do(func() {
		seedSpecs = map[AgentType]*v1alpha1.AgentDefinitionSpec{}
		for _, seed := range agentseeds.Seeds() {
			var d v1alpha1.AgentDefinition
			if err := k8syaml.Unmarshal([]byte(seed.YAML), &d); err == nil {
				spec := d.Spec
				seedSpecs[AgentType(seed.ID)] = &spec
			}
		}
	})
	return seedSpecs[t]
}

// agentSpecFor returns the definition spec for an agent type, or nil for an
// unknown type. An empty type is opencode (records from before agentType).
func agentSpecFor(t AgentType) *v1alpha1.AgentDefinitionSpec {
	if t == "" {
		t = AgentOpenCode
	}
	if d := draftDefinition(t); d != nil {
		return &d.Spec
	}
	if f := definitionLookup.Load(); f != nil {
		if spec := (*f)(t); spec != nil {
			return spec
		}
	}
	return builtInSeedSpec(t)
}

// isTerminalAgent reports whether the agent's main UI is its terminal (ttyd +
// tmux, e.g. Claude Code and Codex) rather than a web UI of its own
// (opencode). The terminal capability is built in and always on for these.
func isTerminalAgent(t AgentType) bool {
	spec := agentSpecFor(t)
	return spec == nil || spec.Interactive == nil || spec.Interactive.Web == nil
}

// agentHasOptionalTerminal reports whether a web agent can also run the
// optional ttyd terminal next to its web UI (opencode's opencodeTerminal).
func agentHasOptionalTerminal(t AgentType) bool {
	spec := agentSpecFor(t)
	return spec != nil && spec.Interactive != nil && spec.Interactive.Web != nil && spec.Interactive.Web.Terminal != nil
}

func installDefinitionLookup(p *Provisioner) {
	lookup := func(t AgentType) *v1alpha1.AgentDefinitionSpec {
		if d, ok := p.validAgentDefinition(context.Background(), t); ok {
			return &d.Spec
		}
		return nil
	}
	definitionLookup.Store(&lookup)
}

// agentDefinitionHash hashes the parts of an agent's definition that reach
// its pod (not its name, summary, icon or catalog fields), so editing what
// the Create dialog shows doesn't mark agents behind. "" for unknown types.
var chatOnlyAgentFiles = map[string]struct{}{
	"/home/pi/.pi/agent/extensions/agenthive-chat.ts":            {},
	"/etc/claude-code/managed-settings.d/50-agenthive-chat.json": {},
	"/etc/agenthive/chat/wake-check.sh":                          {},
}

func isChatOnlyAgentFile(filePath string) bool {
	_, ok := chatOnlyAgentFiles[filePath]
	return ok
}

func agentDefinitionHash(t AgentType) string {
	spec := agentSpecFor(t)
	if spec == nil {
		return ""
	}
	interactive := spec.Interactive
	if interactive != nil {
		withoutWake := *interactive
		withoutWake.Wake = nil
		interactive = &withoutWake
	}
	files := make([]v1alpha1.AgentFileSpec, 0, len(spec.Files))
	for _, file := range spec.Files {
		if isChatOnlyAgentFile(file.Path) {
			continue
		}
		files = append(files, file)
	}
	rendered := struct {
		Install     v1alpha1.AgentInstallSpec      `json:"install"`
		User        v1alpha1.AgentUserSpec         `json:"user"`
		Paths       v1alpha1.AgentPathsSpec        `json:"paths"`
		Env         []v1alpha1.AgentEnvSpec        `json:"env"`
		Files       []v1alpha1.AgentFileSpec       `json:"files"`
		LLM         *v1alpha1.AgentLLMSpec         `json:"llm"`
		Setup       string                         `json:"setup"`
		Interactive *v1alpha1.AgentInteractiveSpec `json:"interactive"`
		Task        *v1alpha1.AgentTaskSpec        `json:"task"`
		Adapter     string                         `json:"adapter"`
	}{spec.Install, spec.User, spec.Paths, spec.Env, files, spec.LLM, spec.Setup, interactive, spec.Task, spec.Adapter}
	data, err := json.Marshal(rendered)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
