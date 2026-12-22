package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/vadimzharov/agenthive/internal/version"
)

type client struct {
	base, key string
	http      *http.Client
}

func newClient(url, key, ca string) (*client, error) {
	if url == "" {
		url = os.Getenv("AGENTHIVE_URL")
	}
	if key == "" {
		p := "/etc/agenthive/access/api-key"
		if b, e := os.ReadFile(p); e == nil {
			key = strings.TrimSpace(string(b))
		} else {
			key = os.Getenv("AGENTHIVE_API_KEY")
		}
	}
	if url == "" {
		return nil, errors.New("--url or AGENTHIVE_URL is required")
	}
	if key == "" {
		return nil, errors.New("API key is required")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if ca == "" {
		ca = os.Getenv("AGENTHIVE_CA_FILE")
	}
	if ca != "" {
		b, e := os.ReadFile(ca)
		if e != nil {
			return nil, fmt.Errorf("read CA file: %w", e)
		}
		pool, e := x509.SystemCertPool()
		if e != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(b) {
			return nil, errors.New("CA file contains no certificates")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	return &client{strings.TrimRight(url, "/"), key, &http.Client{Transport: tr}}, nil
}
func (c *client) do(method, path string, body []byte) ([]byte, int, error) {
	r, e := http.NewRequest(method, c.base+path, bytes.NewReader(body))
	if e != nil {
		return nil, 0, e
	}
	r.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, e := c.http.Do(r)
	if e != nil {
		return nil, 0, e
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	return b, resp.StatusCode, e
}
func out(b []byte, asJSON bool) {
	if asJSON {
		fmt.Println(string(b))
		return
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		fmt.Println(string(b))
		return
	}
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			fmt.Printf("%s: %v\n", k, scalar(v))
		}
	case []any:
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tPHASE")
		for _, v := range x {
			m, _ := v.(map[string]any)
			fmt.Fprintf(w, "%v\t%v\t%v\n", first(m, "id", "spec.id"), first(m, "name"), first(m, "phase", "status.phase"))
		}
		w.Flush()
	default:
		fmt.Println(string(b))
	}
}
func scalar(v any) any {
	if v == nil {
		return ""
	}
	if m, ok := v.(map[string]any); ok {
		b, _ := json.Marshal(m)
		return string(b)
	}
	return v
}
func first(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return ""
}
func main() { os.Exit(run(os.Args[1:])) }
func run(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" {
		fmt.Println("usage: ah [--url URL] [--key-file FILE] [--json] COMMAND [ARGS]")
		return 0
	}
	global := flag.NewFlagSet("ah", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	url := global.String("url", "", "AgentHive URL")
	kf := global.String("key-file", "", "API key file")
	js := global.Bool("json", false, "print full JSON")
	ca := global.String("ca-file", "", "CA bundle")
	_ = global.Parse(args)
	args = global.Args()
	if len(args) == 0 {
		return 2
	}
	cmd := args[0]
	args = args[1:]
	key := ""
	if *kf != "" {
		b, e := os.ReadFile(filepath.Clean(*kf))
		if e != nil {
			return fail(e, 2)
		}
		key = strings.TrimSpace(string(b))
	}
	c, e := newClient(*url, key, *ca)
	if cmd == "version" && e != nil {
		fmt.Println(version.Version)
		return 0
	}
	if e != nil {
		return fail(e, 2)
	}
	path, method := "", "GET"
	switch cmd {
	case "version":
		path = "/api/version"
	case "me":
		path = "/api/auth/me"
	case "limits":
		if id := os.Getenv("AGENTHIVE_INSTANCE_ID"); id != "" {
			path = "/api/instances/" + id
		} else {
			fmt.Println("limits are available inside an AgentHive child (AGENTHIVE_INSTANCE_ID is unset)")
			return 0
		}
	case "templates":
		path = "/api/templates"
	case "attachable":
		path = "/api/credentials?attachable=true"
	case "get", "wait", "handoff", "logs", "task", "tasks", "delete":
		if len(args) < 1 {
			return fail(fmt.Errorf("%s requires an instance ID", cmd), 2)
		}
		id := args[0]
		switch cmd {
		case "get", "wait":
			path = "/api/instances/" + id + "?wait=290"
		case "handoff":
			path = "/api/instances/" + id + "/handoff"
		case "logs":
			path = "/api/instances/" + id + "/logs"
		case "tasks":
			path = "/api/instances/" + id + "/tasks"
		case "task":
			path = "/api/instances/" + id + "/tasks"
			method = "POST"
		case "delete":
			path = "/api/instances/" + id + "?confirm=true"
			method = "DELETE"
		}
	}
	if path == "" {
		return fail(fmt.Errorf("unknown command: %s", cmd), 2)
	}
	b, status, e := c.do(method, path, nil)
	if e != nil {
		return fail(e, 1)
	}
	if status < 200 || status >= 300 {
		return fail(fmt.Errorf("%d %s: %s", status, http.StatusText(status), serverMessage(b)), 1)
	}
	out(b, *js)
	return 0
}
func serverMessage(b []byte) string {
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		if s, ok := m["error"].(string); ok {
			return s
		}
		if s, ok := m["message"].(string); ok {
			return s
		}
	}
	return strings.TrimSpace(string(b))
}
func fail(e error, code int) int { fmt.Fprintln(os.Stderr, "error:", e); return code }

var _ = time.Second
