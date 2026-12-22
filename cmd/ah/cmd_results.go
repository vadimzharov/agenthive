package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
)

func cmdHandoff(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("handoff")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah handoff <id> [--task TASKID]\n\nShow handoff state and body.\n")
	}
	taskID := fs.String("task", "", "task ID (for persistent agents)")
	id, err := fs.ParseWithID(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
	}
	if id == "" {
		return fail(fmt.Errorf("handoff requires an instance ID"), 2)
	}

	path := "/api/instances/" + id + "/handoff"
	if *taskID != "" {
		path = "/api/instances/" + id + "/tasks/" + *taskID + "/handoff"
	}

	b, status, err := c.do(http.MethodGet, path, nil)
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
	printHandoff(b)
	return 0
}

func printHandoff(b []byte) {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		fmt.Println(string(b))
		return
	}
	state := fmt.Sprintf("%v", first(m, "state"))
	outcome := fmt.Sprintf("%v", first(m, "outcome"))
	fmt.Printf("state: %s\n", state)
	if outcome != "" {
		fmt.Printf("outcome: %s\n", outcome)
	}
	if body, ok := m["body"].(string); ok && body != "" {
		fmt.Println()
		fmt.Println(body)
	}
}

func cmdLogs(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("logs")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah logs <id> [--task TASKID] [--tail N] [--raw]\n\nShow instance or task logs.\n")
	}
	taskID := fs.String("task", "", "task ID (for persistent agents)")
	tail := fs.Int("tail", 0, "number of lines from the end")
	raw := fs.Bool("raw", false, "include handoff markers")
	id, err := fs.ParseWithID(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
	}
	if id == "" {
		return fail(fmt.Errorf("logs requires an instance ID"), 2)
	}

	path := "/api/instances/" + id + "/logs"
	if *taskID != "" {
		path = "/api/instances/" + id + "/tasks/" + *taskID + "/logs"
	}
	if *tail > 0 {
		path += fmt.Sprintf("?tailLines=%d", *tail)
	}

	b, status, err := c.do(http.MethodGet, path, nil)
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
	out := filterHandoffMarkers(string(b), *raw)
	fmt.Print(out)
	return 0
}

func filterHandoffMarkers(text string, raw bool) string {
	if raw {
		return strings.TrimSpace(text) + "\n"
	}
	lines := strings.Split(text, "\n")
	var out []string
	dropped := 0
	inMarker := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "AGENTHIVE-HANDOFF-BEGIN") {
			inMarker = true
			dropped++
			continue
		}
		if inMarker {
			if strings.HasPrefix(trimmed, "AGENTHIVE-HANDOFF-END") {
				inMarker = false
			}
			dropped++
			continue
		}
		out = append(out, line)
	}
	if dropped > 0 {
		out = append(out, "")
		out = append(out, fmt.Sprintf("# %d handoff marker line(s) hidden; use 'ah handoff' or --raw to see them", dropped))
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
}
