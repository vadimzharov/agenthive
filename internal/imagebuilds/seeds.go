package imagebuilds

import (
	_ "embed"
)

const (
	ExtendDefaultToolboxSeed = "extend-default-toolbox"
	FullAgentToolsSeed       = "full-agent-tools"
)

//go:embed seed_extend_toolbox.Dockerfile
var extendDefaultToolboxDockerfile string

//go:embed seed_full_agent_tools.Dockerfile
var fullAgentToolsDockerfile string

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
