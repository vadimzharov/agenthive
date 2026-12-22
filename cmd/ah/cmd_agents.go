package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// parseWithID creates a FlagSet that accepts an ID as the first positional arg,
// even when it appears before flags.
func parseWithID(name string, args []string) (*flag.FlagSet, string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	// Find the first non-flag argument (the ID)
	id := ""
	idIdx := -1
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			id = a
			idIdx = i
			break
		}
	}

	// Build a new arg list with the ID removed so flags parse cleanly
	filtered := make([]string, 0, len(args))
	for i, a := range args {
		if i == idIdx {
			continue
		}
		filtered = append(filtered, a)
	}

	if err := fs.Parse(filtered); err != nil {
		return nil, "", err
	}
	return fs, id, nil
}

// flagSetWithID wraps a *flag.FlagSet and provides ParseWithID.
type flagSetWithID struct {
	*flag.FlagSet
}

func newFlagSetWithID(name string) *flagSetWithID {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &flagSetWithID{fs}
}

func (f *flagSetWithID) ParseWithID(args []string) (string, error) {
	// Check for -h / --help first
	for _, a := range args {
		if a == "-h" || a == "--help" {
			f.Usage()
			os.Exit(0)
		}
	}
	// Find the first non-flag argument (the ID)
	id := ""
	idIdx := -1
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			id = a
			idIdx = i
			break
		}
	}
	filtered := make([]string, 0, len(args))
	for i, a := range args {
		if i == idIdx {
			continue
		}
		filtered = append(filtered, a)
	}
	if err := f.FlagSet.Parse(filtered); err != nil {
		return "", err
	}
	return id, nil
}

func cmdGet(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("get")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah get <id>\n\nShow instance summary.\n")
	}
	id, err := fs.ParseWithID(args)
	if err != nil {
		return 2
	}
	if id == "" {
		return fail(fmt.Errorf("get requires an instance ID; run 'ah get -h'"), 2)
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
	printInstance(b)
	return 0
}

func printInstance(b []byte) {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		fmt.Println(string(b))
		return
	}
	fmt.Printf("id: %v\n", first(m, "spec.id"))
	fmt.Printf("name: %v\n", first(m, "spec.name"))
	fmt.Printf("phase: %v\n", first(m, "phase"))
	fmt.Printf("owner: %v\n", first(m, "spec.owner"))
	fmt.Printf("agentType: %v\n", first(m, "spec.agentType"))
	fmt.Printf("mode: %v\n", first(m, "spec.mode"))
	if v := first(m, "taskStatus"); v != "" {
		fmt.Printf("taskStatus: %v\n", v)
	}
	if v := first(m, "taskHandoff"); v != nil {
		fmt.Printf("handoff: %v\n", scalar(v))
	}
	if v := first(m, "taskStartedAt"); v != "" {
		fmt.Printf("taskStartedAt: %v\n", v)
	}
	if v := first(m, "taskCompletedAt"); v != "" {
		fmt.Printf("taskCompletedAt: %v\n", v)
	}
	if v := first(m, "childCount"); v != "" {
		fmt.Printf("children: %v\n", v)
	}
	if v := first(m, "url"); v != "" {
		fmt.Printf("url: %v\n", v)
	}
}

func cmdCreate(c *apiClient, args []string, asJSON bool) int {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprint(os.Stdout, "usage: ah create -f FILE [--check]\nusage: ah create --template ID --param k=v ...\n\nCreate an instance.\n")
			return 0
		}
	}
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := fs.String("f", "", "agent JSON file (- for stdin)")
	checkOnly := fs.Bool("check", false, "only validate, don't create")
	templateID := fs.String("template", "", "template ID")
	paramList := []string{}
	fs.Func("param", "template parameter (key=value)", func(s string) error {
		paramList = append(paramList, s)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var body []byte
	var err error

	if *templateID != "" {
		body, err = buildTemplateBody(*templateID, paramList)
	} else if *f != "" {
		body, err = readFile(*f)
	} else {
		return fail(fmt.Errorf("create requires -f FILE or --template ID"), 2)
	}
	if err != nil {
		return fail(err, 2)
	}

	if *checkOnly {
		return doCreateCheck(c, body, asJSON)
	}
	return doCreate(c, body, asJSON)
}

func buildTemplateBody(templateID string, params []string) ([]byte, error) {
	req := map[string]any{
		"templateId": templateID,
	}
	if len(params) > 0 {
		p := make(map[string]any)
		creds := make(map[string]string)
		for _, pv := range params {
			idx := strings.Index(pv, "=")
			if idx < 0 {
				return nil, fmt.Errorf("invalid param: %s (expected key=value)", pv)
			}
			k, v := pv[:idx], pv[idx+1:]
			if strings.HasPrefix(k, "credentials.") {
				creds[k[len("credentials."):]] = v
			} else {
				p[k] = v
			}
		}
		if len(creds) > 0 {
			p["credentials"] = creds
		}
		req["parameters"] = p
	}
	return json.Marshal(req)
}

func readFile(name string) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(name)
}

func doCreateCheck(c *apiClient, body []byte, asJSON bool) int {
	b, status, err := c.do(http.MethodPost, "/api/instances/check", body)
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
		if warnings, ok := m["warnings"].([]any); ok && len(warnings) > 0 {
			fmt.Println("Warnings:")
			for _, w := range warnings {
				fmt.Printf("  - %v\n", w)
			}
		} else {
			fmt.Println("Validation passed")
		}
	} else {
		fmt.Println(string(b))
	}
	return 0
}

func doCreate(c *apiClient, body []byte, asJSON bool) int {
	b, status, err := c.do(http.MethodPost, "/api/instances", body)
	if err != nil {
		return fail(err, 1)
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
		fmt.Printf("%v\n", first(m, "spec.id"))
	} else {
		fmt.Println(string(b))
	}
	return 0
}

func cmdWait(c *apiClient, args []string, asJSON bool) int {
	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Fprint(os.Stdout, "usage: ah wait <id>... [--task TASKID] [--timeout DURATION]\n\nWait for instances to finish.\n")
			return 0
		}
	}
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	taskID := fs.String("task", "", "task ID (for persistent agents)")
	timeout := fs.Duration("timeout", 1*time.Hour, "maximum wait time")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ids := fs.Args()
	if len(ids) == 0 {
		return fail(fmt.Errorf("wait requires at least one instance ID"), 2)
	}

	maxConcurrent := 5
	done := make(chan waitResult, len(ids))
	sem := make(chan struct{}, maxConcurrent)
	timeoutCh := time.After(*timeout)

	for _, id := range ids {
		go func(id string) {
			sem <- struct{}{}
			defer func() { <-sem }()
			result := waitOne(c, id, *taskID)
			if asJSON {
				printJSON(result.body)
			} else {
				printWaitRow(result)
			}
			done <- result
		}(id)
	}

	for range ids {
		select {
		case r := <-done:
			_ = r
		case <-timeoutCh:
			fmt.Fprintln(os.Stderr, "error: wait timeout reached")
			return 1
		}
	}
	return 0
}

type waitResult struct {
	id      string
	phase   string
	status  string
	handoff string
	took    time.Duration
	body    []byte
}

func waitOne(c *apiClient, id, taskID string) waitResult {
	start := time.Now()
	path := "/api/instances/" + id
	if taskID != "" {
		path = "/api/instances/" + id + "/tasks/" + taskID
	}
	for {
		b, status, err := c.do(http.MethodGet, path+"?wait=290", nil)
		if err != nil {
			return waitResult{id: id, phase: "error", body: b}
		}
		if status == http.StatusTooManyRequests {
			time.Sleep(2 * time.Second)
			continue
		}
		if status != http.StatusOK {
			return waitResult{id: id, phase: "error", body: b}
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		phase := fmt.Sprintf("%v", first(m, "phase"))
		tStatus := fmt.Sprintf("%v", first(m, "status", "taskStatus"))

		if isTerminal(phase) || isTerminal(tStatus) {
			handoff := "no"
			if v := first(m, "taskHandoff"); v != nil {
				if hm, ok := v.(map[string]any); ok {
					if st, _ := hm["state"].(string); st == "submitted" {
						handoff = "yes"
					}
				}
			}
			return waitResult{
				id:      id,
				phase:   phase,
				status:  tStatus,
				handoff: handoff,
				took:    time.Since(start).Round(time.Minute),
				body:    b,
			}
		}
	}
}

func isTerminal(s string) bool {
	switch s {
	case "Succeeded", "Failed", "Cancelled", "Deleting":
		return true
	}
	return false
}

func printWaitRow(r waitResult) {
	phase := r.phase
	if r.status != "" && r.status != r.phase {
		phase = r.phase + "/" + r.status
	}
	fmt.Printf("%s\t%s\t%s\t%s\n", r.id, phase, r.handoff, r.took)
}

func cmdDelete(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("delete")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah delete <id>\n\nDelete an instance.\n")
	}
	id, err := fs.ParseWithID(args)
	if err != nil {
		return 2
	}
	if id == "" {
		return fail(fmt.Errorf("delete requires an instance ID"), 2)
	}
	b, status, err := c.do(http.MethodDelete, "/api/instances/"+id+"?confirm=true", nil)
	if err != nil {
		return fail(err, 1)
	}
	if status < 200 || status >= 300 {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	fmt.Printf("%s\n", id)
	return 0
}
