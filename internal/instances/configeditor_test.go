package instances

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestEditSessionFromPodUsesSavedConfigID(t *testing.T) {
	started := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "config-editor-rm9m2vtwbbj8",
			CreationTimestamp: metav1.NewTime(started),
			Labels: map[string]string{
				configEditorLabel: "rm9m2vtwbbj8",
			},
		},
	}

	session := editSessionFromPod(pod, AgentOpenCode)
	if session.Name != "rm9m2vtwbbj8" {
		t.Errorf("session name = %q, want saved config ID from pod label", session.Name)
	}
	if session.Name == "review498-saved" {
		t.Fatal("session name must not be the saved config display name")
	}
	if session.AgentType != AgentOpenCode {
		t.Errorf("session agent type = %q, want %q", session.AgentType, AgentOpenCode)
	}
	if !session.StartedAt.Equal(started) {
		t.Errorf("session startedAt = %v, want %v", session.StartedAt, started)
	}
	if want := started.Add(configEditorDeadline); !session.ExpiresAt.Equal(want) {
		t.Errorf("session expiresAt = %v, want %v", session.ExpiresAt, want)
	}
}
