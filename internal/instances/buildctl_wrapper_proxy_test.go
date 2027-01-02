package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestRenderedBuildctlWrapperForwardsProxyBuildArgs(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage":    map[string]any{"repository": "example/runtime", "tag": "test"},
		"buildkit":        map[string]any{"enabled": true, "namespace": "hive-test"},
		"egressProxy":     map[string]any{"enabled": true, "url": "http://proxy with space:3128", "noProxy": []any{".svc", "localhost"}},
		"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
	}, chartutil.ReleaseOptions{Name: "proxy-buildctl", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var script string
	for name, doc := range rendered {
		if !strings.HasSuffix(name, "templates/buildctl-wrapper-configmap.yaml") {
			continue
		}
		var configMap corev1.ConfigMap
		if err := yaml.Unmarshal([]byte(doc), &configMap); err != nil {
			t.Fatal(err)
		}
		script = configMap.Data["buildctl"]
	}
	if script == "" {
		t.Fatal("rendered buildctl wrapper missing")
	}
	tmp := t.TempDir()
	fakeDir := filepath.Join(tmp, "fake")
	if err := os.Mkdir(fakeDir, 0700); err != nil {
		t.Fatal(err)
	}
	argsPath := filepath.Join(tmp, "args")
	wrapper := filepath.Join(tmp, "wrapper")
	fakeBuildctl := filepath.Join(fakeDir, "buildctl")
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeBuildctl, []byte(`#!/bin/sh
printf '<%s>\n' "$@" > "$CALL_ARGS"
`), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + fakeDir + ":/usr/bin:/bin", "CALL_ARGS=" + argsPath, "HTTP_PROXY=http://proxy with space:3128", "HTTPS_PROXY=http://proxy with space:3128", "NO_PROXY=.svc,localhost", "http_proxy=http://proxy with space:3128", "https_proxy=http://proxy with space:3128", "no_proxy=.svc,localhost", "BUILDKIT_TLS_DIR=/tmp/tls dir"}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(wrapper, args...)
		cmd.Env = env
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("wrapper failed: %v: %s", err, output)
		}
		data, err := os.ReadFile(argsPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	got := run("--addr", "tcp://buildkit:1234", "build")
	for _, want := range []string{"<--tlsdir>", "<build>", "<build-arg:HTTP_PROXY=http://proxy with space:3128>", "<build-arg:HTTPS_PROXY=http://proxy with space:3128>", "<build-arg:NO_PROXY=.svc,localhost>", "<build-arg:http_proxy=http://proxy with space:3128>", "<build-arg:https_proxy=http://proxy with space:3128>", "<build-arg:no_proxy=.svc,localhost>"} {
		if !strings.Contains(got, want) {
			t.Errorf("wrapper args missing %q: %q", want, got)
		}
	}
	got = run("du")
	if strings.Contains(got, "build-arg:") {
		t.Fatalf("du received proxy build args: %q", got)
	}
	got = run("--addr", "tcp://buildkit:1234", "build", "--opt", "build-arg:HTTP_PROXY=caller value")
	if !strings.Contains(got, "<build-arg:HTTP_PROXY=caller value>") || strings.Count(got, "<build-arg:HTTP_PROXY=") != 1 {
		t.Fatalf("caller build arg was not preserved: %q", got)
	}
}
