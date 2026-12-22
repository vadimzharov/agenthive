package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func cmdHandoff(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("handoff")
	taskID := fs.String("task", "", "task ID (for persistent agents)")
	id, err := fs.ParseWithID(args)
	if err != nil {
		return 2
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
	taskID := fs.String("task", "", "task ID (for persistent agents)")
	tail := fs.Int("tail", 0, "number of lines from the end")
	id, err := fs.ParseWithID(args)
	if err != nil {
		return 2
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
	fmt.Print(strings.TrimSpace(string(b)))
	fmt.Println()
	return 0
}
