package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"

	"github.com/vadimzharov/agenthive/internal/version"
)

func cmdTask(c *apiClient, args []string, asJSON bool) int {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprint(os.Stdout, "usage: ah task <id> -f FILE\nusage: ah task <id> --instructions I [--handoff H]\n\nStart a task on a persistent agent.\n")
			return 0
		}
	}
	fs := newFlagSetWithID("task")
	f := fs.String("f", "", "task JSON file (- for stdin)")
	instructions := fs.String("instructions", "", "task instructions (inline)")
	handoffFlag := fs.String("handoff", "", "handoff request text")
	id, err := fs.ParseWithID(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
	}
	if id == "" {
		return fail(fmt.Errorf("task requires an instance ID"), 2)
	}

	var body []byte
	var re error

	if *f != "" {
		body, re = readFile(*f)
	} else if *instructions != "" {
		req := map[string]any{
			"instructions": *instructions,
		}
		if *handoffFlag != "" {
			req["handoff"] = map[string]string{"request": *handoffFlag}
		}
		body, re = json.Marshal(req)
	} else {
		return fail(fmt.Errorf("task requires -f FILE or --instructions"), 2)
	}
	if re != nil {
		return fail(re, 2)
	}

	b, status, re := c.do(http.MethodPost, "/api/instances/"+id+"/tasks", body)
	if re != nil {
		return fail(re, 1)
	}
	if status < 200 || status >= 300 {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	if asJSON {
		printJSON(b)
		return 0
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		fmt.Printf("%v\n", first(m, "id"))
	} else {
		fmt.Println(string(b))
	}
	return 0
}

func cmdTasks(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("tasks")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah tasks <id>\n\nList tasks for a persistent agent.\n")
	}
	id, err := fs.ParseWithID(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
	}
	if id == "" {
		return fail(fmt.Errorf("tasks requires an instance ID; run 'ah tasks -h'"), 2)
	}

	b, status, err := c.do(http.MethodGet, "/api/instances/"+id+"/tasks", nil)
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
		// Check if this is a task-mode agent
		modeB, _, modeErr := c.do(http.MethodGet, "/api/instances/"+id, nil)
		if modeErr == nil {
			var m map[string]any
			if json.Unmarshal(modeB, &m) == nil {
				if mode, ok := nestedGet(m, "spec.mode").(string); ok && mode == "task" {
					fmt.Printf("%s is a task-mode agent: it has no task rounds; use 'ah handoff %s'\n", id, id)
					return 0
				}
			}
		}
		fmt.Println("ID  Status  Continuable")
		fmt.Println("(none)")
		return 0
	}
	printTable([]string{"ID", "Status", "Continuable"}, taskRows(items))
	return 0
}

func taskRows(items []any) [][]string {
	rows := make([][]string, 0, len(items))
	for _, v := range items {
		m, _ := v.(map[string]any)
		rows = append(rows, []string{
			fmt.Sprintf("%v", first(m, "id")),
			fmt.Sprintf("%v", first(m, "status")),
			fmt.Sprintf("%v", first(m, "continuable")),
		})
	}
	return rows
}

// runVersion handles the version command.
func runVersion(asJSON bool, urlFlag, keyFileFlag, caFlag string) int {
	_ = os.Stdin
	if asJSON {
		fmt.Printf("{\"clientVersion\":\"%s\"}\n", version.Version)
	} else {
		fmt.Printf("ah %s\n", version.Version)
	}
	cfg, err := resolveConfig(urlFlag, keyFileFlag, caFlag)
	if err != nil {
		return 0
	}
	c, err := newAPIClient(cfg)
	if err != nil {
		return 0
	}
	b, status, err := c.do(http.MethodGet, "/api/version", nil)
	if err != nil || status != http.StatusOK {
		return 0
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		sv := fmt.Sprintf("%v", first(m, "version"))
		if asJSON {
			fmt.Printf("{\"clientVersion\":\"%s\",\"serverVersion\":\"%s\"}\n", version.Version, sv)
		} else {
			fmt.Printf("server %s\n", sv)
			if sv != version.Version {
				fmt.Fprintf(os.Stderr, "warning: client version %s differs from server version %s\n", version.Version, sv)
			}
		}
	}
	return 0
}
