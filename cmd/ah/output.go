package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
)

// printJSON prints raw JSON (re-indented) to stdout.
func printJSON(b []byte) {
	var pretty any
	if json.Unmarshal(b, &pretty) == nil {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(pretty)
	} else {
		fmt.Println(string(b))
	}
}

// printKV prints key: value lines from a JSON object.
func printKV(b []byte) {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		fmt.Println(string(b))
		return
	}
	for k, v := range m {
		fmt.Printf("%s: %v\n", k, scalar(v))
	}
}

// printTable prints a tabwriter table with headers and rows.
func printTable(headers []string, rows [][]string) {
	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprint(w, strings.Join(headers, "\t"))
	fmt.Fprintln(w)
	for _, row := range rows {
		fmt.Fprint(w, strings.Join(row, "\t"))
		fmt.Fprintln(w)
	}
	w.Flush()
	// Trim trailing spaces from each line
	s := bufio.NewScanner(&buf)
	for s.Scan() {
		fmt.Fprintln(os.Stdout, strings.TrimRight(s.Text(), " "))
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

// first returns the first non-empty value from m for the given keys.
// Supports dot-separated keys for nested access (e.g. "spec.id").
func first(m map[string]any, keys ...string) any {
	for _, k := range keys {
		v := nestedGet(m, k)
		if v != nil {
			return v
		}
	}
	return ""
}

func nestedGet(m map[string]any, key string) any {
	parts := strings.Split(key, ".")
	var cur any = m
	for _, p := range parts {
		if mm, ok := cur.(map[string]any); ok {
			cur = mm[p]
		} else {
			return nil
		}
	}
	return cur
}
