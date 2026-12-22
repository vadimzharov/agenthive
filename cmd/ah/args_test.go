package main

import (
	"flag"
	"io"
	"reflect"
	"testing"
)

func TestParseInterspersed(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		task       string
		positional []string
	}{
		{[]string{"a1", "--task", "t1"}, "t1", []string{"a1"}},
		{[]string{"--task", "t1", "a1"}, "t1", []string{"a1"}},
		{[]string{"a1", "a2", "--task=t1", "a3"}, "t1", []string{"a1", "a2", "a3"}},
		{[]string{"a1", "--", "--task", "x"}, "", []string{"a1", "--task", "x"}},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		task := fs.String("task", "", "")
		got, err := parseInterspersed(fs, tc.args)
		if err != nil || *task != tc.task || !reflect.DeepEqual(got, tc.positional) {
			t.Errorf("%v: task=%q positional=%v err=%v", tc.args, *task, got, err)
		}
	}
}

func TestGlobalFlagForms(t *testing.T) {
	for _, args := range [][]string{
		{"--url", "http://a", "get", "x"},
		{"get", "x", "--url", "http://a"},
		{"get", "--url=http://a", "x"},
		{"-url", "http://a", "get", "x"},
	} {
		rest, gf, err := extractGlobalFlags(args)
		if err != nil || gf.url != "http://a" || !reflect.DeepEqual(rest, []string{"get", "x"}) {
			t.Errorf("%v: rest=%v url=%q err=%v", args, rest, gf.url, err)
		}
	}
	rest, gf, err := extractGlobalFlags([]string{"wait", "a", "--json", "--task", "t"})
	if err != nil || !gf.asJSON || !reflect.DeepEqual(rest, []string{"wait", "a", "--task", "t"}) {
		t.Errorf("json: rest=%v gf=%+v err=%v", rest, gf, err)
	}
	if _, _, err := extractGlobalFlags([]string{"get", "--url"}); err == nil {
		t.Error("--url without a value must fail")
	}
}
