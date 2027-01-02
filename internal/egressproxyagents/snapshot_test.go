package egressproxyagents

import (
	"net/netip"
	"testing"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSnapshotFromPods(t *testing.T) {
	ns := map[string]map[string]string{
		"hive-a":               {instanceIDLabel: "a"},
		"hive-a-build":         {instanceIDLabel: "a"},
		"hive-a-sandbox":       {instanceIDLabel: "a", capabilityLabel: "k8s-sandbox"},
		"hive-a-sandbox-other": {instanceIDLabel: "a", capabilityLabel: "other"},
		"hive-other-tools":     {instanceIDLabel: "other"},
		"hive-wrong":           {instanceIDLabel: "different"},
		"hive-foo-build":       {instanceIDLabel: "foo-build"},
	}
	pod := func(namespace, ip string, phase corev1.PodPhase, labels map[string]string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Labels: labels}, Status: corev1.PodStatus{Phase: phase, PodIPs: []corev1.PodIP{{IP: ip}}}}
	}
	pods := []*corev1.Pod{
		pod("hive-a", "10.0.0.1", corev1.PodRunning, nil),
		pod("hive-a-build", "10.0.0.2", corev1.PodRunning, nil),
		pod("hive-a-sandbox", "10.0.0.3", corev1.PodRunning, nil),
		pod("hive-a-sandbox-other", "10.0.0.4", corev1.PodRunning, nil),
		pod("hive-other-tools", "10.0.0.5", corev1.PodRunning, nil),
		pod("hive-wrong", "10.0.0.6", corev1.PodRunning, nil),
		pod("hive-foo-build", "10.0.0.9", corev1.PodRunning, nil),
		pod("hive-a", "10.0.0.7", corev1.PodSucceeded, nil),
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-a"}, Spec: corev1.PodSpec{HostNetwork: true}, Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.8"}}}},
	}
	got := SnapshotFromPods(pods, ns, nil)
	if err := got.Validate(); err != nil {
		t.Fatal(err)
	}
	want := []egressproxyapi.Agent{
		{IP: netip.MustParseAddr("10.0.0.1"), AgentID: "a", Part: egressproxyapi.PartAgent},
		{IP: netip.MustParseAddr("10.0.0.2"), AgentID: "a", Part: egressproxyapi.PartBuild},
		{IP: netip.MustParseAddr("10.0.0.3"), AgentID: "a", Part: egressproxyapi.PartSandbox},
		{IP: netip.MustParseAddr("10.0.0.9"), AgentID: "foo-build", Part: egressproxyapi.PartAgent},
	}
	if len(got.Agents) != len(want) {
		t.Fatalf("got %#v, want %#v", got.Agents, want)
	}
	for i := range want {
		if got.Agents[i] != want[i] {
			t.Fatalf("got %#v, want %#v", got.Agents, want)
		}
	}
}

func TestSnapshotFromPodsWithNoAgentsIsValid(t *testing.T) {
	if err := SnapshotFromPods(nil, nil, nil).Validate(); err != nil {
		t.Fatalf("empty proxy snapshot should be valid: %v", err)
	}
}

func TestSandboxPodUsesNamespaceCapabilityLabel(t *testing.T) {
	ns := map[string]map[string]string{"hive-a-sandbox": {instanceIDLabel: "a", capabilityLabel: "k8s-sandbox"}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-a-sandbox", Name: "web"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "10.0.0.9"}}}}
	snapshot := SnapshotFromPods([]*corev1.Pod{pod}, ns, nil)
	if len(snapshot.Agents) != 1 || snapshot.Agents[0].Part != egressproxyapi.PartSandbox {
		t.Fatalf("sandbox pod was not selected from its namespace label: %#v", snapshot.Agents)
	}
}

func TestSnapshotOmitsInvalidAddressWithoutDroppingOtherPods(t *testing.T) {
	ns := map[string]map[string]string{"hive-a": {instanceIDLabel: "a"}}
	pods := []*corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-a"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "127.0.0.1"}, {IP: "not-an-ip"}, {IP: "10.0.0.10"}}}}}
	snapshot := SnapshotFromPods(pods, ns, nil)
	if len(snapshot.Agents) != 1 || snapshot.Agents[0].IP != netip.MustParseAddr("10.0.0.10") {
		t.Fatalf("invalid pod addresses should not invalidate other entries: %#v", snapshot.Agents)
	}
	if err := snapshot.Validate(); err != nil {
		t.Fatalf("filtered snapshot must validate: %v", err)
	}
}

func TestSnapshotCollisionPrefersRunningNonDeletingPodAndOmitsAmbiguity(t *testing.T) {
	ns := map[string]map[string]string{
		"hive-old":   {instanceIDLabel: "old"},
		"hive-live":  {instanceIDLabel: "live"},
		"hive-alt":   {instanceIDLabel: "alt"},
		"hive-third": {instanceIDLabel: "third"},
	}
	deleting := metav1.Now()
	pods := []*corev1.Pod{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-old"}, Status: corev1.PodStatus{Phase: corev1.PodPending, PodIPs: []corev1.PodIP{{IP: "192.0.2.10"}}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-live"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "192.0.2.10"}}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-live", DeletionTimestamp: &deleting}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "192.0.2.11"}}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-alt"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "192.0.2.11"}}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-third"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "192.0.2.11"}}}},
	}
	got := SnapshotFromPods(pods, ns, nil)
	if len(got.Agents) != 1 || got.Agents[0].IP != netip.MustParseAddr("192.0.2.10") || got.Agents[0].AgentID != "live" {
		t.Fatalf("snapshot did not prefer the running owner and omit ambiguity: %#v", got.Agents)
	}
}

func TestSnapshotCollisionPrefersAgentOverSandbox(t *testing.T) {
	ns := map[string]map[string]string{
		"hive-agent":           {instanceIDLabel: "agent"},
		"hive-sandbox-sandbox": {instanceIDLabel: "sandbox", capabilityLabel: "k8s-sandbox"},
	}
	pods := []*corev1.Pod{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-agent"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "192.0.2.12"}}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-sandbox-sandbox"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "192.0.2.12"}}}},
	}
	got := SnapshotFromPods(pods, ns, nil)
	if len(got.Agents) != 1 || got.Agents[0].AgentID != "agent" || got.Agents[0].Part != egressproxyapi.PartAgent {
		t.Fatalf("sandbox address claim displaced the agent: %#v", got.Agents)
	}
}

func TestSnapshotCollisionConsidersPendingPods(t *testing.T) {
	ns := map[string]map[string]string{
		"hive-agent":           {instanceIDLabel: "agent"},
		"hive-sandbox-sandbox": {instanceIDLabel: "sandbox", capabilityLabel: "k8s-sandbox"},
	}
	pods := []*corev1.Pod{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-agent"}, Status: corev1.PodStatus{Phase: corev1.PodPending, PodIPs: []corev1.PodIP{{IP: "192.0.2.14"}}}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "hive-sandbox-sandbox"}, Status: corev1.PodStatus{Phase: corev1.PodPending, PodIPs: []corev1.PodIP{{IP: "192.0.2.14"}}}},
	}
	got := SnapshotFromPods(pods, ns, nil)
	if len(got.Agents) != 1 || got.Agents[0].AgentID != "agent" {
		t.Fatalf("pending agent should win over a sandbox address claim: %#v", got.Agents)
	}
}
