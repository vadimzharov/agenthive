package metrics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	pod.Name = "custom-extra-0"
	a, ok = Attribute(pod, map[string]string{InstanceIDLabel: "abc"})
	if !ok || a.Component != "other" {
		t.Fatalf("unrecognized pod component = %#v, %v", a, ok)
	}
}

func TestCleanupSafetyAndNames(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	for _, name := range []string{"bcdfghjklmnp", "bad_name", "notes"} {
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
	old := filepath.Join(dir, "bcdfghjklmnp", "2020-01-01.jsonl")
	if err := os.WriteFile(old, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	strange := filepath.Join(dir, "bcdfghjklmnp", "keep.txt")
	if err := os.WriteFile(strange, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cleanup(true, true, map[string]bool{"bcdfghjklmnp": true}, time.Now()); err != nil {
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

func TestStorageRoundTripSkipsPartialLine(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: dir}
	now := time.Now().UTC().Truncate(time.Second)
	id := "bcdfghjklmnp"
	want := Sample{Time: now, Pod: "pod-a", Component: "agent", Container: "agent", CPUMillicores: 42, MemoryBytes: 1000}
	if err := store.Append(id, []Sample{want}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id, now.Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"t":`)
	f.Close()
	got, _, err := store.Read(id, now.Add(-time.Minute), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].CPUMillicores != want.CPUMillicores {
		t.Fatalf("got %#v", got)
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAdminFields(t *testing.T) {
	s := &Service{Enabled: true, Source: "metrics-server", Interval: time.Minute, Store: Store{Dir: t.TempDir()}, LastCollection: &Collection{At: time.Now()}, LastCleanup: &Cleanup{At: time.Now()}}
	user := s.Status(false)
	for _, key := range []string{"lastCollection", "lastCleanup", "storage"} {
		if _, ok := user[key]; ok {
			t.Fatalf("non-admin status leaked %s", key)
		}
	}
	admin := s.Status(true)
	for _, key := range []string{"lastCollection", "lastCleanup", "storage"} {
		if _, ok := admin[key]; !ok {
			t.Fatalf("admin status omitted %s", key)
		}
	}
}

func BenchmarkMetrics500Agents(b *testing.B) {
	dir := b.TempDir()
	store := Store{Dir: dir}
	now := time.Now().UTC()
	usage := make([]PodUsage, 1000)
	for i := range usage {
		alphabet := "bcdfghjklmnpqrstvwxz2456789"
		agent := i % 500
		id := "bcdfghjklm" + string(alphabet[(agent/len(alphabet))%len(alphabet)]) + string(alphabet[agent%len(alphabet)])
		usage[i] = PodUsage{InstanceID: id, Component: "agent", Namespace: "ns", Name: fmt.Sprintf("pod-%d", i), Containers: []ContainerUsage{{Name: "agent", Pod: fmt.Sprintf("pod-%d", i), CPUMillicores: int64(i), MemoryBytes: int64(i * 1024)}}}
	}
	// Seed a realistic seven-day history for one agent (four containers,
	// one sample per minute) outside the timed section.
	seedID := "bcdfghjklmbb"
	seedDir := filepath.Join(dir, seedID)
	if err := os.MkdirAll(seedDir, 0700); err != nil {
		b.Fatal(err)
	}
	files := map[string]*bytes.Buffer{}
	encoders := map[string]*json.Encoder{}
	for minute := 0; minute < 7*24*60; minute++ {
		ts := now.Add(-7*24*time.Hour + time.Duration(minute)*time.Minute)
		day := ts.Format("2006-01-02")
		if encoders[day] == nil {
			files[day] = &bytes.Buffer{}
			encoders[day] = json.NewEncoder(files[day])
		}
		for _, container := range []string{"agent", "browser", "ttyd", "proxy"} {
			if err := encoders[day].Encode(Sample{Time: ts, Pod: "agent-0", Component: "agent", Container: container, CPUMillicores: 125, MemoryBytes: 128 << 20}); err != nil {
				b.Fatal(err)
			}
		}
	}
	for day, data := range files {
		if err := os.WriteFile(filepath.Join(seedDir, day+".jsonl"), data.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		byAgent := make(map[string][]Sample, 500)
		for _, pod := range usage {
			for _, c := range pod.Containers {
				byAgent[pod.InstanceID] = append(byAgent[pod.InstanceID], Sample{Time: now, Pod: c.Pod, Component: pod.Component, Container: c.Name, CPUMillicores: c.CPUMillicores, MemoryBytes: c.MemoryBytes})
			}
		}
		for id, samples := range byAgent {
			if err := store.Append(id, samples); err != nil {
				b.Fatal(err)
			}
		}
		if _, _, err := store.Read("bcdfghjklmbb", now.Add(-7*24*time.Hour), 32<<20); err != nil {
			b.Fatal(err)
		}
	}
}

func TestAttributeUsesOwnersBeforePodNames(t *testing.T) {
	ns := map[string]string{InstanceIDLabel: "abc"}
	cases := []struct {
		name, component, ownerKind, ownerName string
	}{
		{"pi-agent-0", "agent", "StatefulSet", "pi-agent"},
		{"my-task-runner-0", "agent", "StatefulSet", "my-task-runner"},
		{"raw-resources-abc", "other", "Deployment", "raw-resources"},
	}
	for _, tc := range cases {
		pod := &corev1.Pod{}
		pod.Name = tc.name
		pod.Namespace = "agent"
		pod.OwnerReferences = []metav1.OwnerReference{{Kind: tc.ownerKind, Name: tc.ownerName}}
		a, ok := Attribute(pod, ns)
		if !ok || a.Component != tc.component {
			t.Errorf("%s attributed as %#v, %v; want %s", tc.name, a, ok, tc.component)
		}
	}
}
