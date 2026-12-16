package instances

import (
	"fmt"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func findRenderedPodSpecs(t *testing.T, rendered map[string]string) map[string]corev1.PodSpec {
	t.Helper()
	result := map[string]corev1.PodSpec{}
	for name, manifest := range rendered {
		for _, raw := range strings.Split(manifest, "---") {
			doc := strings.TrimSpace(raw)
			if doc == "" {
				continue
			}
			if i := strings.Index(doc, "apiVersion:"); i >= 0 {
				doc = doc[i:]
			} else {
				continue
			}
			var meta struct {
				Kind string `json:"kind"`
			}
			if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
				t.Fatal(err)
			}
			switch meta.Kind {
			case "Deployment":
				var obj appsv1.Deployment
				if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
					t.Fatal(err)
				}
				result[name] = obj.Spec.Template.Spec
			case "StatefulSet":
				var obj appsv1.StatefulSet
				if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
					t.Fatal(err)
				}
				result[name] = obj.Spec.Template.Spec
			case "Job":
				var obj batchv1.Job
				if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
					t.Fatal(err)
				}
				result[name] = obj.Spec.Template.Spec
			}
		}
	}
	return result
}

func TestFsGroupChangePolicyOnRootMismatch(t *testing.T) {
	cases := []struct {
		name       string
		values     map[string]interface{}
		wantSuffix string
	}{
		{name: "statefulset", values: baseValues(), wantSuffix: "statefulset.yaml"},
		{name: "task job", values: func() map[string]interface{} { v := baseValues(); v["mode"] = "task"; return v }(), wantSuffix: "task-job.yaml"},
		{name: "clone job", values: func() map[string]interface{} {
			v := baseValues()
			v["cloneRepo"] = map[string]interface{}{"enabled": true, "repos": []interface{}{map[string]interface{}{"url": "git@example.com:org/repo.git"}}}
			return v
		}(), wantSuffix: "clone-job.yaml"},
		{name: "rootless buildkitd", values: buildkitValues("rootless", true), wantSuffix: "buildkitd-deployment.yaml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pods := findRenderedPodSpecs(t, renderInstanceChart(t, tc.values))
			var found bool
			for name, pod := range pods {
				if !strings.HasSuffix(name, tc.wantSuffix) {
					continue
				}
				found = true
				if pod.SecurityContext == nil || pod.SecurityContext.FSGroup == nil || *pod.SecurityContext.FSGroup != 1000 {
					t.Fatalf("pod securityContext must set fsGroup 1000: %#v", pod.SecurityContext)
				}
				if pod.SecurityContext.FSGroupChangePolicy == nil || *pod.SecurityContext.FSGroupChangePolicy != corev1.FSGroupChangeOnRootMismatch {
					t.Errorf("fsGroupChangePolicy = %v, want OnRootMismatch", pod.SecurityContext.FSGroupChangePolicy)
				}
			}
			if !found {
				t.Fatal("expected workload pod was not rendered")
			}
		})
	}
}

func TestBuildkitGCFlags(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		t.Run(isolation, func(t *testing.T) {
			values := buildkitValues(isolation, true)
			pods := findRenderedPodSpecs(t, renderInstanceChart(t, values))
			pod, ok := pods["agenthive-instance/templates/buildkitd-deployment.yaml"]
			if !ok {
				for name, p := range pods {
					if strings.HasSuffix(name, "buildkitd-deployment.yaml") {
						pod, ok = p, true
					}
				}
			}
			if !ok {
				t.Fatal("buildkitd Deployment not rendered")
			}
			args := strings.Join(pod.Containers[0].Args, "\n")
			if !strings.Contains(args, "--oci-worker-gc") || !strings.Contains(args, "--oci-worker-gc-keepstorage=1073,2147,7516") {
				t.Errorf("GC flags missing or wrong for 10Gi: %s", args)
			}
		})
	}
}

func TestBuildkitGCKeepStorageQuantitiesAndOverrides(t *testing.T) {
	cases := []struct {
		size string
		want string
	}{
		{"20Gi", "2147,4294,15032"}, {"10G", "1000,2000,7000"}, {"512Mi", "53,107,375"}, {"1Ti", "109951,219902,769658"}, {"1000000000", "100,200,700"},
	}
	for _, tc := range cases {
		t.Run(tc.size, func(t *testing.T) {
			values := buildkitValues("rootless", true)
			values["buildkit"].(map[string]interface{})["persistence"] = map[string]interface{}{"size": tc.size}
			pod := buildkitPod(t, values)
			if got := buildkitGCArg(pod); got != "--oci-worker-gc-keepstorage="+tc.want {
				t.Errorf("keep-storage arg = %q, want %q", got, tc.want)
			}
		})
	}
	values := buildkitValues("rootless", true)
	values["buildkit"].(map[string]interface{})["gc"] = map[string]interface{}{"enabled": true, "keepStorage": "1234"}
	if got := buildkitGCArg(buildkitPod(t, values)); got != "--oci-worker-gc-keepstorage=1234" {
		t.Errorf("override arg = %q", got)
	}
	values["buildkit"].(map[string]interface{})["gc"] = map[string]interface{}{"enabled": false, "keepStorage": ""}
	args := strings.Join(buildkitPod(t, values).Containers[0].Args, "\n")
	if strings.Contains(args, "--oci-worker-gc") {
		t.Errorf("GC args present when disabled: %s", args)
	}
}

func buildkitPod(t *testing.T, values map[string]interface{}) corev1.PodSpec {
	t.Helper()
	for name, pod := range findRenderedPodSpecs(t, renderInstanceChart(t, values)) {
		if strings.HasSuffix(name, "buildkitd-deployment.yaml") {
			return pod
		}
	}
	t.Fatal("buildkitd Deployment not found")
	return corev1.PodSpec{}
}

func buildkitGCArg(pod corev1.PodSpec) string {
	for _, arg := range pod.Containers[0].Args {
		if strings.HasPrefix(arg, "--oci-worker-gc-keepstorage=") {
			return arg
		}
	}
	return fmt.Sprintf("GC keep-storage arg missing: %v", pod.Containers[0].Args)
}
