package imagebuilds

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/internal/credentials"
)

const (
	BuildKitImage       = "moby/buildkit:latest"
	BuildRecipeLabel    = "agenthive.io/image-recipe"
	BuildIDLabel        = "agenthive.io/image-build-id"
	BuildSubIDConfigMap = "agenthive-buildkitd-subuid"
)

var dockerTagPattern = regexp.MustCompile(`^[\w][\w.-]{0,127}$`)

type JobInput struct {
	Build               BuildRecord
	Recipe              Recipe
	BuildTarget         string // registry prefix, without trailing slash
	BaseImage           string
	PushCredential      string
	PullCredential      string
	DockerConfigJSON    string
	BuildKitImage       string
	BuildKitHelperImage string
	Now                 time.Time
}

// DefaultBuildTag returns a stable, UTC minute-resolution tag.
func DefaultBuildTag(recipe string, now time.Time) string {
	return recipe + "-" + now.UTC().Format("20060102-1504")
}

func ValidateBuildTag(tag string) error {
	if !dockerTagPattern.MatchString(tag) {
		return fmt.Errorf("tag must be a valid Docker tag (1-128 characters)")
	}
	return nil
}

// ResolveBaseToolbox applies the recipe's selected source to the current
// default and catalog. Catalog images are snapshots supplied by the caller.
func ResolveBaseToolbox(base BaseToolbox, builtin string, catalog map[string]string) (string, error) {
	switch base.Source {
	case "":
		return "", nil
	case BaseToolboxBuiltin:
		if builtin == "" {
			return "", fmt.Errorf("built-in toolbox image is not configured")
		}
		return builtin, nil
	case BaseToolboxCatalog:
		image := catalog[base.CatalogEntry]
		if image == "" {
			return "", fmt.Errorf("toolbox catalog entry %q has no image", base.CatalogEntry)
		}
		return image, nil
	case BaseToolboxImage:
		if strings.TrimSpace(base.Image) == "" {
			return "", fmt.Errorf("base toolbox image is required")
		}
		return base.Image, nil
	default:
		return "", fmt.Errorf("unsupported base toolbox source %q", base.Source)
	}
}

// BuildJobObjects is the deterministic Kubernetes object builder. Secret
// material must be obtained separately from the credential manager and passed
// only in DockerConfigJSON; callers must not log or return it.
func BuildJobObjects(in JobInput) (*batchv1.Job, *corev1.ConfigMap, *corev1.Secret, error) {
	if err := ValidateRecipe(in.Recipe); err != nil {
		return nil, nil, nil, err
	}
	if err := ValidateBuildTag(in.Build.Tag); err != nil {
		return nil, nil, nil, err
	}
	if in.Build.ID == "" || in.Build.JobName == "" || in.BuildTarget == "" {
		return nil, nil, nil, fmt.Errorf("build ID, job name, and build target are required")
	}
	if in.BuildKitImage == "" {
		in.BuildKitImage = BuildKitImage
	}
	if in.BuildKitHelperImage == "" {
		in.BuildKitHelperImage = "moby/buildkit:rootless"
	}
	if in.DockerConfigJSON == "" {
		return nil, nil, nil, fmt.Errorf("merged registry credentials are required")
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal([]byte(in.DockerConfigJSON), &cfg); err != nil {
		return nil, nil, nil, fmt.Errorf("invalid merged docker config")
	}
	if _, ok := cfg["auths"]; !ok {
		return nil, nil, nil, fmt.Errorf("merged docker config has no auths")
	}
	name := in.Build.JobName
	labels := map[string]string{BuildRecipeLabel: in.Recipe.Name, BuildIDLabel: in.Build.ID}
	cmName, secretName := name+"-dockerfile", name+"-registry"
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: BuildNamespace, Labels: labels}, Data: map[string]string{"Dockerfile": in.Recipe.Dockerfile}}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: BuildNamespace, Labels: labels}, Type: corev1.SecretTypeDockerConfigJson, Data: map[string][]byte{corev1.DockerConfigJsonKey: []byte(in.DockerConfigJSON)}}
	imagePrefix, err := registryImagePrefix(in.BuildTarget)
	if err != nil {
		return nil, nil, nil, err
	}
	imageName := imagePrefix + "/" + in.Recipe.Repository + ":" + in.Build.Tag
	args := []string{"build", "--frontend=dockerfile.v0", "--local=context=/workspace", "--local=dockerfile=/workspace", "--opt=filename=Dockerfile"}
	if in.BaseImage != "" {
		args = append(args, "--opt=build-arg:TOOLBOX_IMAGE="+in.BaseImage)
	}
	args = append(args, "--output=type=image,name="+imageName+",push=true", "--metadata-file=/tmp/build-metadata.json")
	command := "ready=/tmp/buildkit-userns-ready-$$; mkfifo \"$ready\"; unshare --user --mount --fork sh -c 'read _ < \"$1\"; exec buildkitd --addr=unix:///run/buildkit/buildkitd.sock --root=/var/lib/buildkit --oci-worker-no-process-sandbox' sh \"$ready\" >/tmp/buildkitd.log 2>&1 & daemon_pid=$!; newuidmap \"$daemon_pid\" 0 1000 1 1 1 999 1000 1001 64535 || exit 1; printf deny > /proc/\"$daemon_pid\"/setgroups; newgidmap \"$daemon_pid\" 0 1000 1 1 1 999 1000 1001 64535 || exit 1; printf ready > \"$ready\"; rm -f \"$ready\"; i=0; until [ -S /run/buildkit/buildkitd.sock ]; do if ! kill -0 \"$daemon_pid\" 2>/dev/null; then cat /tmp/buildkitd.log; exit 1; fi; i=$((i+1)); if [ \"$i\" -ge 60 ]; then cat /tmp/buildkitd.log; kill \"$daemon_pid\" 2>/dev/null || true; exit 1; fi; sleep 1; done; buildctl --addr unix:///run/buildkit/buildkitd.sock " + shellQuoteArgs(args) + "; status=$?; kill \"$daemon_pid\" 2>/dev/null || true; wait \"$daemon_pid\" 2>/dev/null || true; [ \"$status\" -eq 0 ] || exit \"$status\"; digest=$(sed -n 's/.*\"containerimage.digest\":\"\\([^\"]*\\)\".*/\\1/p' /tmp/build-metadata.json); test -n \"$digest\" && printf '%s@%s\\n' '" + imageName + "' \"$digest\" > /dev/termination-log"
	backoff, ttl := int32(0), int32(86400)
	helperCopy := corev1.Container{Name: "buildkit-helper-copy", Image: in.BuildKitHelperImage, Command: []string{"sh", "-c", "cp /usr/bin/newuidmap /helper/newuidmap && cp /usr/bin/newgidmap /helper/newgidmap && cp /etc/passwd /helper/passwd && cp /etc/group /helper/group && cp -a /usr/lib/libbsd.so.0 /helper/libbsd.so.0 && cp /usr/lib/libbsd.so.0.12.2 /helper/libbsd.so.0.12.2 && cp -a /usr/lib/libmd.so.0 /helper/libmd.so.0 && cp /usr/lib/libmd.so.0.2.0 /helper/libmd.so.0.2.0 && chmod 4755 /helper/newuidmap /helper/newgidmap"}, SecurityContext: &corev1.SecurityContext{RunAsUser: int64Ptr(0), RunAsGroup: int64Ptr(0)}, VolumeMounts: []corev1.VolumeMount{{Name: "buildkit-helper", MountPath: "/helper"}}}
	container := corev1.Container{
		Name: "buildkit", Image: in.BuildKitImage, Command: []string{"sh", "-c", command},
		Env:                    []corev1.EnvVar{{Name: "DOCKER_CONFIG", Value: "/etc/buildkit-docker"}},
		SecurityContext:        &corev1.SecurityContext{RunAsUser: int64Ptr(1000), RunAsGroup: int64Ptr(1000), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined}, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"SETUID", "SETGID"}}},
		Resources:              corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("1Gi"), corev1.ResourceEphemeralStorage: resource.MustParse("5Gi")}, Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi"), corev1.ResourceEphemeralStorage: resource.MustParse("20Gi")}},
		TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError, VolumeMounts: []corev1.VolumeMount{{Name: "dockerfile", MountPath: "/workspace", ReadOnly: true}, {Name: "docker-config", MountPath: "/etc/buildkit-docker", ReadOnly: true}, {Name: "buildkit-state", MountPath: "/var/lib/buildkit"}, {Name: "buildkit-socket", MountPath: "/run/buildkit"}, {Name: "buildkit-helper", MountPath: "/usr/bin/newuidmap", SubPath: "newuidmap"}, {Name: "buildkit-helper", MountPath: "/usr/bin/newgidmap", SubPath: "newgidmap"}, {Name: "buildkit-helper", MountPath: "/etc/passwd", SubPath: "passwd"}, {Name: "buildkit-helper", MountPath: "/etc/group", SubPath: "group"}, {Name: "buildkit-helper", MountPath: "/usr/lib/libbsd.so.0", SubPath: "libbsd.so.0"}, {Name: "buildkit-helper", MountPath: "/usr/lib/libbsd.so.0.12.2", SubPath: "libbsd.so.0.12.2"}, {Name: "buildkit-helper", MountPath: "/usr/lib/libmd.so.0", SubPath: "libmd.so.0"}, {Name: "buildkit-helper", MountPath: "/usr/lib/libmd.so.0.2.0", SubPath: "libmd.so.0.2.0"}, {Name: "subuid", MountPath: "/etc/subuid", SubPath: "subuid", ReadOnly: true}, {Name: "subgid", MountPath: "/etc/subgid", SubPath: "subgid", ReadOnly: true}},
	}
	policy := corev1.FSGroupChangeOnRootMismatch
	hostUsers := false
	pod := corev1.PodSpec{RestartPolicy: corev1.RestartPolicyNever, AutomountServiceAccountToken: boolPtr(false), HostUsers: &hostUsers, NodeSelector: map[string]string{"kubernetes.io/arch": runtime.GOARCH}, SecurityContext: &corev1.PodSecurityContext{FSGroup: int64Ptr(1000), FSGroupChangePolicy: &policy}, InitContainers: []corev1.Container{helperCopy}, Containers: []corev1.Container{container}, Volumes: []corev1.Volume{
		{Name: "dockerfile", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: cmName}}}},
		{Name: "docker-config", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secretName}}},
		{Name: "buildkit-state", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: resource.NewQuantity(18<<30, resource.BinarySI)}}},
		{Name: "buildkit-socket", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: quantityPtr(resource.MustParse("100Mi"))}}},
		{Name: "buildkit-helper", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: quantityPtr(resource.MustParse("100Mi"))}}},
		{Name: "subuid", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: BuildSubIDConfigMap}, Items: []corev1.KeyToPath{{Key: "subuid", Path: "subuid"}}}}},
		{Name: "subgid", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: BuildSubIDConfigMap}, Items: []corev1.KeyToPath{{Key: "subgid", Path: "subgid"}}}}},
	}}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: BuildNamespace, Labels: labels}, Spec: batchv1.JobSpec{BackoffLimit: &backoff, TTLSecondsAfterFinished: &ttl, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{"container.apparmor.security.beta.kubernetes.io/buildkit": "unconfined"}}, Spec: pod}}}
	return job, cm, secret, nil
}

func registryImagePrefix(target string) (string, error) {
	if parsed, err := url.Parse(target); err == nil && parsed.Scheme != "" {
		if parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return "", fmt.Errorf("invalid build target registry")
		}
		return strings.TrimSuffix(parsed.Host+parsed.EscapedPath(), "/"), nil
	}
	return strings.TrimSuffix(strings.TrimSpace(target), "/"), nil
}

func shellQuoteArgs(args []string) string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
	}
	return strings.Join(out, " ")
}
func boolPtr(v bool) *bool                               { return &v }
func int64Ptr(v int64) *int64                            { return &v }
func ptrString(v string) *string                         { return &v }
func quantityPtr(v resource.Quantity) *resource.Quantity { return &v }

// MergeBuildCredentials reads registry credentials through the credentials
// manager's write-only accessor. Credential values never enter a response or
// log; callers pass the returned JSON directly to BuildJobObjects.
func MergeBuildCredentials(ctx context.Context, manager *credentials.Manager, pushID, pullID string) (string, error) {
	ids := []string{}
	if pushID != "" {
		ids = append(ids, pushID)
	}
	if pullID != "" && pullID != pushID {
		ids = append(ids, pullID)
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("at least one registry credential is required")
	}
	return manager.MergedDockerConfigJSON(ctx, ids)
}

func NewBuildRecordID(now time.Time) string {
	return fmt.Sprintf("%s-%d", now.UTC().Format("20060102-150405"), now.UnixNano()%1_000_000)
}
