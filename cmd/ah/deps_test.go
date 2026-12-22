package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNoKubernetesOrHelmDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(dep, "k8s.io/") || strings.HasPrefix(dep, "sigs.k8s.io/") || strings.HasPrefix(dep, "helm.sh/") {
			t.Errorf("forbidden dependency: %s", dep)
		}
	}
}
