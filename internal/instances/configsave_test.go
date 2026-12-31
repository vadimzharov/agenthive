package instances

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func makePod(containerName string, mounts []string) *corev1.Pod {
	return &corev1.Pod{
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: containerName,
				VolumeMounts: func() []corev1.VolumeMount {
					vms := make([]corev1.VolumeMount, len(mounts))
					for i, m := range mounts {
						vms[i] = corev1.VolumeMount{MountPath: m}
					}
					return vms
				}(),
			}},
		},
	}
}

func sortedExcludes(excludes []string) []string {
	s := make([]string, len(excludes))
	copy(s, excludes)
	sort.Strings(s)
	return s
}

func TestBuildTarExcludes_OpencodeWithOverlay(t *testing.T) {
	// Simulates an opencode instance with fleet-managed opencode.json
	// subPath overlay and skills ConfigMaps.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/workspace",
		"/home/opencode/.config/opencode/skills/buildkitd",
		"/home/opencode/.config/opencode/skills/k8s-sandbox",
		"/home/opencode/.config/opencode/opencode.json",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/opencode/.config/opencode",
		[]string{"./node_modules", "./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./node_modules",
		"./lost+found",
		"./skills/buildkitd",
		"./skills/k8s-sandbox",
		"./opencode.json",
	})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_OpencodeNoOverlay(t *testing.T) {
	// Simulates an opencode instance without fleet-managed opencode.json
	// overlay -- user-authored config should be kept.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/workspace",
		"/home/opencode/.config/opencode/skills/browser",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/opencode/.config/opencode",
		[]string{"./node_modules", "./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./node_modules",
		"./lost+found",
		"./skills/browser",
	})

	// opencode.json must NOT be in the excludes
	for _, e := range excludes {
		if e == "./opencode.json" {
			t.Error("opencode.json should not be excluded when overlay is not active")
		}
	}

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_Claude(t *testing.T) {
	// Claude has skills mounts but no config.toml overlay.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/claude/.claude",
		"/home/claude/.cache",
		"/workspace",
		"/home/claude/.claude/skills/buildkitd",
		"/home/claude/.claude/skills/registry",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/claude/.claude",
		[]string{"./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./lost+found",
		"./skills/buildkitd",
		"./skills/registry",
	})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_CodexWithSystemConfig(t *testing.T) {
	// Codex skill mounts are at ~/.agents/skills/<name> (OUTSIDE configHomePath
	// ~/.codex), so they are NOT excluded from the tar. The config PVC subPath
	// mount at ~/.agents/skills (agents-skills) is also outside configHomePath.
	// /etc/codex/config.toml is also outside, so not excluded.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/codex/.codex",
		"/home/codex/.cache",
		"/workspace",
		"/home/codex/.agents/skills",
		"/home/codex/.agents/skills/buildkitd",
		"/etc/codex/config.toml",
		"/var/run/secrets/kubernetes.io/serviceaccount",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/codex/.codex",
		[]string{"./lost+found", "./app-server-control", "./app-server-daemon"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./lost+found",
		"./app-server-control",
		"./app-server-daemon",
	})

	for _, exclude := range excludes {
		if exclude == "./config.toml" {
			t.Error("config.toml should not be excluded when the system config is outside the config PVC")
		}
	}

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBuildTarExcludes_WrongContainer(t *testing.T) {
	// When the container isn't found, only static excludes are returned.
	pod := makePod("agent", []string{
		"/home/claude/.claude/skills/buildkitd",
	})

	excludes := buildTarExcludes(pod, "nonexistent", "/home/claude/.claude",
		[]string{"./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{"./lost+found"})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
}

func TestBuildTarExcludes_NoMounts(t *testing.T) {
	// Pod with no volumeMounts under configHomePath.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/workspace",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/opencode/.config/opencode",
		[]string{"./node_modules", "./lost+found"})

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{"./node_modules", "./lost+found"})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
}

func TestBuildTarExcludes_SiblingMountNotExcluded(t *testing.T) {
	// Mounts at the same level as configHomePath (or siblings) must not be excluded.
	pod := makePod("agent", []string{
		"/home/opencode/.config/opencode",
		"/home/opencode/.local/share/opencode",
		"/home/opencode/.config/opencode/skills/browser",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/opencode/.config/opencode",
		nil)

	// Only skills/browser should be excluded, not .local/share/opencode
	for _, e := range excludes {
		if e == "./.local/share/opencode" || e == "./local/share/opencode" {
			t.Errorf("sibling mount should not be excluded: %q", e)
		}
	}

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{"./skills/browser"})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
}

func TestConfigSaveErrorAddsPermissionHint(t *testing.T) {
	got := configSaveError(fmt.Errorf("writing tarball: tar failed (stderr: /config/session.key: Permission denied)"))
	if !strings.Contains(got.Error(), "files left by an older AgentHive may be unreadable to the agent user; Update and Restart the agent so fsGroup re-applies group permissions, then retry") {
		t.Fatalf("got %q, want permission-denied hint", got)
	}
}

func TestConfigSaveErrorWithoutPermissionFailureIsUnchanged(t *testing.T) {
	original := errors.New("tar failed (stderr: disk full)")
	if got := configSaveError(original); got != original {
		t.Fatalf("got %v, want original error %v", got, original)
	}
}

func TestClaudeConfigSaveCommandExcludesBackups(t *testing.T) {
	command := buildConfigSaveCommand(agentProfiles[AgentClaude], agentProfiles[AgentClaude].ConfigSaveExcludes)
	for _, arg := range command {
		if arg == "--exclude=./backups" {
			return
		}
	}
	t.Fatalf("Claude save command %q does not exclude backups", command)
}

func TestBuildConfigSaveCommand(t *testing.T) {
	testCases := []struct {
		agentType AgentType
		profile   AgentProfile
		excludes  []string
		want      []string
	}{
		{
			agentType: AgentOpenCode,
			excludes:  []string{"./lost+found", "./node_modules", "./skills"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "--exclude=./node_modules", "--exclude=./skills", "-C", "/home/opencode/.config/opencode", "."},
		},
		{
			agentType: AgentClaude,
			excludes:  []string{"./lost+found", "./backups", "./skills"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "--exclude=./backups", "--exclude=./skills", "-C", "/home/claude/.claude", "."},
		},
		{
			agentType: AgentCodex,
			excludes:  []string{"./lost+found", "./app-server-control", "./app-server-daemon"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "--exclude=./app-server-control", "--exclude=./app-server-daemon", "-C", "/home/codex/.codex", "."},
		},
		{
			agentType: AgentType("pi"),
			profile:   AgentProfile{ConfigHomePath: "/home/pi/.pi/agent"},
			excludes:  []string{"./lost+found"},
			want:      []string{"tar", "czf", "-", "--exclude=./lost+found", "-C", "/home/pi/.pi/agent", "."},
		},
	}

	for _, tc := range testCases {
		t.Run(string(tc.agentType), func(t *testing.T) {
			profile := tc.profile
			if profile.ConfigHomePath == "" {
				profile = agentProfiles[tc.agentType]
			}
			got := buildConfigSaveCommand(profile, tc.excludes)
			if len(got) != len(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestConfigSaveCommandNeverSerializesInstanceEnvironment(t *testing.T) {
	spec := StoredSpec{AgentType: AgentClaude, Env: []EnvVar{{Name: "VISIBLE_VALUE", Value: "must-not-be-saved"}}}
	command := buildConfigSaveCommand(agentProfiles[spec.AgentType], agentProfiles[spec.AgentType].ConfigSaveExcludes)
	joined := strings.Join(command, " ")
	if strings.Contains(joined, "VISIBLE_VALUE") || strings.Contains(joined, "must-not-be-saved") {
		t.Fatalf("config save command includes instance environment: %q", joined)
	}
}

func makePVC(ns, name, phase string, storageClass *string) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.PersistentVolumeClaimPhase(phase)},
		Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: storageClass},
	}
}

func makeTestPod(ns, name, phase string, waitingReason, waitingMsg string) *corev1.Pod {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodPhase(phase)},
	}
	if waitingReason != "" {
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name:  "restore",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waitingReason, Message: waitingMsg}},
		}}
	}
	return pod
}

func TestWaitForRestorePod_PVCSucceeds(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	client := fake.NewSimpleClientset(
		makePVC(ns, pvcName, string(corev1.ClaimBound), nil),
		makeTestPod(ns, podName, string(corev1.PodRunning), "", ""),
	)
	p := &Provisioner{k8s: client}

	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout = 500 * time.Millisecond
	waitForRestorePodRunningTo = 500 * time.Millisecond
	defer func() {
		waitForRestorePVCTimeout = origPVC
		waitForRestorePodRunningTo = origPod
	}()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err != nil {
		t.Fatalf("waitForRestorePod: %v", err)
	}
}

func TestWaitForRestorePod_PVCTimeout(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"
	sc := "slow-class"

	client := fake.NewSimpleClientset(makePVC(ns, pvcName, string(corev1.ClaimPending), &sc))
	p := &Provisioner{k8s: client}

	orig := waitForRestorePVCTimeout
	waitForRestorePVCTimeout = 300 * time.Millisecond
	defer func() { waitForRestorePVCTimeout = orig }()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil {
		t.Fatal("waitForRestorePod: want error, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, pvcName) {
		t.Errorf("error should name PVC: %s", msg)
	}
	if !strings.Contains(msg, sc) {
		t.Errorf("error should name StorageClass: %s", msg)
	}
	if !strings.Contains(msg, "Pending") {
		t.Errorf("error should mention Pending: %s", msg)
	}
}

func TestWaitForRestorePod_PodTimeout(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	client := fake.NewSimpleClientset(
		makePVC(ns, pvcName, string(corev1.ClaimBound), nil),
		makeTestPod(ns, podName, string(corev1.PodPending), "ImagePullBackOff", "pull failed"),
	)
	p := &Provisioner{k8s: client}

	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout = 200 * time.Millisecond
	waitForRestorePodRunningTo = 300 * time.Millisecond
	defer func() {
		waitForRestorePVCTimeout = origPVC
		waitForRestorePodRunningTo = origPod
	}()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil {
		t.Fatal("waitForRestorePod: want error, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "ImagePullBackOff") {
		t.Errorf("error should mention waiting reason: %s", msg)
	}
}

func TestWaitForRestorePod_PodFailsFast(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	client := fake.NewSimpleClientset(
		makePVC(ns, pvcName, string(corev1.ClaimBound), nil),
		makeTestPod(ns, podName, string(corev1.PodFailed), "Error", "exit 1"),
	)
	p := &Provisioner{k8s: client}

	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout = 200 * time.Millisecond
	waitForRestorePodRunningTo = 200 * time.Millisecond
	defer func() {
		waitForRestorePVCTimeout = origPVC
		waitForRestorePodRunningTo = origPod
	}()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil {
		t.Fatal("waitForRestorePod: want error, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Failed") {
		t.Errorf("error should mention Failed: %s", msg)
	}
}

func TestWaitForRestorePod_DelayedBindThenRunning(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	var pvcCalls atomic.Int32

	client := fake.NewSimpleClientset()

	client.PrependReactor("get", "persistentvolumeclaims", func(a k8stesting.Action) (bool, runtime.Object, error) {
		pvcCalls.Add(1)
		if pvcCalls.Load() <= 3 {
			return true, makePVC(ns, pvcName, string(corev1.ClaimPending), nil), nil
		}
		return true, makePVC(ns, pvcName, string(corev1.ClaimBound), nil), nil
	})

	client.PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, makeTestPod(ns, podName, string(corev1.PodRunning), "", ""), nil
	})

	p := &Provisioner{k8s: client}

	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout = 10 * time.Second
	waitForRestorePodRunningTo = 5 * time.Second
	defer func() {
		waitForRestorePVCTimeout = origPVC
		waitForRestorePodRunningTo = origPod
	}()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err != nil {
		t.Fatalf("waitForRestorePod: %v", err)
	}
}

func TestDeleteLegacyHelperPod_NoLegacy(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"

	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client}

	err := p.deleteLegacyHelperPod(ctx, ns, "config-restore")
	if err != nil {
		t.Fatalf("deleteLegacyHelperPod: %v", err)
	}
}

func TestWaitForRestorePod_RunningAfterDeadlineSucceeds(t *testing.T) {
	ns, pvcName, podName := "hive-test", "test-config", "config-restore"
	var calls atomic.Int32
	client := fake.NewSimpleClientset(makePVC(ns, pvcName, string(corev1.ClaimBound), nil))
	client.PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if calls.Add(1) == 1 {
			return true, makeTestPod(ns, podName, string(corev1.PodPending), "ContainerCreating", ""), nil
		}
		return true, makeTestPod(ns, podName, string(corev1.PodRunning), "", ""), nil
	})
	p := &Provisioner{k8s: client}
	origTimeout, origInterval := waitForRestorePodRunningTo, waitForRestorePodPollInterval
	waitForRestorePodRunningTo, waitForRestorePodPollInterval = 10*time.Millisecond, 20*time.Millisecond
	defer func() { waitForRestorePodRunningTo, waitForRestorePodPollInterval = origTimeout, origInterval }()
	if err := p.waitForRestorePod(context.Background(), ns, pvcName, podName); err != nil {
		t.Fatalf("waitForRestorePod: %v", err)
	}
}

func TestWaitForRestorePod_SlowImagePullGetsExtraTime(t *testing.T) {
	ns, pvcName, podName := "hive-test", "test-config", "config-restore"
	start := time.Now()
	client := fake.NewSimpleClientset(makePVC(ns, pvcName, string(corev1.ClaimBound), nil))
	client.PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if time.Since(start) > 100*time.Millisecond {
			return true, makeTestPod(ns, podName, string(corev1.PodRunning), "", ""), nil
		}
		return true, makeTestPod(ns, podName, string(corev1.PodPending), "ContainerCreating", ""), nil
	})
	client.PrependReactor("list", "events", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.EventList{Items: []corev1.Event{{Reason: "Pulling", Message: "Pulling image 'example/image:tag'", EventTime: metav1.MicroTime{Time: start}}}}, nil
	})
	p := &Provisioner{k8s: client}
	orig := []time.Duration{waitForRestorePodRunningTo, waitForRestorePodPullCap, waitForRestorePodPollInterval, waitForRestorePodEventPoll}
	waitForRestorePodRunningTo, waitForRestorePodPullCap, waitForRestorePodPollInterval, waitForRestorePodEventPoll = 40*time.Millisecond, 300*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
	defer func() {
		waitForRestorePodRunningTo, waitForRestorePodPullCap, waitForRestorePodPollInterval, waitForRestorePodEventPoll = orig[0], orig[1], orig[2], orig[3]
	}()
	if err := p.waitForRestorePod(context.Background(), ns, pvcName, podName); err != nil {
		t.Fatalf("slow image pull should be allowed: %v", err)
	}
}

func TestWaitForRestorePod_ImagePullStillInProgressAtCap(t *testing.T) {
	ns, pvcName, podName := "hive-test", "test-config", "config-restore"
	start := time.Now()
	client := fake.NewSimpleClientset(makePVC(ns, pvcName, string(corev1.ClaimBound), nil))
	client.PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, makeTestPod(ns, podName, string(corev1.PodPending), "ContainerCreating", ""), nil
	})
	client.PrependReactor("list", "events", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.EventList{Items: []corev1.Event{{Reason: "Pulling", Message: "Pulling image 'example/image:tag'", EventTime: metav1.MicroTime{Time: start}}}}, nil
	})
	p := &Provisioner{k8s: client}
	orig := []time.Duration{waitForRestorePodRunningTo, waitForRestorePodPullCap, waitForRestorePodPollInterval, waitForRestorePodEventPoll}
	waitForRestorePodRunningTo, waitForRestorePodPullCap, waitForRestorePodPollInterval, waitForRestorePodEventPoll = 30*time.Millisecond, 1100*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
	defer func() {
		waitForRestorePodRunningTo, waitForRestorePodPullCap, waitForRestorePodPollInterval, waitForRestorePodEventPoll = orig[0], orig[1], orig[2], orig[3]
	}()
	err := p.waitForRestorePod(context.Background(), ns, pvcName, podName)
	if err == nil || !strings.Contains(err.Error(), "image pull still in progress after 1s") {
		t.Fatalf("want pull cap error, got %v", err)
	}
}

func TestWaitForRestorePod_ImagePullBackOffFailsFast(t *testing.T) {
	ns, pvcName, podName := "hive-test", "test-config", "config-restore"
	client := fake.NewSimpleClientset(makePVC(ns, pvcName, string(corev1.ClaimBound), nil), makeTestPod(ns, podName, string(corev1.PodPending), "ImagePullBackOff", "pull failed"))
	p := &Provisioner{k8s: client}
	orig := waitForRestorePodRunningTo
	waitForRestorePodRunningTo = time.Second
	defer func() { waitForRestorePodRunningTo = orig }()
	started := time.Now()
	err := p.waitForRestorePod(context.Background(), ns, pvcName, podName)
	if err == nil || !strings.Contains(err.Error(), "ImagePullBackOff") {
		t.Fatalf("want fast ImagePullBackOff error, got %v", err)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("failure was not fast: %s", time.Since(started))
	}
}

func TestDeleteLegacyHelperPod_RemovesLegacy(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	name := "config-restore"

	client := fake.NewSimpleClientset(makeTestPod(ns, name, string(corev1.PodPending), "", ""))
	p := &Provisioner{k8s: client}

	err := p.deleteLegacyHelperPod(ctx, ns, name)
	if err != nil {
		t.Fatalf("deleteLegacyHelperPod: %v", err)
	}

	_, err = client.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("pod should be gone: %v", err)
	}
}

func TestPvcPendingDetail_WithConditions(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{
		Status: corev1.PersistentVolumeClaimStatus{
			Conditions: []corev1.PersistentVolumeClaimCondition{
				{Type: corev1.PersistentVolumeClaimResizing, Status: corev1.ConditionTrue, Message: "provisioning slow"},
			},
		},
	}
	got := pvcPendingDetail(pvc, nil, nil)
	if !strings.Contains(got, "provisioning slow") {
		t.Errorf("pvcPendingDetail = %q, want to contain message", got)
	}
}

func TestPvcPendingDetail_NoConditions(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	got := pvcPendingDetail(pvc, nil, nil)
	if !strings.Contains(got, "Pending") {
		t.Errorf("pvcPendingDetail = %q, want to contain Pending", got)
	}
}

func TestPodPhaseMessage_Waiting(t *testing.T) {
	pod := makeTestPod("ns", "p", string(corev1.PodFailed), "CrashLoopBackOff", "back-off 10s")
	got := podPhaseMessage(pod)
	if !strings.Contains(got, "CrashLoopBackOff") {
		t.Errorf("podPhaseMessage = %q, want CrashLoopBackOff", got)
	}
}

func TestPodPhaseMessage_Terminated(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "ns"},
		Status: corev1.PodStatus{
			Phase: corev1.PodFailed,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "restore",
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", Message: "memory limit"}},
			}},
		},
	}
	got := podPhaseMessage(pod)
	if !strings.Contains(got, "OOMKilled") {
		t.Errorf("podPhaseMessage = %q, want OOMKilled", got)
	}
}

func TestPodStatusEvidence(t *testing.T) {
	pod := makeTestPod("ns", "p", string(corev1.PodPending), "ImagePullBackOff", "")
	got := podStatusEvidence(pod)
	if !strings.Contains(got, "Pending") {
		t.Errorf("podStatusEvidence = %q, want Pending", got)
	}
	if !strings.Contains(got, "ImagePullBackOff") {
		t.Errorf("podStatusEvidence = %q, want ImagePullBackOff", got)
	}
}

// Review point 1: fail-fast error is preserved, not overwritten with a timeout message.
func TestWaitForRestorePod_PodFailedErrorPreserved(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	client := fake.NewSimpleClientset(
		makePVC(ns, pvcName, string(corev1.ClaimBound), nil),
		makeTestPod(ns, podName, string(corev1.PodFailed), "Error", "exit 1"),
	)
	p := &Provisioner{k8s: client}

	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout = 200 * time.Millisecond
	waitForRestorePodRunningTo = 5 * time.Second
	defer func() {
		waitForRestorePVCTimeout = origPVC
		waitForRestorePodRunningTo = origPod
	}()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil {
		t.Fatal("waitForRestorePod: want error, got nil")
	}
	msg := err.Error()
	// The error should be the fail-fast "reached Failed" message, not the timeout message.
	if !strings.Contains(msg, "reached Failed") {
		t.Errorf("error should contain 'reached Failed', got: %s", msg)
	}
	// Should NOT contain the "not Running" timeout wrapper.
	if strings.Contains(msg, "not Running") {
		t.Errorf("error should NOT contain 'not Running' (timeout wrapper), got: %s", msg)
	}
}

// Review point 1: PVC Get error is preserved, not overwritten with "still Pending" message.
func TestWaitForRestorePod_PVCGetErrorPreserved(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	var callCount atomic.Int32
	client := fake.NewSimpleClientset()

	client.PrependReactor("get", "persistentvolumeclaims", func(a k8stesting.Action) (bool, runtime.Object, error) {
		callCount.Add(1)
		return true, nil, fmt.Errorf("connection refused")
	})

	p := &Provisioner{k8s: client}

	orig := waitForRestorePVCTimeout
	waitForRestorePVCTimeout = 200 * time.Millisecond
	defer func() { waitForRestorePVCTimeout = orig }()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil {
		t.Fatal("waitForRestorePod: want error, got nil")
	}
	msg := err.Error()
	// The error should be the Get error, not the "still Pending" timeout message.
	if strings.Contains(msg, "still Pending") {
		t.Errorf("error should NOT contain 'still Pending' (timeout wrapper), got: %s", msg)
	}
	if !strings.Contains(msg, "connection refused") {
		t.Errorf("error should contain 'connection refused', got: %s", msg)
	}
}

// Review point 2: pvcPendingDetail uses events over conditions.
func TestPvcPendingDetail_WithEvent(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	eventTime := metav1.Now()
	microTime := metav1.MicroTime{Time: eventTime.Time}
	events := &corev1.EventList{
		Items: []corev1.Event{{
			Reason:    "ProvisioningFailed",
			Message:   "failed to provision volume: provider error",
			EventTime: microTime,
		}},
	}
	got := pvcPendingDetail(pvc, events, nil)
	if !strings.Contains(got, "ProvisioningFailed") {
		t.Errorf("pvcPendingDetail = %q, want to contain event reason", got)
	}
	if !strings.Contains(got, "failed to provision volume") {
		t.Errorf("pvcPendingDetail = %q, want to contain event message", got)
	}
}

// Review point 2: pvcPendingDetail uses pod PodScheduled condition when no events.
func TestPvcPendingDetail_PodScheduledCondition(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	pod := &corev1.Pod{
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{
				Type:    corev1.PodScheduled,
				Status:  corev1.ConditionFalse,
				Reason:  "Unschedulable",
				Message: "0/3 nodes are available: 3 Insufficient cpu.",
			}},
		},
	}
	got := pvcPendingDetail(pvc, nil, pod)
	if !strings.Contains(got, "Insufficient cpu") {
		t.Errorf("pvcPendingDetail = %q, want to contain pod PodScheduled message", got)
	}
}

// Review point 2: pvcPendingDetail falls back to phase when no events, no pod.
func TestPvcPendingDetail_NoEventsNoPod(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	got := pvcPendingDetail(pvc, nil, nil)
	if !strings.Contains(got, "Pending") {
		t.Errorf("pvcPendingDetail = %q, want to contain Pending", got)
	}
}

// Review point 5: deleteLegacyHelperPod uses GracePeriodSeconds: 0.
func TestDeleteLegacyHelperPod_GracePeriodZero(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	name := "config-restore"

	client := fake.NewSimpleClientset(makeTestPod(ns, name, string(corev1.PodPending), "", ""))
	p := &Provisioner{k8s: client}

	err := p.deleteLegacyHelperPod(ctx, ns, name)
	if err != nil {
		t.Fatalf("deleteLegacyHelperPod: %v", err)
	}

	// Verify the delete action used GracePeriodSeconds: 0.
	if len(client.Actions()) == 0 {
		t.Fatal("no actions recorded")
	}
	delAction := client.Actions()[0]
	if !delAction.Matches("delete", "pods") {
		t.Fatalf("expected delete pods action, got %v", delAction)
	}
	opts := delAction.(k8stesting.DeleteAction).GetDeleteOptions()
	if opts.GracePeriodSeconds == nil || *opts.GracePeriodSeconds != 0 {
		t.Errorf("expected GracePeriodSeconds=0, got %v", opts)
	}
}

// Review point 3: hard-coded duration uses waitForRestorePodRunningTo.
func TestWaitForRestorePod_Phase2DeadlineExpiredUsesTimeout(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"
	pvcName := "test-config"
	podName := "config-restore"

	client := fake.NewSimpleClientset(
		makePVC(ns, pvcName, string(corev1.ClaimBound), nil),
		makeTestPod(ns, podName, string(corev1.PodPending), "ContainerCreating", ""),
	)
	p := &Provisioner{k8s: client}

	// Set PVC timeout to a large value so phase 1 succeeds immediately,
	// but set phase 2 timeout to 0 so it expires instantly.
	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout = 10 * time.Second
	waitForRestorePodRunningTo = 0
	defer func() {
		waitForRestorePVCTimeout = origPVC
		waitForRestorePodRunningTo = origPod
	}()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil {
		t.Fatal("waitForRestorePod: want error, got nil")
	}
	msg := err.Error()
	// The error should use the actual timeout value, not a hard-coded "2m0s".
	if strings.Contains(msg, "2m0s") {
		t.Errorf("error should not contain hard-coded '2m0s', got: %s", msg)
	}
}

// Live on k8s-03, the wait for a PVC that never bound once ended with
// "client rate limiter Wait returned an error: rate: Wait(n=1) would
// exceed context deadline": client-go's rate limiter failed the poll's own
// Get near the deadline, and the error aborted the wait. A failed Get must
// keep polling.
func TestWaitForRestorePod_TransientGetErrorsKeepPolling(t *testing.T) {
	ctx := context.Background()
	ns, pvcName, podName := "hive-test", "test-config", "config-restore"

	var pvcCalls, podCalls atomic.Int32
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "persistentvolumeclaims", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if pvcCalls.Add(1) <= 2 {
			return true, nil, fmt.Errorf("client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline")
		}
		return true, makePVC(ns, pvcName, string(corev1.ClaimBound), nil), nil
	})
	client.PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if podCalls.Add(1) <= 2 {
			return true, nil, fmt.Errorf("connection reset by peer")
		}
		return true, makeTestPod(ns, podName, string(corev1.PodRunning), "", ""), nil
	})
	p := &Provisioner{k8s: client}

	origPVC, origPod := waitForRestorePVCTimeout, waitForRestorePodRunningTo
	waitForRestorePVCTimeout, waitForRestorePodRunningTo = 20*time.Second, 20*time.Second
	defer func() { waitForRestorePVCTimeout, waitForRestorePodRunningTo = origPVC, origPod }()

	if err := p.waitForRestorePod(ctx, ns, pvcName, podName); err != nil {
		t.Fatalf("waitForRestorePod: transient Get errors should keep polling, got: %v", err)
	}
}

// A PVC that was readable but stayed Pending gets the "still Pending"
// message even when the last Get before the deadline failed.
func TestWaitForRestorePod_PendingThenGetErrorStillReportsPending(t *testing.T) {
	ctx := context.Background()
	ns, pvcName, podName := "hive-test", "test-config", "config-restore"

	var pvcCalls atomic.Int32
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "persistentvolumeclaims", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if pvcCalls.Add(1) == 1 {
			return true, makePVC(ns, pvcName, string(corev1.ClaimPending), nil), nil
		}
		if pvcCalls.Load() == 2 {
			return true, nil, fmt.Errorf("rate: Wait(n=1) would exceed context deadline")
		}
		return true, makePVC(ns, pvcName, string(corev1.ClaimPending), nil), nil
	})
	p := &Provisioner{k8s: client}

	orig := waitForRestorePVCTimeout
	waitForRestorePVCTimeout = 3 * time.Second
	defer func() { waitForRestorePVCTimeout = orig }()

	err := p.waitForRestorePod(ctx, ns, pvcName, podName)
	if err == nil || !strings.Contains(err.Error(), "still Pending") {
		t.Fatalf("want the still-Pending timeout message, got: %v", err)
	}
	if strings.Contains(err.Error(), "rate limiter") || strings.Contains(err.Error(), "rate: Wait") {
		t.Errorf("the rate-limiter error must not replace the timeout message: %v", err)
	}
}
