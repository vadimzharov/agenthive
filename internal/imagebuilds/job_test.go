package imagebuilds

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/internal/credentials"
)

func TestResolveBaseToolboxSources(t *testing.T) {
	tests := []struct {
		name string
		base BaseToolbox
		want string
	}{
		{"builtin", BaseToolbox{Source: BaseToolboxBuiltin}, "catalog/default:stable"},
		{"catalog", BaseToolbox{Source: BaseToolboxCatalog, CatalogEntry: "custom"}, "registry.example/custom:latest"},
		{"image", BaseToolbox{Source: BaseToolboxImage, Image: "other.example/tools:v2"}, "other.example/tools:v2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveBaseToolbox(tc.base, "catalog/default:stable", map[string]string{"custom": "registry.example/custom:latest"})
			if err != nil || got != tc.want {
				t.Fatalf("ResolveBaseToolbox = %q, %v", got, err)
			}
		})
	}
}

func TestBuildJobObjectsTypedSecurityResourcesAndMounts(t *testing.T) {
	in := JobInput{Build: BuildRecord{ID: "b-1", Recipe: "extend-toolbox", Tag: "extend-toolbox-20261211-1200", JobName: "image-build-b-1"}, Recipe: Recipe{Name: "extend-toolbox", Description: "extend", Repository: "tools", Dockerfile: "FROM ${TOOLBOX_IMAGE}\nRUN echo ok", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}, BuildTarget: "registry.example/team", BaseImage: "registry.example/base:1", DockerConfigJSON: `{"auths":{"registry.example":{}}}`, BuildKitImage: "registry.example/buildkit:configured", UserNamespace: boolPtr(true)}
	job, cm, secret, err := BuildJobObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 || job.Spec.TTLSecondsAfterFinished == nil || *job.Spec.TTLSecondsAfterFinished != 86400 {
		t.Fatalf("job retention/retry = %#v", job.Spec)
	}
	pod := job.Spec.Template
	if pod.Spec.NodeSelector["kubernetes.io/arch"] != runtime.GOARCH {
		t.Fatalf("nodeSelector = %#v", pod.Spec.NodeSelector)
	}
	c := pod.Spec.Containers[0]
	if c.Image != "registry.example/buildkit:configured-rootless" || len(pod.Spec.InitContainers) != 0 {
		t.Fatalf("buildkit image = %q, init containers = %#v", c.Image, pod.Spec.InitContainers)
	}
	if c.SecurityContext.RunAsUser == nil || *c.SecurityContext.RunAsUser != 1000 || c.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeUnconfined || c.SecurityContext.AppArmorProfile.Type != corev1.AppArmorProfileTypeUnconfined {
		t.Fatalf("security context = %#v", c.SecurityContext)
	}
	if pod.Annotations["container.apparmor.security.beta.kubernetes.io/buildkit"] != "unconfined" {
		t.Fatalf("annotations = %#v", pod.Annotations)
	}
	if c.TerminationMessagePath != "/dev/termination-log" || c.TerminationMessagePolicy != corev1.TerminationMessageFallbackToLogsOnError || !strings.Contains(c.Command[2], "--metadata-file=/tmp/build-metadata.json") || !strings.Contains(c.Command[2], `"containerimage.digest"[[:space:]]*:`) {
		t.Fatalf("termination output command = %#v", c.Command)
	}
	if !strings.Contains(c.Command[2], "--opt=build-arg:TOOLBOX_IMAGE=registry.example/base:1") {
		t.Fatalf("build command = %#v", c.Command)
	}
	if !strings.Contains(c.Command[2], "type=image,name=registry.example/team/tools:extend-toolbox-20261211-1200,push=true") {
		t.Fatalf("output command = %#v", c.Command)
	}
	if c.Env[0].Name != "DOCKER_CONFIG" || c.Env[0].Value != "/etc/buildkit-docker" {
		t.Fatalf("env = %#v", c.Env)
	}
	if len(pod.Spec.Containers) != 1 || pod.Spec.HostUsers == nil || *pod.Spec.HostUsers {
		t.Fatalf("pod spec does not enable user namespaces: %#v", pod.Spec)
	}
	if envHas(c.Env, "BUILDKITD_FLAGS", "--oci-worker-no-process-sandbox --root=/var/lib/buildkit") || envHas(c.Env, "HOME", "/var/lib/buildkit") || envHas(c.Env, "XDG_RUNTIME_DIR", "/run/user/1000") {
		t.Fatalf("unexpected daemonless rootless workarounds: %#v", c.Env)
	}
	if !strings.Contains(c.Command[2], "rootlesskit buildkitd --addr=unix:///run/buildkit/buildkitd.sock --root=/var/lib/buildkit --oci-worker-no-process-sandbox") || !strings.Contains(c.Command[2], "buildctl --addr unix:///run/buildkit/buildkitd.sock") || strings.Contains(c.Command[2], "unshare") || strings.Contains(c.Command[2], "newuidmap") || strings.Contains(c.Command[2], "buildctl-daemonless.sh") {
		t.Fatalf("command must run the rootless BuildKit daemon and client: %s", c.Command[2])
	}
	if len(c.VolumeMounts) != 6 || c.VolumeMounts[2].MountPath != "/var/lib/buildkit" || c.VolumeMounts[3].MountPath != "/run/buildkit" || c.VolumeMounts[4].MountPath != "/etc/subuid" || c.VolumeMounts[5].MountPath != "/etc/subgid" {
		t.Fatalf("mounts = %#v", c.VolumeMounts)
	}
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == "docker-config" {
			if volume.Secret == nil || len(volume.Secret.Items) != 1 || volume.Secret.Items[0].Key != corev1.DockerConfigJsonKey || volume.Secret.Items[0].Path != "config.json" {
				t.Fatalf("Docker config volume must project config.json for DOCKER_CONFIG: %#v", volume)
			}
		}
		if volume.Name == "subuid" || volume.Name == "subgid" {
			if volume.ConfigMap == nil || volume.ConfigMap.Name != BuildSubIDConfigMap {
				t.Fatalf("subordinate ID volume = %#v", volume)
			}
		}
	}
	for _, name := range []string{"buildkit-state", "buildkit-socket"} {
		found := false
		for _, volume := range pod.Spec.Volumes {
			if volume.Name == name && volume.EmptyDir != nil && volume.EmptyDir.SizeLimit != nil {
				found = true
			}
		}
		if !found {
			t.Errorf("missing bounded writable volume %q: %#v", name, pod.Spec.Volumes)
		}
	}
	if cm.Data["Dockerfile"] != in.Recipe.Dockerfile || secret.Type != corev1.SecretTypeDockerConfigJson {
		t.Fatalf("configmap/secret = %#v %#v", cm, secret.Type)
	}
	for name, want := range map[corev1.ResourceName]string{corev1.ResourceCPU: "500m", corev1.ResourceMemory: "1Gi", corev1.ResourceEphemeralStorage: "5Gi"} {
		q := c.Resources.Requests[name]
		if q.String() != want {
			t.Errorf("request %s=%s", name, q.String())
		}
	}
	for name, want := range map[corev1.ResourceName]string{corev1.ResourceCPU: "2", corev1.ResourceMemory: "4Gi", corev1.ResourceEphemeralStorage: "20Gi"} {
		q := c.Resources.Limits[name]
		if q.String() != want {
			t.Errorf("limit %s=%s", name, q.String())
		}
	}
}

func TestBuildJobObjectsWithoutUserNamespace(t *testing.T) {
	job, _, _, err := BuildJobObjects(JobInput{
		Build:            BuildRecord{ID: "b-off", Recipe: "simple", Tag: "simple-off", JobName: "image-build-off"},
		Recipe:           Recipe{Name: "simple", Description: "simple", Repository: "tools", Dockerfile: "FROM alpine"},
		BuildTarget:      "registry.example/team",
		DockerConfigJSON: `{"auths":{}}`,
		UserNamespace:    boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	pod := job.Spec.Template.Spec
	if pod.HostUsers != nil {
		t.Fatalf("hostUsers = %v, want unset", *pod.HostUsers)
	}
	for _, volume := range pod.Volumes {
		if volume.Name == "subuid" || volume.Name == "subgid" {
			t.Errorf("unexpected subordinate ID volume %q", volume.Name)
		}
	}
	container := pod.Containers[0]
	if strings.Contains(container.Command[2], "--oci-worker-no-process-sandbox") {
		t.Fatalf("daemon command includes process sandbox flag: %s", container.Command[2])
	}
	for _, mount := range container.VolumeMounts {
		if mount.MountPath == "/etc/subuid" || mount.MountPath == "/etc/subgid" {
			t.Errorf("unexpected subordinate ID mount %q", mount.MountPath)
		}
	}
}

func envHas(env []corev1.EnvVar, name, value string) bool {
	for _, item := range env {
		if item.Name == name && item.Value == value {
			return true
		}
	}
	return false
}

func TestBuildJobAllowsRecipeWithoutToolboxBase(t *testing.T) {
	in := JobInput{Build: BuildRecord{ID: "b", Recipe: "full", Tag: "tag", JobName: "job-b"}, Recipe: Recipe{Name: "full", Description: "full", Repository: "repo", Dockerfile: "FROM alpine"}, BuildTarget: "registry.example/team", DockerConfigJSON: `{"auths":{}}`}
	job, _, _, err := BuildJobObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(job.Spec.Template.Spec.Containers[0].Command[2], "TOOLBOX_IMAGE") {
		t.Fatalf("unexpected toolbox build arg: %s", job.Spec.Template.Spec.Containers[0].Command[2])
	}
}

func TestMergedBuildCredentialsContainsPushAndPullRegistries(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	manager := credentials.NewManager(client, "agenthive")
	push, err := manager.Create(ctx, credentials.CreateRequest{Name: "push", Kind: credentials.KindRegistry, RegistryServer: "https://push.example", RegistryUsername: "push-user", RegistryPassword: "push-secret"})
	if err != nil {
		t.Fatal(err)
	}
	pull, err := manager.Create(ctx, credentials.CreateRequest{Name: "pull", Kind: credentials.KindRegistry, RegistryServer: "https://pull.example", RegistryUsername: "pull-user", RegistryPassword: "pull-secret"})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := MergeBuildCredentials(ctx, manager, push.ID, pull.ID)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Auths map[string]json.RawMessage `json:"auths"`
	}
	if err := json.Unmarshal([]byte(merged), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Auths) != 2 || cfg.Auths["https://push.example"] == nil || cfg.Auths["https://pull.example"] == nil {
		t.Fatalf("merged credential registries = %#v", cfg.Auths)
	}
	_, _, secret, err := BuildJobObjects(JobInput{Build: BuildRecord{ID: "b", Recipe: "r", Tag: "tag", JobName: "job"}, Recipe: Recipe{Name: "r", Description: "desc", Repository: "repo", Dockerfile: "FROM x", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}, BuildTarget: "https://push.example/project", BaseImage: "base", DockerConfigJSON: merged})
	if err != nil {
		t.Fatal(err)
	}
	stored := string(secret.Data[corev1.DockerConfigJsonKey])
	if !strings.Contains(stored, "push-secret") || !strings.Contains(stored, "pull-secret") {
		t.Fatal("merged Secret does not contain both stored registry credentials")
	}
}

func TestBuildTagValidationAndDefault(t *testing.T) {
	if got := DefaultBuildTag("recipe", time.Date(2026, 12, 11, 12, 34, 0, 0, time.FixedZone("x", 3600))); got != "recipe-20261211-1134" {
		t.Fatalf("default tag=%s", got)
	}
	if err := ValidateBuildTag("bad/tag"); err == nil {
		t.Fatal("invalid tag accepted")
	}
	if err := ValidateBuildTag("v1.2.3"); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryImagePrefixRemovesURLScheme(t *testing.T) {
	got, err := registryImagePrefix("https://registry.example/team/")
	if err != nil || got != "registry.example/team" {
		t.Fatalf("registryImagePrefix = %q, %v", got, err)
	}
}

func TestBuildJobObjectsLabelsAndConfigMapMountReference(t *testing.T) {
	in := JobInput{Build: BuildRecord{ID: "abc", Recipe: "r", Tag: "t", JobName: "job-abc"}, Recipe: Recipe{Name: "r", Description: "desc", Repository: "r", Dockerfile: "FROM x", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}, BuildTarget: "registry.example/team", BaseImage: "x", DockerConfigJSON: `{"auths":{}}`}
	job, cm, secret, err := BuildJobObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	if job.Labels[BuildRecipeLabel] != "r" || job.Labels[BuildIDLabel] != "abc" || cm.Labels[BuildIDLabel] != "abc" || secret.Labels[BuildIDLabel] != "abc" {
		t.Fatalf("labels missing")
	}
	if job.Spec.Template.Spec.Volumes[0].ConfigMap.Name != cm.Name || job.Spec.Template.Spec.Volumes[1].Secret.SecretName != secret.Name {
		t.Fatal("job volumes do not reference per-build objects")
	}
	_ = metav1.LabelSelector{}
}

func TestRootlessBuildKitImage(t *testing.T) {
	tests := []struct{ in, want string }{
		{"moby/buildkit:latest", "moby/buildkit:rootless"},
		{"moby/buildkit:rootless", "moby/buildkit:rootless"},
		{"registry.example/buildkit:v0.20.2", "registry.example/buildkit:v0.20.2-rootless"},
		{"registry.example/buildkit:v0.20.2-rootless", "registry.example/buildkit:v0.20.2-rootless"},
		{"registry.example/buildkit", "registry.example/buildkit:rootless"},
	}
	for _, tc := range tests {
		if got := RootlessBuildKitImage(tc.in); got != tc.want {
			t.Errorf("RootlessBuildKitImage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
