package podadditions

import (
	_ "embed"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// opencode in the code-server IDE (#1041). When code-server inherits an
// opencode agent's configuration, an init container from the agent's own
// image stages its opencode binary (with its interpreter and libraries) and
// a wrapper on a shared emptyDir. The wrapper comes first on the IDE's PATH
// and attaches to the agent's opencode server, so the IDE never starts a
// second server on the agent's data.

const (
	opencodeIDEVolume    = "opencode-ide"
	opencodeIDEDir       = "/opt/agenthive/opencode"
	opencodeIDEContainer = "opencode-ide-stage"
	opencodeDefaultPort  = 4096
)

//go:embed opencodeide/stage.sh
var opencodeIDEStageScript string

//go:embed opencodeide/wrapper.sh
var opencodeIDEWrapperScript string

// stageOpencodeForIDE adds the staging init container, the shared volume
// and the IDE's mount, PATH and server URL. ide is the inherited code-server
// container; agent the agent container it inherited from. It returns the
// init container, for the caller to add with the extension's own init
// containers.
func stageOpencodeForIDE(podSpec *corev1.PodSpec, agent, ide *corev1.Container) corev1.Container {
	sizeLimit := resource.MustParse("512Mi")
	podSpec.Volumes = append(podSpec.Volumes, corev1.Volume{
		Name:         opencodeIDEVolume,
		VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &sizeLimit}},
	})
	ide.VolumeMounts = append(ide.VolumeMounts, corev1.VolumeMount{Name: opencodeIDEVolume, MountPath: opencodeIDEDir, ReadOnly: true})

	port := int32(opencodeDefaultPort)
	for _, p := range agent.Ports {
		if p.Name == "http" && p.ContainerPort > 0 {
			port = p.ContainerPort
		}
	}
	bin := opencodeIDEDir + "/bin"
	hasPath := false
	for i := range ide.Env {
		switch ide.Env[i].Name {
		case "PATH":
			hasPath = true
			fallthrough
		case "AGENTHIVE_PATH":
			// AGENTHIVE_PATH is what login shells restore PATH from
			// (agenthive-path-configmap.yaml), e.g. the IDE's terminal.
			if ide.Env[i].ValueFrom == nil && !pathHasEntry(ide.Env[i].Value, bin) {
				ide.Env[i].Value = bin + ":" + ide.Env[i].Value
			}
		}
	}
	if !hasPath {
		ide.Env = append(ide.Env, corev1.EnvVar{Name: "PATH", Value: bin + ":/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"})
	}
	ide.Env = append(ide.Env,
		corev1.EnvVar{Name: "AGENTHIVE_OPENCODE_URL", Value: fmt.Sprintf("http://127.0.0.1:%d", port)},
		corev1.EnvVar{Name: "AGENTHIVE_OPENCODE_IMAGE", Value: agent.Image},
	)

	stage := corev1.Container{
		Name:            opencodeIDEContainer,
		Image:           agent.Image,
		ImagePullPolicy: agent.ImagePullPolicy,
		// The agent container starts with /bin/sh too, so this works
		// whenever the agent can start.
		Command: []string{"/bin/sh", "-c", opencodeIDEStageScript},
		Env: []corev1.EnvVar{
			{Name: "OPENCODE_IDE_DIR", Value: opencodeIDEDir},
			{Name: "OPENCODE_IDE_WRAPPER", Value: opencodeIDEWrapperScript},
		},
		VolumeMounts: []corev1.VolumeMount{{Name: opencodeIDEVolume, MountPath: opencodeIDEDir}},
	}
	if agent.SecurityContext != nil {
		stage.SecurityContext = agent.SecurityContext.DeepCopy()
	}
	return stage
}

func pathHasEntry(path, entry string) bool {
	for _, p := range strings.Split(path, ":") {
		if p == entry {
			return true
		}
	}
	return false
}
