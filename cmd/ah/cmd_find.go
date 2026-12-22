package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

func cmdMe(c *apiClient, asJSON bool) int {
	b, status, err := c.do(http.MethodGet, "/api/auth/me", nil)
	if err != nil {
		return fail(err, 1)
	}
	if status != http.StatusOK {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	if asJSON {
		printJSON(b)
		return 0
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		fmt.Printf("subject: %v\n", first(m, "subject"))
		fmt.Printf("role: %v\n", first(m, "role"))
		fmt.Printf("auth: %v\n", first(m, "mode"))
		if via := first(m, "via"); via != "" {
			fmt.Printf("via: %v\n", via)
		}
	} else {
		fmt.Println(string(b))
	}
	return 0
}

func cmdLimits(c *apiClient, asJSON bool) int {
	id := os.Getenv("AGENTHIVE_INSTANCE_ID")
	if id == "" {
		return ownerQuota(c, asJSON)
	}
	b, status, err := c.do(http.MethodGet, "/api/instances/"+id, nil)
	if err != nil {
		return fail(err, 1)
	}
	if status != http.StatusOK {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	if asJSON {
		printJSON(b)
		return 0
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		fmt.Println(string(b))
		return 0
	}
	maxChildren := "<not set>"
	if v := first(m, "effectiveMaxChildren"); v != "" {
		maxChildren = fmt.Sprintf("%v", v)
	}
	childCount := first(m, "childCount")
	fmt.Printf("maxChildren: %s\n", maxChildren)
	fmt.Printf("children: %v\n", childCount)
	return 0
}

func cmdAttachable(c *apiClient, args []string, asJSON bool) int {
	// Determine which kinds to fetch
	kinds := []string{}
	if len(args) > 0 {
		kinds = args
	} else {
		kinds = []string{"credentials", "repositories", "saved-configs", "custom-skills", "llm-endpoints", "capabilities", "toolbox-images"}
	}

	for _, kind := range kinds {
		path := attachablePath(kind)
		if path == "" {
			continue
		}
		b, status, err := c.do(http.MethodGet, path, nil)
		if err != nil {
			return fail(fmt.Errorf("%s: %v", kind, err), 1)
		}
		if status != http.StatusOK {
			return fail(fmt.Errorf("%s: %d %s: %s", kind, status, http.StatusText(status), serverMessage(b)), 1)
		}
		if asJSON {
			printJSON(b)
			continue
		}
		printAttachable(kind, b)
	}
	return 0
}

func kindLabel(kind string) string {
	switch kind {
	case "credentials":
		return "Credentials"
	case "repositories":
		return "Repositories"
	case "saved-configs":
		return "Saved configs"
	case "custom-skills":
		return "Custom skills"
	case "llm-endpoints":
		return "LLM endpoints"
	case "capabilities":
		return "Capabilities"
	case "toolbox-images":
		return "Toolbox images"
	default:
		return kind
	}
}

func attachablePath(kind string) string {
	switch kind {
	case "credentials":
		return "/api/credentials?attachable=true"
	case "repositories":
		return "/api/repositories"
	case "saved-configs":
		return "/api/saved-configs"
	case "custom-skills":
		return "/api/custom-skills"
	case "llm-endpoints":
		return "/api/settings/llm-endpoints"
	case "capabilities":
		return "/api/capabilities"
	case "toolbox-images":
		return "/api/settings/harness-tool-images"
	default:
		return ""
	}
}

func printAttachable(kind string, b []byte) {
	var items []any
	if json.Unmarshal(b, &items) != nil {
		fmt.Println(string(b))
		return
	}
	if len(items) == 0 {
		fmt.Printf("%s: (none)\n", kindLabel(kind))
		return
	}

	switch kind {
	case "credentials":
		fmt.Printf("Credentials (%d):\n", len(items))
		printTable([]string{"ID", "Name", "Kind", "Keys", "Description"}, attachableCredRows(items))
	case "repositories":
		fmt.Printf("Repositories (%d):\n", len(items))
		printTable([]string{"ID", "Name", "URL"}, attachableRepoRows(items))
	case "saved-configs":
		fmt.Printf("Saved configs (%d):\n", len(items))
		printTable([]string{"ID", "Name", "AgentType"}, attachableConfigRows(items))
	case "custom-skills":
		fmt.Printf("Custom skills (%d):\n", len(items))
		printTable([]string{"Name", "Description"}, attachableSkillRows(items))
	case "llm-endpoints":
		fmt.Printf("LLM endpoints (%d):\n", len(items))
		printTable([]string{"Name", "BaseURL", "Models"}, attachableLLMRows(items))
	case "capabilities":
		var filtered []any
		for _, v := range items {
			m, _ := v.(map[string]any)
			if avail, ok := m["available"]; !ok || avail != false {
				filtered = append(filtered, v)
			}
		}
		fmt.Printf("Capabilities (%d):\n", len(filtered))
		printTable([]string{"ID", "Tools", "Keys", "Summary"}, attachableCapRows(filtered))
	case "toolbox-images":
		fmt.Printf("Toolbox images (%d):\n", len(items))
		printTable([]string{"Name", "Default", "Tools"}, attachableToolboxRows(items))
	default:
		fmt.Println(string(b))
	}
}

func attachableCredRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "id")),
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "kind")),
			credentialKeys(m),
			oneLine(fmt.Sprintf("%v", first(m, "description"))),
		})
	}
	return rows
}

func attachableRepoRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "id")),
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "url")),
		})
	}
	return rows
}

func attachableConfigRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "id")),
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "agentType")),
		})
	}
	return rows
}

func attachableSkillRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "description")),
		})
	}
	return rows
}

func attachableLLMRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		models := ""
		if ms, ok := m["models"].([]any); ok {
			parts := make([]string, 0, len(ms))
			for _, s := range ms {
				parts = append(parts, fmt.Sprintf("%v", s))
			}
			models = strings.Join(parts, ",")
		}
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "baseUrl")),
			models,
		})
	}
	return rows
}

func attachableCapRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "id")),
			joinList(first(m, "requires.tools")),
			joinList(first(m, "requires.envCredentialKeys")),
			oneLine(fmt.Sprintf("%v", first(m, "summary"))),
		})
	}
	return rows
}

func attachableToolboxRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		tools := ""
		if ts, ok := m["tools"].([]any); ok {
			parts := make([]string, 0, len(ts))
			for _, t := range ts {
				parts = append(parts, fmt.Sprintf("%v", t))
			}
			tools = strings.Join(parts, ",")
		}
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "isDefault") == true),
			tools,
		})
	}
	return rows
}

func cmdTemplates(c *apiClient, asJSON bool) int {
	b, status, err := c.do(http.MethodGet, "/api/templates", nil)
	if err != nil {
		return fail(err, 1)
	}
	if status != http.StatusOK {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	if asJSON {
		printJSON(b)
		return 0
	}
	var items []any
	if json.Unmarshal(b, &items) != nil {
		fmt.Println(string(b))
		return 0
	}
	if len(items) == 0 {
		fmt.Println("ID  Name  BuiltIn  Description")
		fmt.Println("(none)")
		return 0
	}
	printTable([]string{"ID", "Name", "BuiltIn", "Description"}, templateRows(items))
	return 0
}

func templateRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "id")),
			fmt.Sprintf("%v", first(m, "name")),
			fmt.Sprintf("%v", first(m, "builtIn")),
			fmt.Sprintf("%v", first(m, "description")),
		})
	}
	return rows
}

// credentialKeys is what a credential provides, for choosing one: its env
// keys, its file credential's env var, or its registry host.
func credentialKeys(m map[string]any) string {
	if keys := joinList(first(m, "envKeys")); keys != "" {
		return keys
	}
	if v, ok := first(m, "envVar").(string); ok && v != "" {
		return v
	}
	if v, ok := first(m, "registryServer").(string); ok && v != "" {
		return v
	}
	return "-"
}

// joinList joins a JSON array of strings with commas ("" for anything else).
func joinList(v any) string {
	items, ok := v.([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, fmt.Sprintf("%v", item))
	}
	return strings.Join(parts, ",")
}

// oneLine keeps a table cell on one line and short.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > 100 {
		s = string([]rune(s)[:99]) + "…"
	}
	return s
}

// ownerQuota prints the owner's agent quota (GET /api/quota): what `ah limits`
// shows with a personal key, outside an agent pod.
func ownerQuota(c *apiClient, asJSON bool) int {
	b, status, err := c.do(http.MethodGet, "/api/quota", nil)
	if err != nil {
		return fail(err, 1)
	}
	if status != http.StatusOK {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	if asJSON {
		printJSON(b)
		return 0
	}
	var q struct {
		Limit *int `json:"limit"`
		Used  int  `json:"used"`
	}
	if json.Unmarshal(b, &q) != nil {
		fmt.Println(string(b))
		return 0
	}
	limit := "unlimited"
	if q.Limit != nil {
		limit = fmt.Sprintf("%d", *q.Limit)
	}
	fmt.Printf("agents: %d\nagentLimit: %s\n", q.Used, limit)
	return 0
}
