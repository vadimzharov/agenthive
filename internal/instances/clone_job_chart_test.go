package instances

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

func TestCloneJobCarriesCloneDeadline(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage":     map[string]any{"repository": "example/agent-runtime", "tag": "test"},
		"imagePullSecrets": []any{map[string]any{"name": "clone-pull-credential"}},
		"buildkit":         map[string]any{"enabled": false},
		"cloneRepo": map[string]any{
			"enabled": true,
			"repos":   []any{map[string]any{"url": "https://example.com/repo.git"}},
		},
	}, chartutil.ReleaseOptions{Name: "clone-test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	for name, document := range rendered {
		if !strings.HasSuffix(name, "templates/clone-job.yaml") {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(document), &job); err != nil {
			t.Fatal(err)
		}
		if got := job.Spec.Template.Spec.ImagePullSecrets; len(got) != 1 || got[0].Name != "clone-pull-credential" {
			t.Fatalf("clone Job imagePullSecrets = %#v", got)
		}
		var script string
		for _, container := range job.Spec.Template.Spec.Containers {
			if container.Name == "clone" && len(container.Args) > 0 {
				script = container.Args[0]
			}
		}
		if !strings.Contains(script, "deadline=$(( $(date +%s) + 600 ))") || !strings.Contains(script, `timeout "$remaining" git clone`) {
			t.Fatalf("rendered clone script does not carry the configured deadline: %q", script)
		}
		return
	}
	t.Fatal("rendered clone Job not found")
}

func TestCloneProxyCommandUsesHelperAndKeepsHostKeyOptions(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage":    map[string]any{"repository": "example/agent-runtime", "tag": "test"},
		"buildkit":        map[string]any{"enabled": false},
		"sshSecretName":   "ssh-secret",
		"egressProxy":     map[string]any{"enabled": true, "url": "http://proxy:3128", "noProxy": []any{".svc"}},
		"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
		"cloneRepo":       map[string]any{"enabled": true, "repos": []any{map[string]any{"url": "ssh://git@example.org/team/repo.git"}}},
	}, chartutil.ReleaseOptions{Name: "clone-proxy-test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var script string
	for name, document := range rendered {
		if !strings.HasSuffix(name, "templates/clone-job.yaml") {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(document), &job); err != nil {
			t.Fatal(err)
		}
		for _, container := range job.Spec.Template.Spec.Containers {
			if container.Name == "clone" {
				script = container.Args[0]
			}
		}
	}
	if script == "" {
		t.Fatal("rendered clone script missing")
	}
	tmp := t.TempDir()
	script = strings.ReplaceAll(script, "/workspace", tmp+"/workspace")
	sshDir := tmp + "/credential"
	script = strings.ReplaceAll(script, "/etc/opencode-secrets/ssh", sshDir)
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sshDir+"/id_ed25519", []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sshDir+"/known_hosts", []byte("example.org ssh-ed25519 test"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := tmp + "/bin"
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	record := tmp + "/ssh-args"
	fakeSSH := `#!/bin/sh
printf '%s\n' "$@" > "$SSH_ARGS_FILE"
exit 0
`
	fakeGit := `#!/bin/sh
eval "$GIT_SSH_COMMAND example.org 22"
exit 1
`
	for name, data := range map[string]string{"ssh": fakeSSH, "git": fakeGit} {
		if err := os.WriteFile(bin+"/"+name, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = tmp
	cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "SSH_ARGS_FILE=" + record, "SSH_CREDENTIAL_DIR=" + sshDir, "REPO_COUNT=1", "REPO_0_URL=ssh://git@example.org/team/repo.git", "REPO_0_REF=", "REPO_0_DIR="}
	output, runErr := cmd.CombinedOutput() // fake git intentionally fails after exercising ProxyCommand
	if runErr == nil {
		t.Fatal("fake git unexpectedly succeeded")
	}
	if len(output) > 0 {
		t.Logf("clone script output: %s", output)
	}
	args, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("fake ssh was not called: %v", err)
	}
	got := string(args)
	for _, want := range []string{"-i\n/tmp/ssh/id_ed25519", "UserKnownHostsFile=/tmp/ssh/known_hosts", "ProxyCommand=/opt/agenthive/cli/ah proxy-connect %h %p", "example.org\n22"} {
		if !strings.Contains(got, want) {
			t.Errorf("fake ssh args missing %q: %q", want, got)
		}
	}
}
