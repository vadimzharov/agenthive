package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
)

// parseWithID creates a FlagSet that accepts an ID as the first positional arg,
// even when it appears before flags.
func parseWithID(name string, args []string) (*flag.FlagSet, string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := &flagSetWithID{fs}
	id, err := f.ParseWithID(args)
	return fs, id, err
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
	positional, err := parseInterspersed(f.FlagSet, args)
	if err != nil || len(positional) == 0 {
		return "", err
	}
	return positional[0], nil
}

func cmdGet(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("get")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah get <id>\n\nShow instance summary.\n")
	}
	id, err := fs.ParseWithID(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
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
			fmt.Fprint(os.Stdout, "usage: ah create -f FILE [--check]\nusage: ah create --template ID [--name NAME] --param k=v ...\n\nCreate an instance.\n")
			return 0
		}
	}
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	f := fs.String("f", "", "agent JSON file (- for stdin)")
	checkOnly := fs.Bool("check", false, "only validate, don't create")
	templateID := fs.String("template", "", "template ID")
	name := fs.String("name", "", "agent name (with --template)")
	paramList := []string{}
	fs.Func("param", "template parameter (key=value)", func(s string) error {
		paramList = append(paramList, s)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
	}

	var body []byte
	var err error

	if *templateID != "" {
		body, err = buildTemplateBody(*templateID, *name, paramList)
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

func buildTemplateBody(templateID, name string, params []string) ([]byte, error) {
	req := map[string]any{
		"templateId": templateID,
	}
	if name != "" {
		req["name"] = name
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
			fmt.Fprint(os.Stdout, "usage: ah wait [--running] <id>|<id>/<task>... [--task TASKID] [--poll SECONDS] [--timeout DURATION]\n\nWait until every agent has finished, or use --running to wait until persistent agents start.\n\nFlags:\n  --running        wait for each persistent agent to reach Running\n  --task TASKID    wait for a task on each given agent\n  --poll SECONDS   server long-poll duration (1-300; default 290)\n  --timeout DURATION maximum total wait (default 1h)\n")
			return 0
		}
	}
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	taskID := fs.String("task", "", "task ID (for persistent agents)")
	running := fs.Bool("running", false, "wait until every persistent agent is Running")
	timeout := fs.Duration("timeout", 1*time.Hour, "maximum wait time")
	poll := fs.Int("poll", 290, "seconds the server holds each request (1-300; 55 behind a proxy with a 60s timeout)")
	ids, err := parseInterspersed(fs, args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah wait -h'", err), 2)
	}
	if *poll < 1 || *poll > 300 {
		return fail(fmt.Errorf("--poll must be 1-300 seconds; run 'ah wait -h'"), 2)
	}
	if len(ids) == 0 {
		return fail(fmt.Errorf("wait requires at least one instance ID; run 'ah wait -h'"), 2)
	}
	if *running && *taskID != "" {
		return fail(fmt.Errorf("--running cannot be used with --task; run 'ah wait -h'"), 2)
	}
	if *running {
		for _, id := range ids {
			if strings.Contains(id, "/") {
				return fail(fmt.Errorf("--running accepts instance IDs, not <id>/<task>: %q; run 'ah wait -h'", id), 2)
			}
		}
	}

	maxConcurrent := 5
	done := make(chan waitResult, len(ids))
	sem := make(chan struct{}, maxConcurrent)
	timeoutCh := time.After(*timeout)

	// Print header for table output
	var tw *tabWriterFlush
	if !asJSON {
		tw = newTabWriterFlush(os.Stdout)
		tw.writeRow([]string{"ID", "STATUS", "HANDOFF", "TOOK"})
	}

	for _, id := range ids {
		go func(id string) {
			sem <- struct{}{}
			defer func() { <-sem }()
			result := waitOneMode(c, id, *taskID, *poll, *running, waitRunningInterval)
			if asJSON {
				b, _ := json.Marshal(result)
				fmt.Fprintln(os.Stdout, string(b))
			} else {
				if result.Notice != "" {
					fmt.Fprintf(os.Stderr, "%s: %s\n", result.ID, result.Notice)
				}
				if result.Phase == "error" {
					fmt.Fprintf(os.Stderr, "error: %s: %s\n", result.ID, result.Status)
				}
				tw.writeRow([]string{
					result.ID,
					result.Phase,
					result.Handoff,
					formatDuration(result.Took),
				})
			}
			done <- result
		}(id)
	}

	anyError := false
	for range ids {
		select {
		case r := <-done:
			if r.Phase == "error" {
				anyError = true
				if *running {
					if !asJSON {
						tw.flush()
					}
					return 1
				}
			}
		case <-timeoutCh:
			fmt.Fprintln(os.Stderr, "error: wait timeout reached")
			return 1
		}
	}

	if !asJSON {
		tw.flush()
	}

	if anyError {
		return 1
	}
	return 0
}

// tabWriterFlush wraps tabwriter to allow flushing after each row,
// with trailing spaces trimmed.
type tabWriterFlush struct {
	mu  sync.Mutex
	buf *bytes.Buffer
	w   *tabwriter.Writer
	out io.Writer
}

func newTabWriterFlush(out io.Writer) *tabWriterFlush {
	b := &bytes.Buffer{}
	return &tabWriterFlush{
		buf: b,
		w:   tabwriter.NewWriter(b, 0, 4, 2, ' ', 0),
		out: out,
	}
}

func (t *tabWriterFlush) writeRow(cells []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Always write exactly 4 cells to keep tabwriter happy
	for i := 0; i < 4; i++ {
		if i > 0 {
			fmt.Fprint(t.w, "\t")
		}
		if i < len(cells) {
			fmt.Fprint(t.w, cells[i])
		}
	}
	fmt.Fprintln(t.w)
	t.w.Flush()
	// Drain the buffer, trim trailing spaces from each line, write to output
	data := t.buf.Bytes()
	t.buf.Reset()
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		fmt.Fprintln(t.out, strings.TrimRight(s.Text(), " "))
	}
}

func (t *tabWriterFlush) flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.buf.Len() == 0 {
		return
	}
	t.w.Flush()
	data := t.buf.Bytes()
	t.buf.Reset()
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		fmt.Fprintln(t.out, strings.TrimRight(s.Text(), " "))
	}
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return "0s"
	}
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	secs := int(d.Seconds()) % 60

	switch {
	case hours > 0:
		if minutes == 0 {
			return fmt.Sprintf("%dh%ds", hours, secs)
		}
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case minutes > 0:
		if secs == 0 {
			return fmt.Sprintf("%dm", minutes)
		}
		return fmt.Sprintf("%dm%ds", minutes, secs)
	default:
		return fmt.Sprintf("%ds", secs)
	}
}

type waitResult struct {
	ID      string        `json:"id"`
	Phase   string        `json:"phase"`
	Status  string        `json:"status,omitempty"`
	Handoff string        `json:"handoff"`
	Notice  string        `json:"notice,omitempty"`
	Took    time.Duration `json:"took"`
	body    []byte
}

var waitRunningInterval = 5 * time.Second

// proxyPoll is the long-poll length used after a proxy cut a longer one
// (502/504): below the common 60s ingress read timeout.
const proxyPoll = 55

func waitOne(c *apiClient, id, taskID string, poll int) waitResult {
	return waitOneMode(c, id, taskID, poll, false, 5*time.Second)
}

func waitOneMode(c *apiClient, id, taskID string, poll int, running bool, interval time.Duration) waitResult {
	start := time.Now()
	label := id // what the row shows: the argument as given
	// ID/TASK waits on that task round of a persistent agent, so one
	// `ah wait` can cover task-mode agents and persistent rounds together.
	if agent, task, ok := strings.Cut(id, "/"); ok && taskID == "" {
		id, taskID = agent, task
	}
	path := "/api/instances/" + id
	if taskID != "" {
		path = "/api/instances/" + id + "/tasks/" + taskID
	}
	checkedMode := false
	for {
		requestPath := fmt.Sprintf("%s?wait=%d", path, poll)
		if running || (taskID == "" && !checkedMode) {
			requestPath = path
		}
		b, status, err := c.do(http.MethodGet, requestPath, nil)
		if err != nil {
			return waitResult{ID: label, Phase: "error", Handoff: "-", Status: err.Error(), body: b}
		}
		if status == http.StatusTooManyRequests {
			time.Sleep(interval)
			continue
		}
		// A proxy in front of AgentHive cut the long poll: retry with
		// shorter ones instead of failing.
		if (status == http.StatusBadGateway || status == http.StatusGatewayTimeout) && poll > proxyPoll {
			poll = proxyPoll
			continue
		}
		if running && (status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout) {
			time.Sleep(interval)
			continue
		}
		if status != http.StatusOK {
			return waitResult{ID: label, Phase: "error", Handoff: "-", Status: fmt.Sprintf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), body: b}
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		phase := fmt.Sprintf("%v", first(m, "phase"))
		tStatus := fmt.Sprintf("%v", first(m, "status", "taskStatus"))
		if !running && taskID == "" && !checkedMode {
			checkedMode = true
			mode := fmt.Sprintf("%v", first(m, "spec.mode"))
			if mode == "persistent" {
				return waitResult{ID: label, Phase: "error", Handoff: "-", Status: fmt.Sprintf("persistent agent has no task; use 'ah wait --running %s' or 'ah wait %s/<task>'", id, id), Took: time.Since(start), body: b}
			}
		}
		if running {
			if phase == "Running" {
				message, _ := first(m, "message").(string)
				return waitResult{ID: label, Phase: phase, Handoff: "-", Status: strings.TrimSpace(message), Took: time.Since(start), body: b}
			}
			if isStartFailure(phase) {
				reason := ""
				for _, key := range []string{"message", "error", "statusMessage"} {
					if value, ok := first(m, key).(string); ok && strings.TrimSpace(value) != "" {
						reason = strings.TrimSpace(value)
						break
					}
				}
				statusText := phase
				if reason != "" {
					statusText += ": " + reason
				}
				return waitResult{ID: label, Phase: "error", Handoff: "-", Status: statusText, Took: time.Since(start), body: b}
			}
			time.Sleep(interval)
			continue
		}

		if isTerminal(phase) || isTerminal(tStatus) {
			if phase == "" || phase == "<nil>" {
				// A task round's record (GET .../tasks/{taskId}) has
				// status and handoff, not phase and taskHandoff.
				phase = tStatus
			}
			handoff := "no"
			handoffState := ""
			if v := first(m, "taskHandoff", "handoff"); v != nil {
				if hm, ok := v.(map[string]any); ok {
					if st, _ := hm["state"].(string); st == "submitted" {
						handoff = "yes"
					}
					handoffState, _ = hm["state"].(string)
				}
			}
			notice := ""
			if auto, ok := first(m, "autoContinue").(map[string]any); ok {
				if stopReason, _ := auto["stopReason"].(string); stopReason != "" {
					notice = fmt.Sprintf("auto-continue stopped after %v rounds: %s", auto["round"], stopReason)
				}
			}
			if phase == "Succeeded" && (handoffState == "missing" || handoffState == "") {
				if notice != "" {
					notice += "; "
				}
				notice += "task succeeded without a handoff; the work may be unfinished. Use continueTask or autoContinue to continue it."
			}
			return waitResult{
				ID:      label,
				Phase:   phase,
				Status:  tStatus,
				Handoff: handoff,
				Notice:  notice,
				Took:    time.Since(start),
				body:    b,
			}
		}
	}
}

func isStartFailure(phase string) bool {
	switch phase {
	case "Failed", "Stopped", "Deleting", "NotDeployed":
		return true
	}
	return false
}

func isTerminal(s string) bool {
	switch s {
	case "Succeeded", "Failed", "Cancelled", "Deleting":
		return true
	}
	return false
}

func cmdDelete(c *apiClient, args []string, asJSON bool) int {
	fs := newFlagSetWithID("delete")
	fs.Usage = func() {
		fmt.Fprint(os.Stdout, "usage: ah delete <id>\n\nDelete an instance.\n")
	}
	id, err := fs.ParseWithID(args)
	if err != nil {
		return fail(fmt.Errorf("%v; run 'ah %s -h'", err, fs.Name()), 2)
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
