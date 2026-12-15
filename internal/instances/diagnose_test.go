package instances

import (
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func TestRedactURLCredentials(t *testing.T) {
	cases := map[string]string{
		"fatal: unable to access 'https://x-access-token:ghp_abc@github.com/acme/api.git/'": "fatal: unable to access 'https://***@github.com/acme/api.git/'",
		"cloning https://ghp_abc@github.com/a/b":                                            "cloning https://***@github.com/a/b",
		"HTTP://user:pw@host/x":                                                             "HTTP://***@host/x",
		"git@github.com: Permission denied (publickey).":                                    "git@github.com: Permission denied (publickey).",
		"ssh://git@github.com/acme/api.git":                                                 "ssh://git@github.com/acme/api.git",
		"https://github.com/acme/api.git":                                                   "https://github.com/acme/api.git",
	}
	for in, want := range cases {
		if got := redactURLCredentials(in); got != want {
			t.Errorf("redactURLCredentials(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseCloneReport(t *testing.T) {
	targets := []CloneTarget{
		{URL: "git@github.com:acme/api.git"},
		{URL: "https://tok@github.com/acme/web.git"},
		{URL: "git@github.com:acme/infra.git"},
	}
	report := "0 ok\n1 failed warning: templates not found in /usr/share/git-core/templates\037remote: Repository not found.\r\037fatal: repository 'https://tok@github.com/acme/web.git/' not found\037\n"
	items := parseCloneReport(report, targets)
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3", len(items))
	}
	if items[0].State != v1alpha1.StepDone || items[0].Name != "git@github.com:acme/api.git" {
		t.Errorf("item 0 = %+v", items[0])
	}
	if items[1].State != v1alpha1.StepFailed || items[1].Name != "https://***@github.com/acme/web.git" {
		t.Errorf("item 1 = %+v", items[1])
	}
	wantErr := "fatal: repository 'https://***@github.com/acme/web.git/' not found"
	if items[1].Error != wantErr {
		t.Errorf("item 1 error = %q, want %q", items[1].Error, wantErr)
	}
	if items[2].State != v1alpha1.StepPending {
		t.Errorf("item 2 = %+v, want Pending", items[2])
	}

	// Junk lines and out-of-range indexes are ignored.
	items = parseCloneReport("garbage\n7 ok\n0 skipped", targets)
	if items[0].State != v1alpha1.StepSkipped || items[1].State != v1alpha1.StepPending {
		t.Errorf("items = %+v", items)
	}
}

func TestCloneFailureError(t *testing.T) {
	tests := []struct {
		name  string
		items []v1alpha1.StepItem
		want  string
	}{
		{"one failed repo", []v1alpha1.StepItem{{Name: "https://***@github.com/a/missing.git", State: v1alpha1.StepFailed, Error: "fatal: repository not found"}}, "cloning https://***@github.com/a/missing.git: fatal: repository not found"},
		{"several failed repos", []v1alpha1.StepItem{{Name: "git@github.com:a/one.git", State: v1alpha1.StepFailed, Error: "Host key verification failed."}, {Name: "git@github.com:a/two.git", State: v1alpha1.StepFailed, Error: "Permission denied (publickey)."}}, "cloning git@github.com:a/one.git: Host key verification failed. (and 1 more)"},
		{"missing report", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cloneFailureError(tt.items); got != tt.want {
				t.Fatalf("cloneFailureError() = %q, want %q", got, tt.want)
			}
		})
	}
	if got := cloneInstallError(errors.New("helm hook failed"), nil, "").Error(); got != "installing agenthive-instance release: helm hook failed" {
		t.Fatalf("missing report fallback = %q", got)
	}
}

func TestPodReason(t *testing.T) {
	crash := &corev1.Pod{Status: corev1.PodStatus{
		InitContainerStatuses: []corev1.ContainerStatus{{Name: "agent-tools-copy", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed"}}}},
		ContainerStatuses: []corev1.ContainerStatus{
			{Name: "code-server", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
			{Name: "agent", RestartCount: 6,
				State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
				LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1}}},
		},
	}}
	cases := []struct {
		name string
		pod  *corev1.Pod
		want string
	}{
		{"nil", nil, ""},
		{"crashloop", crash, "agent: CrashLoopBackOff (6 restarts, last exit 1)"},
		{"oom", &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "claude", RestartCount: 1,
			State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}}}}}},
			"claude: CrashLoopBackOff (1 restart, last OOMKilled)"},
		{"image", &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "claude", Image: "ghcr.io/acme/claude:9",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}}}}},
			"claude: ImagePullBackOff (image ghcr.io/acme/claude:9)"},
		{"init failed", &corev1.Pod{Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "agent-tools-copy",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 2}}}}}},
			"agent-tools-copy (init): Error (exit 2)"},
		{"unschedulable", &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse,
			Reason: "Unschedulable", Message: "0/3 nodes are available:\n pod has unbound immediate PersistentVolumeClaims."}}}},
			"pod Unschedulable: 0/3 nodes are available: pod has unbound immediate PersistentVolumeClaims."},
		{"starting", &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "claude",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}}}}}, ""},
		{"probe", &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent",
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}, "agent: running, not ready yet"},
		{"waiting data full", &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "mkdir failed: no space left on device"}}}}}},
			"agent: no space left on device (a volume is full): free space or resize the volume"},
		{"terminated data full", &corev1.Pod{Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "passwd-init",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1, Message: "no space left on device"}}}}}},
			"passwd-init (init): no space left on device (a volume is full): free space or resize the volume"},
	}
	for _, c := range cases {
		if got := podReason(c.pod); got != c.want {
			t.Errorf("%s: podReason = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPodStarting(t *testing.T) {
	now := time.Now()
	young := metav1.NewTime(now.Add(-time.Minute))
	old := metav1.NewTime(now.Add(-time.Hour))
	pod := func(created metav1.Time, cs ...corev1.ContainerStatus) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: created}, Status: corev1.PodStatus{ContainerStatuses: cs}}
	}
	creating := corev1.ContainerStatus{Name: "c", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}}
	pulling := corev1.ContainerStatus{Name: "c", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull"}}}
	restarted := corev1.ContainerStatus{Name: "c", RestartCount: 1, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}
	cases := []struct {
		name string
		pod  *corev1.Pod
		want bool
	}{
		{"nil", nil, false},
		{"unscheduled young", pod(young), true},
		{"creating young", pod(young, creating), true},
		{"creating old", pod(old, creating), false},
		{"image error", pod(young, pulling), false},
		{"restarted", pod(young, restarted), false},
	}
	for _, c := range cases {
		if got := podStarting(c.pod, now); got != c.want {
			t.Errorf("%s: podStarting = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestANSIEscapeStripped(t *testing.T) {
	in := "\x1b[91m\x1b[1mError: \x1b[0mConfiguration is invalid"
	if got := ansiEscape.ReplaceAllString(in, ""); got != "Error: Configuration is invalid" {
		t.Errorf("got %q", got)
	}
}
