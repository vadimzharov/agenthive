package imagebuilds

import (
	_ "embed"
)

const (
	ExtendDefaultToolboxSeed = "extend-default-toolbox"
	FullAgentToolsSeed       = "full-agent-tools"
	ClaudeCodeAgentSeed      = "claude-code-agent"
	CodexAgentSeed           = "codex-agent"
	PiAgentSeed              = "pi-agent"
)

//go:embed seed_extend_toolbox.Dockerfile
var extendDefaultToolboxDockerfile string

//go:embed seed_full_agent_tools.Dockerfile
var fullAgentToolsDockerfile string

//go:embed seed_agent_recipe.Dockerfile
var agentRecipeDockerfile string

func Seeds() []Recipe {
	return []Recipe{
		{
			Name:        ExtendDefaultToolboxSeed,
			Description: "Add tools to the built-in toolbox. Pick Developer, Minimal or Kubernetes as the base toolbox. Toolbox files are copied into agent pods rather than run as an image: install Alpine packages under /opt/agent-tools-root with the matching musl ABI, and place static binaries in /opt/agent-tools/bin.",
			Repository:  "agent-tools-extended",
			Dockerfile:  extendDefaultToolboxDockerfile,
			BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin},
		},
		{
			Name:        FullAgentToolsSeed,
			Description: "Rebuild the complete agent-tools image from its Dockerfile.",
			Repository:  "agent-tools",
			Dockerfile:  fullAgentToolsDockerfile,
			BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin},
		},
		{
			Name:         ClaudeCodeAgentSeed,
			Description:  "Claude Code agent image. Build args are taken from the Claude Code AgentDefinition at build time (package, version, integrity, base image).",
			Repository:   "claude-code",
			Dockerfile:   agentRecipeDockerfile,
			DefinitionID: "claude",
		},
		{
			Name:         CodexAgentSeed,
			Description:  "Codex CLI agent image. Build args are taken from the Codex CLI AgentDefinition at build time (package, version, integrity, base image).",
			Repository:   "codex-cli",
			Dockerfile:   agentRecipeDockerfile,
			DefinitionID: "codex",
		},
		{
			Name:         PiAgentSeed,
			Description:  "pi agent image. Build args are taken from the pi AgentDefinition at build time (package, version, integrity, base image).",
			Repository:   "pi-agent",
			Dockerfile:   agentRecipeDockerfile,
			DefinitionID: "pi",
		},
	}
}

func SeedByName(name string) (Recipe, bool) {
	for _, seed := range Seeds() {
		if seed.Name == name {
			return seed, true
		}
	}
	return Recipe{}, false
}
