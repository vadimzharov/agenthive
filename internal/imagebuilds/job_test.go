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

func TestBuildJobObjectsBuildArgs(t *testing.T) {
	in := JobInput{
		Build:            BuildRecord{ID: "b-args", Recipe: "agent", Tag: "agent-test", JobName: "image-build-args"},
		Recipe:           Recipe{Name: "agent", Description: "agent", Repository: "agent", Dockerfile: "FROM ${AGENT_BASE_IMAGE}", DefinitionID: "claude"},
		BuildTarget:      "registry.example/team",
		DockerConfigJSON: `{"auths":{"registry.example":{}}}`,
		BuildArgs: map[string]string{
			"AGENT_PACKAGE":        "@anthropic-ai/claude-code",
			"AGENT_VERSION":        "2.1.0",
			"AGENT_INTEGRITY":      "sha512-abc123",
			"AGENT_IGNORE_SCRIPTS": "false",
		},
	}
	job, _, _, err := BuildJobObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	cmd := job.Spec.Template.Spec.Containers[0].Command[2]
	if !strings.Contains(cmd, "--opt=build-arg:AGENT_PACKAGE=@anthropic-ai/claude-code") {
		t.Errorf("missing AGENT_PACKAGE build arg: %s", cmd)
	}
	if !strings.Contains(cmd, "--opt=build-arg:AGENT_VERSION=2.1.0") {
		t.Errorf("missing AGENT_VERSION build arg: %s", cmd)
	}
	if !strings.Contains(cmd, "--opt=build-arg:AGENT_INTEGRITY=sha512-abc123") {
		t.Errorf("missing AGENT_INTEGRITY build arg: %s", cmd)
	}
	if !strings.Contains(cmd, "--opt=build-arg:AGENT_IGNORE_SCRIPTS=false") {
		t.Errorf("missing AGENT_IGNORE_SCRIPTS build arg: %s", cmd)
	}
}

func TestBuildJobObjectsAgentLabels(t *testing.T) {
	in := JobInput{
		Build:            BuildRecord{ID: "b-labels", Recipe: "agent", Tag: "agent-labels", JobName: "image-build-labels", CLIVersion: "2.1.0"},
		Recipe:           Recipe{Name: "agent", Description: "agent", Repository: "agent", Dockerfile: "FROM base", DefinitionID: "claude"},
		BuildTarget:      "registry.example/team",
		DockerConfigJSON: `{"auths":{"registry.example":{}}}`,
	}
	job, _, _, err := BuildJobObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	cmd := job.Spec.Template.Spec.Containers[0].Command[2]
	if !strings.Contains(cmd, "--opt=label:agenthive.io/agent-definition=claude") {
		t.Errorf("missing agent-definition label: %s", cmd)
	}
	if !strings.Contains(cmd, "--opt=label:agenthive.io/agent-cli-version=2.1.0") {
		t.Errorf("missing agent-cli-version label: %s", cmd)
	}
}

func TestBuildJobObjectsNoAgentLabelsWhenEmpty(t *testing.T) {
	in := JobInput{
		Build:            BuildRecord{ID: "b-nolabel", Recipe: "agent", Tag: "agent-nolabel", JobName: "image-build-nolabel"},
		Recipe:           Recipe{Name: "agent", Description: "agent", Repository: "agent", Dockerfile: "FROM base"},
		BuildTarget:      "registry.example/team",
		DockerConfigJSON: `{"auths":{"registry.example":{}}}`,
	}
	job, _, _, err := BuildJobObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	cmd := job.Spec.Template.Spec.Containers[0].Command[2]
	if strings.Contains(cmd, "agenthive.io/agent-definition") {
		t.Errorf("unexpected agent-definition label: %s", cmd)
	}
	if strings.Contains(cmd, "agenthive.io/agent-cli-version") {
		t.Errorf("unexpected agent-cli-version label: %s", cmd)
	}
}

func TestAgentRecipeSeeds(t *testing.T) {
	seeds := Seeds()
	byName := map[string]Recipe{}
	for _, s := range seeds {
		byName[s.Name] = s
	}

	// Check claude-code-agent
	recipe, ok := byName[ClaudeCodeAgentSeed]
	if !ok {
		t.Fatalf("missing seed %s", ClaudeCodeAgentSeed)
	}
	if recipe.Repository != "claude-code" {
		t.Errorf("claude-code-agent repository = %q", recipe.Repository)
	}
	if recipe.DefinitionID != "claude" {
		t.Errorf("claude-code-agent DefinitionID = %q", recipe.DefinitionID)
	}
	if recipe.Dockerfile == "" {
		t.Error("claude-code-agent has empty Dockerfile")
	}

	// Check codex-agent
	recipe, ok = byName[CodexAgentSeed]
	if !ok {
		t.Fatalf("missing seed %s", CodexAgentSeed)
	}
	if recipe.Repository != "codex-cli" {
		t.Errorf("codex-agent repository = %q", recipe.Repository)
	}
	if recipe.DefinitionID != "codex" {
		t.Errorf("codex-agent DefinitionID = %q", recipe.DefinitionID)
	}

	// Check pi-agent
	recipe, ok = byName[PiAgentSeed]
	if !ok {
		t.Fatalf("missing seed %s", PiAgentSeed)
	}
	if recipe.Repository != "pi-agent" {
		t.Errorf("pi-agent repository = %q", recipe.Repository)
	}
	if recipe.DefinitionID != "pi" {
		t.Errorf("pi-agent DefinitionID = %q", recipe.DefinitionID)
	}
}

func TestAgentRecipeDockerfileHasRequiredArgs(t *testing.T) {
	recipe, ok := SeedByName(ClaudeCodeAgentSeed)
	if !ok {
		t.Fatalf("seed not found")
	}
	dockerfile := recipe.Dockerfile
	requiredArgs := []string{"AGENT_BASE_IMAGE", "AGENT_PACKAGE", "AGENT_VERSION", "AGENT_INTEGRITY", "AGENT_IGNORE_SCRIPTS", "AGENT_BIN"}
	for _, arg := range requiredArgs {
		if !strings.Contains(dockerfile, "ARG "+arg) {
			t.Errorf("Dockerfile missing ARG %s", arg)
		}
	}
	// Verify integrity check is present
	if !strings.Contains(dockerfile, "integrity mismatch") {
		t.Error("Dockerfile missing integrity check")
	}
	// Verify npm pack is used
	if !strings.Contains(dockerfile, "npm pack") {
		t.Error("Dockerfile missing npm pack")
	}
	// Verify npm install -g from tarball (no --prefix, lands in /usr/local/bin)
	if !strings.Contains(dockerfile, "install -g") {
		t.Error("Dockerfile missing npm install -g")
	}
	if strings.Contains(dockerfile, "--prefix") {
		t.Error("Dockerfile must not use --prefix (AgentHive sets PATH)")
	}
	// Verify no postinstall hack
	if strings.Contains(dockerfile, "npm run postinstall") {
		t.Error("Dockerfile must not run postinstall separately")
	}
	// Verify no ENV PATH (AgentHive sets PATH itself)
	if strings.Contains(dockerfile, "ENV PATH") {
		t.Error("Dockerfile must not set ENV PATH")
	}
}

func TestBuildRecordAgentFields(t *testing.T) {
	record := BuildRecord{
		ID:           "b-agent",
		Recipe:       "claude-code-agent",
		Tag:          "tag",
		JobName:      "job",
		StartedAt:    "2026-01-01T00:00:00Z",
		Status:       BuildPending,
		DefinitionID: "claude",
		CLIVersion:   "2.1.0",
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var decoded BuildRecord
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.DefinitionID != "claude" {
		t.Errorf("DefinitionID = %q", decoded.DefinitionID)
	}
	if decoded.CLIVersion != "2.1.0" {
		t.Errorf("CLIVersion = %q", decoded.CLIVersion)
	}
}

func TestSeedByNameAgentRecipes(t *testing.T) {
	for _, name := range []string{ClaudeCodeAgentSeed, CodexAgentSeed, PiAgentSeed} {
		r, ok := SeedByName(name)
		if !ok {
			t.Errorf("SeedByName(%q) not found", name)
			continue
		}
		if r.Name != name {
			t.Errorf("SeedByName(%q) returned name %q", name, r.Name)
		}
		if r.DefinitionID == "" {
			t.Errorf("SeedByName(%q) has empty DefinitionID", name)
		}
	}
}

// TestAgentRecipeDockerfileInstructions checks the agent recipe's structure
// the way a Dockerfile parser sees it: every line inside an instruction
// continues with a trailing backslash until the last, so each logical line
// starts with a known instruction (a missing "\" turns a shell keyword such
// as "fi" into an unknown instruction and fails every build).
func TestAgentRecipeDockerfileInstructions(t *testing.T) {
	known := map[string]bool{"ARG": true, "FROM": true, "RUN": true, "ENV": true, "USER": true, "WORKDIR": true, "COPY": true, "LABEL": true}
	for _, name := range []string{ClaudeCodeAgentSeed, CodexAgentSeed, PiAgentSeed} {
		recipe, ok := SeedByName(name)
		if !ok {
			t.Fatalf("seed %q not found", name)
		}
		continued := false
		var instructions []string
		for i, line := range strings.Split(recipe.Dockerfile, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				if continued && trimmed == "" {
					t.Errorf("%s line %d: blank line inside a continued instruction", name, i+1)
				}
				continue
			}
			if !continued {
				word := strings.Fields(trimmed)[0]
				if !known[strings.ToUpper(word)] {
					t.Errorf("%s line %d: %q is not a Dockerfile instruction (missing \\ on the line before?)", name, i+1, word)
				}
				instructions = append(instructions, strings.ToUpper(word))
			}
			continued = strings.HasSuffix(trimmed, "\\")
		}
		if continued {
			t.Errorf("%s: last instruction ends with a dangling \\", name)
		}
		if len(instructions) == 0 || instructions[len(instructions)-1] != "RUN" {
			t.Errorf("%s: instructions %v, want the install RUN last", name, instructions)
		}
	}
}
