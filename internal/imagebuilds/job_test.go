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
	in := JobInput{Build: BuildRecord{ID: "b-1", Recipe: "extend-toolbox", Tag: "extend-toolbox-20261211-1200", JobName: "image-build-b-1"}, Recipe: Recipe{Name: "extend-toolbox", Description: "extend", Repository: "tools", Dockerfile: "FROM ${TOOLBOX_IMAGE}\nRUN echo ok", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}, BuildTarget: "registry.example/team", BaseImage: "registry.example/base:1", DockerConfigJSON: `{"auths":{"registry.example":{}}}`}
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
	if c.SecurityContext.RunAsUser == nil || *c.SecurityContext.RunAsUser != 1000 || c.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeUnconfined || c.SecurityContext.AppArmorProfile.Type != corev1.AppArmorProfileTypeUnconfined {
		t.Fatalf("security context = %#v", c.SecurityContext)
	}
	if pod.Annotations["container.apparmor.security.beta.kubernetes.io/buildkit"] != "unconfined" {
		t.Fatalf("annotations = %#v", pod.Annotations)
	}
	if c.TerminationMessagePath != "/dev/termination-log" || !strings.Contains(c.Command[2], "--metadata-file=/tmp/build-metadata.json") {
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
	if len(c.VolumeMounts) != 2 || c.VolumeMounts[0].MountPath != "/workspace" || c.VolumeMounts[1].MountPath != "/etc/buildkit-docker" {
		t.Fatalf("mounts = %#v", c.VolumeMounts)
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
