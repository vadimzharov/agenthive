package podadditions

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func renderOpencodeIDE(t *testing.T, stage bool) *appsv1.StatefulSet {
	t.Helper()
	input := renderChart(t, "opencode", "persistent", nil)
	ide := corev1.Container{Name: "code-server", Image: "example/ide", Args: []string{"--bind-addr", "0.0.0.0:8080", "/workspace"}, Env: []corev1.EnvVar{{Name: "PASSWORD", Value: "ide-secret"}}, SecurityContext: restrictedSecurityContext(), VolumeMounts: []corev1.VolumeMount{{Name: "code-server-data", MountPath: "/home/coder/.local/share/code-server"}}}
	add := Addition{Name: "code-server", PodAdditions: PodAdditions{InheritAgentContainer: true, StageOpencodeForIDE: stage, Sidecars: []corev1.Container{ide}, Volumes: []corev1.Volume{{Name: "code-server-data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}}}
	output, err := NewPostRenderer("hive-test", "restricted", []Addition{add}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range parseObjects(t, output.Bytes()) {
		if obj.GetKind() == "StatefulSet" && obj.GetLabels()[roleLabel] == agentRole {
			var st appsv1.StatefulSet
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &st); err != nil {
				t.Fatal(err)
			}
			return &st
		}
	}
	t.Fatal("agent StatefulSet missing")
	return nil
}

func containerNamed(cs []corev1.Container, name string) *corev1.Container {
	for i := range cs {
		if cs[i].Name == name {
			return &cs[i]
		}
	}
	return nil
}

func TestOpencodeIDEStagesBinaryAndWrapper(t *testing.T) {
	st := renderOpencodeIDE(t, true)
	spec := st.Spec.Template.Spec
	agent := containerNamed(spec.Containers, "agent")
	ide := containerNamed(spec.Containers, "code-server")
	stage := containerNamed(spec.InitContainers, opencodeIDEContainer)
	if agent == nil || ide == nil || stage == nil {
		t.Fatalf("agent=%v ide=%v stage init container=%v", agent != nil, ide != nil, stage != nil)
	}
	if stage.Image != agent.Image || stage.ImagePullPolicy != agent.ImagePullPolicy {
		t.Errorf("stage image = %q (%s), want the agent's %q (%s)", stage.Image, stage.ImagePullPolicy, agent.Image, agent.ImagePullPolicy)
	}
	if len(stage.Command) != 3 || stage.Command[0] != "/bin/sh" || stage.Command[1] != "-c" || stage.Command[2] != opencodeIDEStageScript {
		t.Errorf("stage command = %q", stage.Command)
	}
	if envValue(stage.Env, "OPENCODE_IDE_WRAPPER") != opencodeIDEWrapperScript {
		t.Error("stage container doesn't carry the wrapper")
	}
	if stage.SecurityContext == nil || stage.SecurityContext.AllowPrivilegeEscalation == nil || *stage.SecurityContext.AllowPrivilegeEscalation {
		t.Errorf("stage security context = %+v, want the agent's", stage.SecurityContext)
	}
	if len(stage.VolumeMounts) != 1 || stage.VolumeMounts[0].Name != opencodeIDEVolume || stage.VolumeMounts[0].ReadOnly {
		t.Errorf("stage mounts = %+v", stage.VolumeMounts)
	}
	var vol *corev1.Volume
	for i := range spec.Volumes {
		if spec.Volumes[i].Name == opencodeIDEVolume {
			vol = &spec.Volumes[i]
		}
	}
	if vol == nil || vol.EmptyDir == nil || vol.EmptyDir.SizeLimit == nil || vol.EmptyDir.SizeLimit.String() != "512Mi" {
		t.Fatalf("staging volume = %+v", vol)
	}
	mounted := false
	for _, m := range ide.VolumeMounts {
		if m.Name == opencodeIDEVolume {
			mounted = m.MountPath == opencodeIDEDir && m.ReadOnly
		}
	}
	if !mounted {
		t.Errorf("IDE mounts = %+v, want %s read-only at %s", ide.VolumeMounts, opencodeIDEVolume, opencodeIDEDir)
	}
	for _, name := range []string{"PATH", "AGENTHIVE_PATH"} {
		got := envValue(ide.Env, name)
		if !strings.HasPrefix(got, opencodeIDEDir+"/bin:") || strings.TrimPrefix(got, opencodeIDEDir+"/bin:") != envValue(agent.Env, name) {
			t.Errorf("IDE %s = %q, want the wrapper dir before the agent's %q", name, got, envValue(agent.Env, name))
		}
	}
	if got := envValue(ide.Env, "AGENTHIVE_OPENCODE_URL"); got != "http://127.0.0.1:4096" {
		t.Errorf("AGENTHIVE_OPENCODE_URL = %q", got)
	}
	if got := envValue(ide.Env, "AGENTHIVE_OPENCODE_IMAGE"); got != agent.Image {
		t.Errorf("AGENTHIVE_OPENCODE_IMAGE = %q, want %q", got, agent.Image)
	}
	// The server password reaches the IDE through the inherited envFrom.
	if len(ide.EnvFrom) < len(agent.EnvFrom) {
		t.Errorf("IDE envFrom = %+v, want the agent's %+v", ide.EnvFrom, agent.EnvFrom)
	}
	// Still one opencode server: only the agent container runs one.
	for _, c := range append(append([]corev1.Container{}, spec.Containers...), spec.InitContainers...) {
		if c.Name != "agent" && strings.Contains(strings.Join(append(c.Command, c.Args...), " "), "opencode web") {
			t.Errorf("container %s starts an opencode server", c.Name)
		}
	}
}

func TestOpencodeIDEStagingOffAddsNothing(t *testing.T) {
	st := renderOpencodeIDE(t, false)
	spec := st.Spec.Template.Spec
	if containerNamed(spec.InitContainers, opencodeIDEContainer) != nil {
		t.Error("stage init container rendered with staging off")
	}
	for _, v := range spec.Volumes {
		if v.Name == opencodeIDEVolume {
			t.Error("staging volume rendered with staging off")
		}
	}
	ide := containerNamed(spec.Containers, "code-server")
	if strings.Contains(envValue(ide.Env, "PATH"), opencodeIDEDir) || hasEnv(ide.Env, "AGENTHIVE_OPENCODE_URL") {
		t.Error("IDE env changed with staging off")
	}
}

// writeScript writes an executable shell script.
func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func runSh(t *testing.T, script string, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{"-c", script, "sh"}, args...)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

func TestOpencodeIDEWrapperMapsSubcommands(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A fake opencode that prints its arguments.
	writeScript(t, filepath.Join(dir, "bin", "opencode-real"), `if [ "$1" = "--version" ]; then echo "opencode 1.19.6"; else echo "args: $*"; fi`+"\n")
	env := []string{"PATH=/usr/bin:/bin", "OPENCODE_IDE_DIR=" + dir, "AGENTHIVE_OPENCODE_URL=http://127.0.0.1:4096"}
	for _, version := range []string{"opencode 1.19.6", "v1.19.6"} {
		writeScript(t, filepath.Join(dir, "bin", "opencode-real"), `if [ "$1" = "--version" ]; then echo "`+version+`"; else echo "args: $*"; fi`+"\n")
		out, code := runSh(t, opencodeIDEWrapperScript, env, "run", "fix the tests")
		if code != 0 || out != "args: run --attach http://127.0.0.1:4096 fix the tests\n" {
			t.Errorf("v1 output %q: exit %d, %q", version, code, out)
		}
	}
	for _, version := range []string{"opencode 2.1.0", "opencode 2.11.3", "2.1.0", "2.11.3"} {
		writeScript(t, filepath.Join(dir, "bin", "opencode-real"), `if [ "$1" = "--version" ]; then echo "`+version+`"; else echo "args: $*"; fi`+"\n")
		out, code := runSh(t, opencodeIDEWrapperScript, env, "run", "fix the tests")
		if code != 0 || out != "args: run --server http://127.0.0.1:4096 fix the tests\n" {
			t.Errorf("v2 output %q: exit %d, %q", version, code, out)
		}
	}
	writeScript(t, filepath.Join(dir, "bin", "opencode-real"), `if [ "$1" = "--version" ]; then echo "opencode 1.19.6"; else echo "args: $*"; fi`+"\n")
	for _, tc := range []struct {
		args []string
		want string
		code int
	}{
		{nil, "args: attach http://127.0.0.1:4096\n", 0},
		{[]string{"attach"}, "args: attach http://127.0.0.1:4096\n", 0},
		{[]string{"attach", "--session", "ses_1"}, "args: attach http://127.0.0.1:4096 --session ses_1\n", 0},
		{[]string{"attach", "--continue"}, "args: attach http://127.0.0.1:4096 --continue\n", 0},
		{[]string{"attach", "http://other:1"}, "args: attach http://other:1\n", 0},
		{[]string{"run", "fix the tests"}, "args: run --attach http://127.0.0.1:4096 fix the tests\n", 0},
		{[]string{"run", "--attach=http://x:1", "hi"}, "args: run --attach=http://x:1 hi\n", 0},
		{[]string{"--version"}, "opencode 1.19.6\n", 0},
		{[]string{"session", "list"}, "args: session list\n", 0},
		{[]string{"models"}, "args: models\n", 0},
		{[]string{"serve"}, "", 2},
		{[]string{"web"}, "", 2},
		{[]string{"--model", "x"}, "", 2},
		{[]string{"/workspace"}, "", 2},
	} {
		out, code := runSh(t, opencodeIDEWrapperScript, env, tc.args...)
		if code != tc.code || (tc.want != "" && out != tc.want) {
			t.Errorf("opencode %q: exit %d, output %q; want exit %d, %q", tc.args, code, out, tc.code, tc.want)
		}
		if tc.code == 2 && !strings.Contains(out, "second opencode server") {
			t.Errorf("opencode %q: refusal message missing: %q", tc.args, out)
		}
	}
	for _, version := range []string{"opencode v2.6.7", "unknown"} {
		body := `if [ "$1" = "--version" ]; then echo "` + version + `"; else echo "args: $*"; fi` + "\n"
		writeScript(t, filepath.Join(dir, "bin", "opencode-real"), body)
		out, code := runSh(t, opencodeIDEWrapperScript, env)
		if code != 0 || out != "args: --server http://127.0.0.1:4096\n" {
			t.Errorf("version %q: exit %d, output %q", version, code, out)
		}
	}
	writeScript(t, filepath.Join(dir, "bin", "opencode-real"), `if [ "$1" = "--version" ]; then echo "opencode 2.6.7"; else echo "args: $*"; fi`+"\n")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "args: --server http://127.0.0.1:4096\n"},
		{[]string{"attach", "http://other:1"}, "args: --server http://other:1\n"},
		{[]string{"attach", "--session", "ses_1"}, "args: --server http://127.0.0.1:4096 --session ses_1\n"},
		{[]string{"attach", "--continue"}, "args: --server http://127.0.0.1:4096 --continue\n"},
		{[]string{"run", "fix the tests"}, "args: run --server http://127.0.0.1:4096 fix the tests\n"},
		{[]string{"run", "--server", "http://other:1", "hi"}, "args: run --server http://other:1 hi\n"},
	} {
		out, code := runSh(t, opencodeIDEWrapperScript, env, tc.args...)
		if code != 0 || out != tc.want {
			t.Errorf("v2 opencode %q: exit %d, output %q; want %q", tc.args, code, out, tc.want)
		}
	}
}

func TestOpencodeIDEWrapperWithoutUsableBinary(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	dir := t.TempDir()
	env := []string{"PATH=/usr/bin:/bin", "OPENCODE_IDE_DIR=" + dir, "AGENTHIVE_OPENCODE_IMAGE=example/agent:1"}
	if err := os.WriteFile(filepath.Join(dir, "reason"), []byte("opencode is a script, not a standalone binary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := runSh(t, opencodeIDEWrapperScript, env)
	if code != 1 || !strings.Contains(out, "opencode isn't available in the IDE: the agent image example/agent:1 has no compatible opencode binary (opencode is a script, not a standalone binary)") {
		t.Errorf("no binary: exit %d, %q", code, out)
	}
	// A staged binary that doesn't run here.
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(dir, "bin", "opencode-real"), "exit 127\n")
	out, code = runSh(t, opencodeIDEWrapperScript, env)
	if code != 1 || !strings.Contains(out, "doesn't run in this container") {
		t.Errorf("broken binary: exit %d, %q", code, out)
	}
}

func TestOpencodeIDEStageAlwaysExitsZero(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	elf, err := filepath.EvalSymlinks(sh)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, path string)
		reason string
		staged bool
	}{
		{"missing", func(t *testing.T, path string) {}, "opencode not found on PATH", false},
		{"script", func(t *testing.T, path string) { writeScript(t, filepath.Join(path, "opencode"), "exec node x\n") }, "opencode is a script, not a standalone binary", false},
		{"binary", func(t *testing.T, path string) {
			if err := os.Symlink(elf, filepath.Join(path, "opencode")); err != nil {
				t.Fatal(err)
			}
		}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, path := t.TempDir(), t.TempDir()
			tc.setup(t, path)
			env := []string{"PATH=" + path + ":/usr/bin:/bin", "OPENCODE_IDE_DIR=" + dir, "OPENCODE_IDE_WRAPPER=" + opencodeIDEWrapperScript}
			if out, code := runSh(t, opencodeIDEStageScript, env); code != 0 {
				t.Fatalf("stage exit %d: %s", code, out)
			}
			wrapper, err := os.ReadFile(filepath.Join(dir, "bin", "opencode"))
			if err != nil || strings.TrimSpace(string(wrapper)) != strings.TrimSpace(opencodeIDEWrapperScript) {
				t.Errorf("wrapper not staged: %v", err)
			}
			reason, _ := os.ReadFile(filepath.Join(dir, "reason"))
			if strings.TrimSpace(string(reason)) != tc.reason {
				t.Errorf("reason = %q, want %q", reason, tc.reason)
			}
			_, err = os.Stat(filepath.Join(dir, "bin", "opencode-real"))
			if (err == nil) != tc.staged {
				t.Errorf("opencode-real staged = %v, want %v", err == nil, tc.staged)
			}
		})
	}
}
