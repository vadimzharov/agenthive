// Package webhooks contains the side-effect-free parts of webhook handling.
package webhooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Filter is a condition on a request header or a JSON body path. Exactly one
// selector is expected; this is also enforced by the AgentWebhook CRD.
type Filter struct {
	Header string   `json:"header,omitempty"`
	Path   string   `json:"path,omitempty"`
	In     []string `json:"in,omitempty"`
	NotIn  []string `json:"notIn,omitempty"`
}

// FilterOutcome reports whether a filter matched without retaining payloads.
type FilterOutcome struct {
	Index   int    `json:"index"`
	Matched bool   `json:"matched"`
	Reason  string `json:"reason,omitempty"`
	Value   string `json:"value,omitempty"`
}

// EvaluateFilters applies every filter (logical AND). The header map is
// expected to contain canonical HTTP header names.
func EvaluateFilters(filters []Filter, headers map[string][]string, body []byte) ([]FilterOutcome, bool, error) {
	var root any
	if len(body) != 0 {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return nil, false, fmt.Errorf("invalid JSON body: %w", err)
		}
		if _, ok := root.(map[string]any); !ok {
			return nil, false, fmt.Errorf("body must be a JSON object")
		}
	}
	out := make([]FilterOutcome, 0, len(filters))
	all := true
	for i, f := range filters {
		var values []string
		if f.Header != "" && f.Path == "" {
			values = headers[httpCanonical(f.Header)]
		} else if f.Path != "" && f.Header == "" {
			v, found, wildcard, err := selectPath(root, f.Path)
			if err != nil {
				return nil, false, err
			}
			if found {
				values = scalarValues(v, wildcard)
			}
		} else {
			return nil, false, fmt.Errorf("filter %d requires exactly one of header or path", i)
		}
		matched, value := matchValues(values, f)
		reason := "matched"
		if !matched {
			reason = "value did not match"
			if len(values) == 0 {
				reason = "value missing"
			}
		}
		out = append(out, FilterOutcome{Index: i, Matched: matched, Reason: reason, Value: truncate(value, 100)})
		all = all && matched
	}
	return out, all, nil
}

func httpCanonical(s string) string {
	parts := strings.Split(strings.ToLower(s), "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "-")
}

func matchValues(values []string, f Filter) (bool, string) {
	if len(values) == 0 {
		return false, ""
	}
	for _, v := range values {
		if len(f.In) > 0 {
			for _, want := range f.In {
				if v == want {
					return true, v
				}
			}
		}
	}
	if len(f.NotIn) > 0 {
		for _, v := range values {
			for _, denied := range f.NotIn {
				if v == denied {
					return false, v
				}
			}
		}
		return true, values[0]
	}
	return false, values[0]
}

// selectPath supports dotted keys, numeric indexes, quoted map keys, and [*].
// The wildcard returns all selected values as a slice.
func selectPath(root any, path string) (any, bool, bool, error) {
	steps, err := parsePath(path)
	if err != nil {
		return nil, false, false, err
	}
	var current []any = []any{root}
	wildcard := false
	for _, step := range steps {
		next := make([]any, 0)
		for _, cur := range current {
			switch step.kind {
			case 'k':
				if m, ok := cur.(map[string]any); ok {
					if v, ok := m[step.key]; ok {
						next = append(next, v)
					}
				}
			case 'i':
				if a, ok := cur.([]any); ok && step.index >= 0 && step.index < len(a) {
					next = append(next, a[step.index])
				}
			case '*':
				if a, ok := cur.([]any); ok {
					next = append(next, a...)
				}
				wildcard = true
			}
		}
		current = next
		if len(current) == 0 {
			return nil, false, wildcard, nil
		}
	}
	if wildcard {
		return current, true, true, nil
	}
	return current[0], true, false, nil
}

// ResolvePath extracts scalar JSON values from a path. A wildcard can return
// multiple values; objects and arrays are never converted to text.
func ResolvePath(body []byte, path string) ([]string, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, false, fmt.Errorf("invalid JSON body: %w", err)
	}
	if _, ok := root.(map[string]any); !ok {
		return nil, false, fmt.Errorf("body must be a JSON object")
	}
	v, found, wildcard, err := selectPath(root, path)
	if err != nil || !found {
		return nil, found, err
	}
	return scalarValues(v, wildcard), true, nil
}

type pathStep struct {
	kind  byte
	key   string
	index int
}

func parsePath(path string) ([]pathStep, error) {
	var out []pathStep
	var key strings.Builder
	flush := func() {
		if key.Len() > 0 {
			out = append(out, pathStep{kind: 'k', key: key.String()})
			key.Reset()
		}
	}
	for i := 0; i < len(path); {
		switch path[i] {
		case '.':
			flush()
			i++
		case '[':
			flush()
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("invalid path %q", path)
			}
			token := path[i+1 : i+end]
			if token == "*" {
				out = append(out, pathStep{kind: '*'})
			} else if n, e := strconv.Atoi(token); e == nil {
				out = append(out, pathStep{kind: 'i', index: n})
			} else if len(token) >= 2 && ((token[0] == '\'' && token[len(token)-1] == '\'') || (token[0] == '"' && token[len(token)-1] == '"')) {
				out = append(out, pathStep{kind: 'k', key: token[1 : len(token)-1]})
			} else {
				return nil, fmt.Errorf("invalid path %q", path)
			}
			i += end + 1
		default:
			key.WriteByte(path[i])
			i++
		}
	}
	flush()
	if len(out) == 0 {
		return nil, fmt.Errorf("empty path")
	}
	return out, nil
}

func scalarValues(v any, wildcard bool) []string {
	items, ok := v.([]any)
	if wildcard && ok {
		out := make([]string, 0, len(items))
		for _, item := range items {
			if s, ok := scalar(item); ok {
				out = append(out, s)
			}
		}
		return out
	}
	if s, ok := scalar(v); ok {
		return []string{s}
	}
	return nil
}
func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	case nil:
		return "null", true
	}
	return "", false
}
func truncate(s string, n int) string {
	if len(s) > n {
		end := n
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		return s[:end]
	}
	return s
}
