package instances

import (
	"regexp"
	"strconv"
	"strings"
)

// AgentImageChange describes a persistent OpenCode agent's image transition.
// Warning codes are stable API values; clients own the presentation text.
type AgentImageChange struct {
	From    string                   `json:"from"`
	To      string                   `json:"to"`
	Warning *AgentImageChangeWarning `json:"warning,omitempty"`
}

type AgentImageChangeWarning struct {
	Code        string `json:"code"`
	FromVersion string `json:"fromVersion,omitempty"`
	ToVersion   string `json:"toVersion,omitempty"`
}

var opencodeVersionPattern = regexp.MustCompile(`(?:^|[^0-9])v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:$|[^0-9])`)

// ComputeAgentImageChange returns a warning only for persistent OpenCode
// agents whose next render changes the image. Unknown tags and digests get a
// softer warning because their major version cannot be established.
func ComputeAgentImageChange(agentType AgentType, mode, from, to string) *AgentImageChange {
	if agentType != AgentOpenCode || firstNonEmpty(mode, "persistent") != "persistent" || from == "" || to == "" {
		return nil
	}
	change := &AgentImageChange{From: from, To: to}
	if from == to {
		return change
	}
	fromVersion, fromOK := imageVersion(from)
	toVersion, toOK := imageVersion(to)
	warning := &AgentImageChangeWarning{}
	if !fromOK || !toOK {
		warning.Code = "opencode-version-unknown"
	} else if fromVersion.major == 1 && toVersion.major == 2 {
		warning.Code = "opencode-v1-to-v2"
		warning.FromVersion = fromVersion.text
		warning.ToVersion = toVersion.text
	} else {
		return change
	}
	change.Warning = warning
	return change
}

type parsedOpenCodeVersion struct {
	major int
	text  string
}

func imageVersion(image string) (parsedOpenCodeVersion, bool) {
	if at := strings.LastIndex(image, "@"); at >= 0 {
		return parsedOpenCodeVersion{}, false
	}
	colon := strings.LastIndex(image, ":")
	if colon < 0 || colon < strings.LastIndex(image, "/") {
		return parsedOpenCodeVersion{}, false
	}
	tag := image[colon+1:]
	m := opencodeVersionPattern.FindStringSubmatch(tag)
	if len(m) != 4 {
		return parsedOpenCodeVersion{}, false
	}
	return parsedOpenCodeVersion{major: mustInt(m[1]), text: strings.TrimPrefix(tag, "v")}, true
}

func mustInt(value string) int { n, _ := strconv.Atoi(value); return n }
