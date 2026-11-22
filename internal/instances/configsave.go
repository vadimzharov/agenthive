package instances

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// SaveConfig execs into instance instanceID's running pod, tars up its config
// directory (see AgentProfile.ConfigHomePath), and streams that straight
// onto AgentHive's own saved-configs PVC under savedConfigName (defaulting
// to the instance's name if blank) -- see issue #3. Only ever a persistent-mode
// instance with a running pod: a task-mode instance's `config` is a plain
// emptyDir (see task-job.yaml), not something worth saving, and there's no
// live container to exec into once it's exited anyway.
func (p *Provisioner) SaveConfig(ctx context.Context, instanceID, savedConfigName, callerSubject string) (*SavedConfig, error) {
	spec, err := p.store.GetByID(ctx, instanceID)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}

	profile := agentProfiles[spec.AgentType]
	if profile.ConfigHomePath == "" {
		return nil, fmt.Errorf("saving a config is not supported for %q instances", spec.AgentType)
	}
	if spec.Mode == "task" {
		return nil, fmt.Errorf("saving a config is only supported for persistent-mode instances -- a task-mode instance's config directory isn't a persisted volume")
	}
	if savedConfigName == "" {
		savedConfigName = spec.Name
	}
	if err := validateSavedConfigName(savedConfigName); err != nil {
		return nil, err
	}

	target, err := p.ResolveShellTarget(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	// Build the --exclude list from two sources:
	// 1. profile.ConfigSaveExcludes: static vendor caches (node_modules,
	//    lost+found) that are never user config.
	// 2. Mount-based excludes: the pod's volumeMounts that sit under
	//    ConfigHomePath (skills ConfigMaps and subPath overlays such as
	//    opencode.json). Those are fleet-managed, regenerated on every
	//    install from Settings-panel state, not this instance's own config.
	//    Deriving them from the live pod avoids
	//    hardcoded paths that drift when the chart changes.
	pod, err := p.k8s.CoreV1().Pods(target.Namespace).Get(ctx, target.PodName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("getting pod for exclude list: %w", err)
	}
	excludes := buildTarExcludes(pod, target.ContainerName, profile.ConfigHomePath, profile.ConfigSaveExcludes)

	// BusyBox tar (alpine/node:22-alpine's built-in, confirmed live --
	// agent-tools installs no GNU tar of its own) has no --one-file-system
	// flag, so --exclude is the only way to skip mounted subdirectories.
	// Confirmed against a real pod to still recurse into and archive every
	// unexcluded subdirectory correctly.
	args := buildConfigSaveCommand(profile, excludes)

	stdout, err := p.execPipedStdout(ctx, target.Namespace, target.PodName, target.ContainerName, args)
	if err != nil {
		return nil, fmt.Errorf("starting config export: %w", err)
	}
	defer stdout.Close()

	cfg, err := p.savedConfigs.Save(ctx, savedConfigName, spec.AgentType, spec.Name, callerSubject, stdout)
	if err != nil {
		return nil, fmt.Errorf("saving config: %w", err)
	}
	return cfg, nil
}

// buildConfigSaveCommand returns the exec command SaveConfig runs in the
// agent container. The exec itself runs as root, but a root that the
// container's securityContext stripped of DAC_OVERRIDE/DAC_READ_SEARCH
// (statefulset.yaml drops ALL and adds back only CHOWN/FOWNER/SETUID/
// SETGID) can't read the 0600 files the agent writes under its config
// home -- Claude Code's backups/ and sessions/*.key, for instance --
// so tar failed with "Permission denied" on any long-running instance
// (issue #41). Dropping to the agent's own user with su-exec (on PATH
// from the agent-runtime mount in every pod; SETUID/SETGID are already
// granted) reads them as their owner without widening the container's
// capabilities.
func buildConfigSaveCommand(profile AgentProfile, excludes []string) []string {
	args := []string{"su-exec", profile.ConfigOwner, "tar", "czf", "-"}
	for _, e := range excludes {
		args = append(args, "--exclude="+e)
	}
	return append(args, "-C", profile.ConfigHomePath, ".")
}

func (p *Provisioner) ListSavedConfigs(ctx context.Context) ([]SavedConfig, error) {
	if p.savedConfigs == nil {
		return []SavedConfig{}, nil
	}
	return p.savedConfigs.List(ctx)
}

// resolveSavedConfigForCreate resolves the saved config reference for
// CreateRequest. By ID: the config must be the caller's own; admins may
// also use none: ones. By name (deprecated): resolve among the same set,
// ambiguity -> 400 naming the IDs. Unknown or foreign -> error.
func (p *Provisioner) resolveSavedConfigForCreate(ctx context.Context, name, id string) (string, string, error) {
	if p.savedConfigs == nil {
		// No saved config store configured — pass through as-is for legacy compat.
		if id != "" {
			return id, "", nil
		}
		if name != "" {
			return "", name, nil
		}
		return "", "", nil
	}
	caller := effectiveOwner(ActorFrom(ctx))
	isAdmin := actor.RoleFrom(ctx) == "admin"

	list, err := p.savedConfigs.List(ctx)
	if err != nil {
		return "", "", err
	}

	// Filter to accessible configs.
	var accessible []SavedConfig
	for _, cfg := range list {
		owner := effectiveOwner(cfg.Owner)
		if owner == caller {
			accessible = append(accessible, cfg)
		} else if isAdmin && owner == "none:" {
			accessible = append(accessible, cfg)
		}
	}

	// Try ID first.
	if id != "" {
		for _, cfg := range accessible {
			if cfg.ID == id {
				return cfg.ID, cfg.Name, nil
			}
		}
		return "", "", fmt.Errorf("saved config %q does not exist", id)
	}

	// Try name resolution among accessible configs.
	if name != "" {
		var matches []SavedConfig
		for _, cfg := range accessible {
			if cfg.Name == name {
				matches = append(matches, cfg)
			}
		}
		if len(matches) == 0 {
			return "", "", fmt.Errorf("saved config %q does not exist", name)
		}
		if len(matches) > 1 {
			ids := make([]string, 0, len(matches))
			for _, m := range matches {
				ids = append(ids, m.ID)
			}
			return "", "", fmt.Errorf("saved config name %q is ambiguous; matching IDs: %v", name, ids)
		}
		return matches[0].ID, matches[0].Name, nil
	}

	return "", "", nil
}

// buildTarExcludes returns the --exclude arguments for the tar command in
// SaveConfig. It combines:
//
//  1. static excludes from AgentProfile.ConfigSaveExcludes (vendor caches)
//  2. mount-based excludes: every volumeMount on the target container whose
//     mountPath is a proper subdirectory of configHomePath, converted to a
//     relative path with "./" prefix.
//
// Mount-based excludes cover skills ConfigMaps and the opencode.json subPath
// overlay (only when fleet-managed). By deriving them from the live pod, we
// avoid hardcoded paths that drift when the chart changes, and we naturally
// skip excludes that don't apply (e.g. opencode.json when the overlay isn't
// active).
func buildTarExcludes(pod *corev1.Pod, containerName, configHomePath string, staticExcludes []string) []string {
	var container *corev1.Container
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == containerName {
			container = &pod.Spec.Containers[i]
			break
		}
	}
	if container == nil {
		return staticExcludes
	}

	excludes := make([]string, 0, len(staticExcludes)+len(container.VolumeMounts))
	excludes = append(excludes, staticExcludes...)

	for _, vm := range container.VolumeMounts {
		// Only exclude mounts that are proper subdirectories of configHomePath.
		// The mount must start with configHomePath + "/" to be a proper child.
		if strings.HasPrefix(vm.MountPath, configHomePath+"/") {
			rel := strings.TrimPrefix(vm.MountPath, configHomePath+"/")
			excludes = append(excludes, "./"+rel)
		}
	}

	return excludes
}

// DeleteSavedConfig refuses while an "Access files" session is open on
// id (configeditor.go) -- saving that session back would otherwise
// resurrect a half-deleted record, or fail confusingly.
func (p *Provisioner) DeleteSavedConfig(ctx context.Context, id string) error {
	open, err := p.hasEditSession(ctx, id)
	if err != nil {
		return err
	}
	if open {
		return ErrEditSessionOpen
	}
	return p.savedConfigs.DeleteByID(ctx, id)
}

// restoreConfig is Create's own helper (see provisioner.go): creates a
// standalone `<release>-config` PVC directly (never through the chart --
// see values.yaml's restoreConfig comment for why), restores
// savedConfigID's tarball into it via a short-lived helper pod, then
// returns -- the chart install that follows references this same PVC by
// name (restoreConfig.enabled: true) instead of its usual
// volumeClaimTemplate.
func (p *Provisioner) restoreConfig(ctx context.Context, spec StoredSpec, savedConfigID string) error {
	ns, agentType := spec.Namespace, spec.AgentType
	cfg, err := p.savedConfigs.GetByID(ctx, savedConfigID)
	if err != nil {
		return fmt.Errorf("resolving saved config %q: %w", savedConfigID, err)
	}
	if cfg.AgentType != agentType {
		return fmt.Errorf("saved config %q was saved from a %q instance, can't restore it into a %q instance", cfg.Name, cfg.AgentType, agentType)
	}

	// Must match statefulset.yaml's `{{ .Release.Name }}-config`.
	pvcName := spec.releaseName() + "-config"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pvcName,
			Namespace: ns,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: quantity(spec.StorageConfigSize)},
			},
		},
	}
	if spec.StorageClassName != "" {
		storageClassName := spec.StorageClassName
		pvc.Spec.StorageClassName = &storageClassName
	}
	if _, err := p.k8s.CoreV1().PersistentVolumeClaims(ns).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("creating config PVC: %w", err)
	}

	const podName = "config-restore"
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: ns,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.PodSpec{
			// Never agent-sa (templates/agent-serviceaccount.yaml) -- that
			// ServiceAccount doesn't exist yet at this point, it's one of
			// the resources the chart install right after this creates.
			// The namespace's own always-present "default" SA is enough:
			// this pod does nothing but tar/untar into its own PVC mount.
			RestartPolicy: corev1.RestartPolicyNever,
			Containers: []corev1.Container{{
				Name:  "restore",
				Image: spec.ToolsImageRepository + ":" + spec.ToolsImageTag,
				// Idles until the exec below runs its real command --
				// same reasoning statefulset.yaml's own agent-tools-copy
				// stage has no long-running process of its own: this
				// image (plain alpine:3.24, see agents/agent-tools/
				// Dockerfile) has `tar` built in via busybox, nothing
				// else needed.
				Command:      []string{"sleep", "600"},
				VolumeMounts: []corev1.VolumeMount{{Name: "config", MountPath: "/config"}},
			}},
			Volumes: []corev1.Volume{{
				Name: "config",
				VolumeSource: corev1.VolumeSource{
					PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvcName},
				},
			}},
		},
	}
	if _, err := p.k8s.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("creating config-restore helper pod: %w", err)
	}
	defer func() {
		if delErr := p.k8s.CoreV1().Pods(ns).Delete(context.Background(), podName, metav1.DeleteOptions{}); delErr != nil && !apierrors.IsNotFound(delErr) {
			log.Printf("restoreConfig %q: failed to clean up helper pod %q: %v", spec.Name, podName, delErr)
		}
	}()

	if err := p.waitForPodRunning(ctx, ns, podName, 2*time.Minute); err != nil {
		return fmt.Errorf("waiting for config-restore helper pod: %w", err)
	}

	tarball, err := p.savedConfigs.Open(ctx, savedConfigID)
	if err != nil {
		return fmt.Errorf("opening saved config %q: %w", savedConfigID, err)
	}
	defer tarball.Close()

	if err := p.execWithStdin(ctx, ns, podName, "restore", []string{"tar", "xzf", "-", "-C", "/config"}, tarball); err != nil {
		return fmt.Errorf("restoring saved config %q: %w", savedConfigID, err)
	}
	return nil
}

// waitForPodRunning polls for podName to reach Running -- there's no
// Watch-based wait here the way Helm's own hook-wait logic uses for the
// clone Job (see clusterrole.yaml's "watch" comment on jobs); a short
// poll loop is simpler and this is a one-off helper pod on a fast local
// path (no image pull in the common case, toolsImage is already resident
// from every other instance's own agent-tools-copy init container).
func (p *Provisioner) waitForPodRunning(ctx context.Context, namespace, podName string, timeout time.Duration) error {
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		pod, err := p.k8s.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		return pod.Status.Phase == corev1.PodRunning, nil
	})
}

// execPipedStdout runs command non-interactively (no TTY, no stdin) in
// namespace/podName/containerName and returns its stdout as a stream the
// caller reads incrementally -- unlike Exec (shell.go), which bridges a
// live terminal, this is for a command whose output can be arbitrarily
// large (`tar czf -` of a full session history) and has to flow straight
// through to disk (SavedConfigStore.Save), never buffered whole in
// memory. The exec itself runs in a goroutine racing the caller's own
// reads via io.Pipe; a nonzero exit surfaces as an error on the final
// Read (with a stderr tail attached), not a silently truncated stream.
func (p *Provisioner) execPipedStdout(ctx context.Context, namespace, podName, containerName string, command []string) (io.ReadCloser, error) {
	req := p.k8s.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containerName,
			Command:   command,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return nil, fmt.Errorf("creating exec stream: %w", err)
	}

	pr, pw := io.Pipe()
	go func() {
		var stderr bytes.Buffer
		err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: pw, Stderr: &stderr})
		if err != nil {
			_ = pw.CloseWithError(fmt.Errorf("%w (stderr: %s)", err, strings.TrimSpace(stderr.String())))
			return
		}
		_ = pw.Close()
	}()
	return pr, nil
}

// execWithStdin runs command non-interactively, feeding it stdin -- used
// for `tar xzf -`. Output is small by construction (tar's own progress
// chatter, if any) so buffering it whole for the error message is fine,
// unlike execPipedStdout's stdout above.
func (p *Provisioner) execWithStdin(ctx context.Context, namespace, podName, containerName string, command []string, stdin io.Reader) error {
	req := p.k8s.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containerName,
			Command:   command,
			Stdin:     true,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("creating exec stream: %w", err)
	}

	var stdout, stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: &stdout, Stderr: &stderr}); err != nil {
		return fmt.Errorf("%w (stdout: %s, stderr: %s)", err, strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()))
	}
	return nil
}
