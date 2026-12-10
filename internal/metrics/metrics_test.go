package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
)

func TestAttribute(t *testing.T) {
	pod := &corev1.Pod{}
	pod.Name = "buildkitd-0"
	pod.Namespace = "build"
	pod.Labels = map[string]string{}
	a, ok := Attribute(pod, map[string]string{InstanceIDLabel: "abc"})
	if !ok || a.InstanceID != "abc" || a.Component != "buildkit" {
		t.Fatalf("got %#v %v", a, ok)
	}
	if _, ok := Attribute(pod, map[string]string{InstanceIDLabel: "abc", CapabilityLabel: "k8s-sandbox"}); ok {
		t.Fatal("sandbox was attributed")
	}
}

func TestCleanupSafetyAndNames(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	for _, name := range []string{"abc", "bad_name", "notes"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.Cleanup(false, true, nil, time.Now()); err != nil || n != 0 {
		t.Fatalf("unsynced cleanup: %d %v", n, err)
	}
	if n, err := s.Cleanup(true, false, nil, time.Now()); err != nil || n != 0 {
		t.Fatalf("failed list cleanup: %d %v", n, err)
	}
	old := filepath.Join(dir, "abc", "2020-01-01.jsonl")
	if err := os.WriteFile(old, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	strange := filepath.Join(dir, "abc", "keep.txt")
	if err := os.WriteFile(strange, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cleanup(true, true, map[string]bool{"abc": true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old day file kept: %v", err)
	}
	if _, err := os.Stat(strange); err != nil {
		t.Fatalf("non-day file removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad_name")); err != nil {
		t.Fatalf("invalid ID folder removed: %v", err)
	}
}

func TestMaxBucketsKeepsPeak(t *testing.T) {
	start := time.Unix(0, 0)
	in := make([]Sample, 1000)
	for i := range in {
		in[i] = Sample{Time: start.Add(time.Duration(i) * time.Second), CPUMillicores: int64(i), MemoryBytes: int64(1000 - i)}
	}
	out := MaxBuckets(in, 500)
	if len(out) > 500 {
		t.Fatalf("too many: %d", len(out))
	}
	found := false
	for _, s := range out {
		if s.CPUMillicores == 999 {
			found = true
		}
	}
	if !found {
		t.Fatal("CPU maximum was lost")
	}
}
