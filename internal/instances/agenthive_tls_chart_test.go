package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/yaml"
)

func TestAgentHiveInternalTLSChartPorts(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enabled", false: "disabled"}[enabled], func(t *testing.T) {
			vals := map[string]any{"auth": map[string]any{"mode": "proxy", "proxy": map[string]any{"trust": "sharedSecret", "adminUsers": []any{"admin"}}, "networkPolicy": map[string]any{"enabled": true, "from": []any{map[string]any{"namespaceSelector": map[string]any{}}}}}, "tls": map[string]any{"internal": map[string]any{"enabled": enabled}}}
			rv, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "control"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := engine.Render(chart, rv)
			if err != nil {
				t.Fatal(err)
			}
			var dep appsv1.Deployment
			var svc corev1.Service
			var np networkingv1.NetworkPolicy
			for name, doc := range out {
				switch {
				case strings.HasSuffix(name, "/deployment.yaml"):
					_ = yaml.Unmarshal([]byte(doc), &dep)
				case strings.HasSuffix(name, "/service.yaml"):
					_ = yaml.Unmarshal([]byte(doc), &svc)
				case strings.HasSuffix(name, "/networkpolicy.yaml"):
					_ = yaml.Unmarshal([]byte(doc), &np)
				}
			}
			got := false
			for _, p := range dep.Spec.Template.Spec.Containers[0].Ports {
				if p.Name == "https" && p.ContainerPort == 8443 {
					got = true
				}
			}
			if got != enabled {
				t.Fatalf("deployment TLS port=%v want %v", got, enabled)
			}
			got = false
			for _, p := range svc.Spec.Ports {
				if p.Name == "https" && p.Port == 443 && p.TargetPort.StrVal == "https" {
					got = true
				}
			}
			if got != enabled {
				t.Fatalf("service TLS port=%v want %v", got, enabled)
			}
			got = false
			for _, r := range np.Spec.Ingress {
				for _, p := range r.Ports {
					if p.Port != nil && p.Port.IntVal == 8443 {
						got = true
					}
				}
			}
			if got != enabled {
				t.Fatalf("NetworkPolicy TLS port=%v want %v", got, enabled)
			}
		})
	}
}

func TestInstanceChartInternalCAForAgentTypesAndModes(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(agentType+"/"+mode, func(t *testing.T) {
				vals := buildkitValues("rootless", true)
				vals["agentType"] = agentType
				vals["mode"] = mode
				vals["agenthiveCA"] = map[string]interface{}{"enabled": true}
				if mode == "task" {
					vals["task"] = map[string]interface{}{"instructions": "test"}
				}
				out := renderInstanceChart(t, vals)
				suffix := "statefulset.yaml"
				if mode == "task" {
					suffix = "task-job.yaml"
				}
				for name, doc := range out {
					if !strings.HasSuffix(name, suffix) || strings.TrimSpace(doc) == "" {
						continue
					}
					var pod corev1.PodSpec
					if mode == "task" {
						var job batchv1.Job
						if err := yaml.Unmarshal([]byte(doc), &job); err != nil {
							t.Fatal(err)
						}
						pod = job.Spec.Template.Spec
					} else {
						var sts appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
							t.Fatal(err)
						}
						pod = sts.Spec.Template.Spec
					}
					foundVol := false
					for _, v := range pod.Volumes {
						if v.Name == "agenthive-ca" && v.ConfigMap != nil && v.ConfigMap.Name == "agenthive-ca" && v.ConfigMap.Optional != nil && *v.ConfigMap.Optional {
							foundVol = true
						}
					}
					if !foundVol {
						t.Fatal("CA volume missing or not optional")
					}
					foundAgent := false
					for _, c := range pod.Containers {
						if c.Name != "agent" {
							continue
						}
						foundAgent = true
						foundEnv, foundMount := false, false
						for _, e := range c.Env {
							if e.Name == "AGENTHIVE_CA_FILE" && e.Value == "/etc/agenthive/ca/ca.crt" {
								foundEnv = true
							}
						}
						for _, m := range c.VolumeMounts {
							if m.Name == "agenthive-ca" && m.MountPath == "/etc/agenthive/ca" && m.SubPath == "" && m.ReadOnly {
								foundMount = true
							}
						}
						if !foundEnv || !foundMount {
							t.Fatalf("agent CA env/mount missing: env=%v mount=%v", foundEnv, foundMount)
						}
					}
					if !foundAgent {
						t.Fatal("agent container missing")
					}
				}
			})
		}
	}
}

func TestInstanceChartInternalCADisabledRendersNoInjection(t *testing.T) {
	vals := buildkitValues("rootless", true)
	vals["agenthiveCA"] = map[string]interface{}{"enabled": false}
	rendered := renderInstanceChart(t, vals)
	for name, doc := range rendered {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		if strings.Contains(doc, "AGENTHIVE_CA_FILE") || strings.Contains(doc, "name: agenthive-ca") {
			t.Fatalf("CA injection rendered while disabled in %s", name)
		}
	}
}
