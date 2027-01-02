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
		"hive-a":           {instanceIDLabel: "a"},
		"hive-a-build":     {instanceIDLabel: "a"},
		"hive-a-sandbox":   {instanceIDLabel: "a"},
		"hive-other-tools": {instanceIDLabel: "other"},
		"hive-wrong":       {instanceIDLabel: "different"},
	}
	pod := func(namespace, ip string, phase corev1.PodPhase, labels map[string]string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Labels: labels}, Status: corev1.PodStatus{Phase: phase, PodIPs: []corev1.PodIP{{IP: ip}}}}
	}
	pods := []*corev1.Pod{
		pod("hive-a", "10.0.0.1", corev1.PodRunning, nil),
		pod("hive-a-build", "10.0.0.2", corev1.PodRunning, nil),
		pod("hive-a-sandbox", "10.0.0.3", corev1.PodRunning, map[string]string{capabilityLabel: "k8s-sandbox"}),
		pod("hive-a-sandbox", "10.0.0.4", corev1.PodRunning, map[string]string{capabilityLabel: "other"}),
		pod("hive-other-tools", "10.0.0.5", corev1.PodRunning, nil),
		pod("hive-wrong", "10.0.0.6", corev1.PodRunning, nil),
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
