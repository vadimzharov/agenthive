package instances

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWorkspaceIdleClockAndHardCap(t *testing.T) {
	oldIdle, oldCap := workspaceIdleTimeout, workspaceMaxLifetime
	workspaceIdleTimeout, workspaceMaxLifetime = 30*time.Minute, 8*time.Hour
	t.Cleanup(func() { workspaceIdleTimeout, workspaceMaxLifetime = oldIdle, oldCap })
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	started := created.Add(2 * time.Hour)
	p := &Provisioner{}
	p.workspaceSessions.started = started
	spec := StoredSpec{ID: "task-id", EnvCredentialNames: []string{"env-a"}, SSHCredentialName: "ssh-a", DockerConfigCredentialNames: []string{"registry-a"}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.NewTime(created)}, Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: workspaceContainer, Ready: true}}}}
	now := started.Add(10 * time.Minute)
	status := p.workspaceStatusForPod(spec, pod, now)
	if status.Status != "open" || !status.PodReady {
		t.Fatalf("unexpected readiness: %#v", status)
	}
	if !status.IdleSince.Equal(started) {
		t.Fatalf("restart clock starts at %v, want %v", status.IdleSince, started)
	}
	if status.IdleSecondsRemaining != 1200 {
		t.Fatalf("idle time remaining = %d, want 1200", status.IdleSecondsRemaining)
	}
	if !status.ClosesAt.Equal(created.Add(8 * time.Hour)) {
		t.Fatalf("hard close time = %v", status.ClosesAt)
	}
	if strings.Join(status.Credentials.Env, ",") != "env-a" || strings.Join(status.Credentials.SSH, ",") != "ssh-a" || strings.Join(status.Credentials.Registry, ",") != "registry-a" {
		t.Fatalf("credential names missing: %#v", status.Credentials)
	}
}

func TestWorkspaceReaperIdleAndHardCap(t *testing.T) {
	oldIdle, oldCap := workspaceIdleTimeout, workspaceMaxLifetime
	workspaceIdleTimeout, workspaceMaxLifetime = 30*time.Minute, 8*time.Hour
	t.Cleanup(func() { workspaceIdleTimeout, workspaceMaxLifetime = oldIdle, oldCap })
	now := time.Now()
	makePod := func(name, id string, age time.Duration) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "hive-test", CreationTimestamp: metav1.NewTime(now.Add(-age)), Labels: map[string]string{workspaceRoleLabel: "true", "agenthive.io/instance-id": id}}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}
	}
	client := fake.NewSimpleClientset(makePod("workspace-idle-id", "idle-id", 31*time.Minute), makePod("workspace-cap-id", "cap-id", 9*time.Hour))
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	for _, id := range []string{"idle-id", "cap-id"} {
		obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentInstance", "metadata": map[string]any{"name": id, "namespace": "agenthive"}, "spec": map[string]any{"id": id, "name": id, "namespace": "hive-test", "agentType": "opencode", "mode": "task"}}}
		if _, err := dyn.Resource(agentInstanceGVR).Namespace("agenthive").Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	p := &Provisioner{k8s: client, store: NewStore(client, dyn, "agenthive")}
	p.AttachWorkspaceExec("cap-id") // The hard cap applies even to attached shells.
	if err := p.reapWorkspaces(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"workspace-idle-id", "workspace-cap-id"} {
		if _, err := client.CoreV1().Pods("hive-test").Get(context.Background(), name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Errorf("pod %q was not reaped: %v", name, err)
		}
	}
}

func TestWorkspaceSSHAndGitEnvironmentMatchesTaskJob(t *testing.T) {
	env := workspaceEnvironment(workspaceToolsRoot, workspaceToolsPath)
	gotEnv := map[string]string{}
	for _, e := range env {
		gotEnv[e.Name] = e.Value
	}
	if gotEnv["HOME"] != "/home/agent" || gotEnv["GIT_CONFIG_GLOBAL"] != "/home/agent/.config/opencode/.gitconfig" {
		t.Fatalf("unexpected writable git home: %#v", gotEnv)
	}
	if gotEnv["PATH"] != workspaceToolsPath || strings.Contains(gotEnv["PATH"], "/opt/agent-tools/root/") {
		t.Fatalf("workspace PATH does not point at the helper image toolbox: %q", gotEnv["PATH"])
	}
	if gotEnv["LD_LIBRARY_PATH"] != workspaceToolsRoot+"/lib:"+workspaceToolsRoot+"/usr/lib" {
		t.Fatalf("unexpected toolbox library path: %q", gotEnv["LD_LIBRARY_PATH"])
	}
	if gotEnv["TERMINFO_DIRS"] != workspaceToolsRoot+"/etc/terminfo:"+workspaceToolsRoot+"/usr/share/terminfo" {
		t.Fatalf("unexpected terminfo path: %q", gotEnv["TERMINFO_DIRS"])
	}
	if !strings.Contains(workspacePrepareCommand, "safe.directory '*'") {
		t.Fatal("workspace does not configure the task's safe.directory wildcard")
	}
	if !strings.Contains(workspacePrepareCommand, "/home/agent/.profile") || !strings.Contains(workspacePrepareCommand, "/home/agent/.bash_profile") || !strings.Contains(workspacePrepareCommand, `"$PATH"`) || !strings.Contains(workspacePrepareCommand, `"$TERMINFO_DIRS"`) {
		t.Fatal("workspace login profiles do not preserve the toolbox PATH and terminfo settings")
	}
	init := workspaceInitContainers("tools:test", &StoredSpec{SSHCredentialName: "ssh-a"})
	if len(init) != 1 || init[0].Name != "ssh-stage" {
		t.Fatalf("ssh staging container missing: %#v", init)
	}
	if !strings.Contains(strings.Join(init[0].Command, " "), "/home/agent/.ssh") {
		t.Fatal("SSH key is not staged into the helper home")
	}
	if init[0].SecurityContext == nil || init[0].SecurityContext.RunAsUser == nil || *init[0].SecurityContext.RunAsUser != 1000 {
		t.Fatal("SSH stage must run as uid 1000")
	}
	chart, err := os.ReadFile("../../charts/agenthive-instance/templates/task-job.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(chart)
	for _, want := range []string{"/home/opencode/.ssh", "GIT_CONFIG_GLOBAL"} {
		if !strings.Contains(text, want) {
			t.Fatalf("task Job no longer has expected SSH/git setup %q", want)
		}
	}
	entrypoint, err := os.ReadFile("../../charts/agenthive-instance/files/opencode-entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(entrypoint), "safe.directory") {
		t.Fatal("task entrypoint no longer configures git safe.directory")
	}
}

func TestWorkspacePasswdAndGroupMounts(t *testing.T) {
	mounts := workspaceIdentityMounts()
	if len(mounts) != 2 || mounts[0].MountPath != "/etc/passwd" || mounts[0].SubPath != "passwd" || mounts[1].MountPath != "/etc/group" || mounts[1].SubPath != "group" {
		t.Fatalf("identity file mounts = %#v", mounts)
	}
	for _, m := range mounts {
		if m.Name != "passwd" || !m.ReadOnly {
			t.Fatalf("identity mount must use read-only passwd volume: %#v", m)
		}
	}
}

func TestWorkspaceReopenResetsIdleClock(t *testing.T) {
	var sessions workspaceSessions
	opened := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	sessions.reset("task-id", opened)
	closed := opened.Add(40 * time.Minute)
	sessions.delete("task-id")
	reopened := closed
	sessions.reset("task-id", reopened)
	if got := sessions.get("task-id", opened); !got.Equal(reopened) {
		t.Fatalf("reopened idle clock = %v, want %v", got, reopened)
	}
	if elapsed := reopened.Add(time.Minute).Sub(sessions.get("task-id", opened)); elapsed >= workspaceIdleTimeout {
		t.Fatalf("one minute after reopen unexpectedly expired: elapsed %v", elapsed)
	}
}

func TestWorkspaceReaperSkipsSpoofedPodWithoutInstance(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	spoof := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "workspace-spoof-id", Namespace: "other-namespace", CreationTimestamp: metav1.NewTime(now.Add(-time.Hour)), Labels: map[string]string{workspaceRoleLabel: "true", "agenthive.io/instance-id": "spoof-id"}}}
	kube := fake.NewSimpleClientset(spoof)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	p := &Provisioner{k8s: kube, store: NewStore(kube, dyn, "agenthive")}
	if err := p.reapWorkspaces(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := kube.CoreV1().Pods(spoof.Namespace).Get(ctx, spoof.Name, metav1.GetOptions{}); err != nil {
		t.Fatalf("spoofed pod should be skipped: %v", err)
	}
}

type namedCreds struct{ fakeCredKinds }

func (n namedCreds) CredentialByID(_ context.Context, id string) (CredentialMetadata, bool, error) {
	names := map[string]string{"env1": "llm-keys", "ssh1": "deploy-key", "reg1": "harbor-push"}
	name, ok := names[id]
	return CredentialMetadata{ID: id, Name: name}, ok, nil
}

// Credentials attached by ID store no names (create with envCredentialIds);
// the workspace status must still show them by name.
func TestWorkspaceCredentialNamesResolvedFromIDs(t *testing.T) {
	p := &Provisioner{creds: namedCreds{}}
	spec := p.withCredentialNames(context.Background(), StoredSpec{
		EnvCredentialIDs:          []string{"env1", "gone"},
		SSHCredentialID:           "ssh1",
		DockerConfigCredentialIDs: []string{"reg1"},
	})
	got := workspaceCredentialNames(spec)
	if strings.Join(got.Env, ",") != "llm-keys" || strings.Join(got.SSH, ",") != "deploy-key" || strings.Join(got.Registry, ",") != "harbor-push" {
		t.Fatalf("credential names = %#v", got)
	}
	// Stored names (legacy name-based attachment) are kept as they are.
	legacy := p.withCredentialNames(context.Background(), StoredSpec{EnvCredentialNames: []string{"old-name"}})
	if strings.Join(legacy.EnvCredentialNames, ",") != "old-name" {
		t.Fatalf("legacy names = %#v", legacy.EnvCredentialNames)
	}
}
