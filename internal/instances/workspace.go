package instances

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	workspaceRoleLabel    = "agenthive.io/workspace-helper"
	workspaceContainer    = "workspace"
	workspaceReapInterval = time.Minute
	workspaceToolsRoot    = "/opt/agent-tools-root"
	workspaceToolsPath    = "/opt/agent-tools/bin:/opt/agent-tools-root/usr/local/sbin:/opt/agent-tools-root/usr/local/bin:/opt/agent-tools-root/usr/sbin:/opt/agent-tools-root/usr/bin:/opt/agent-tools-root/sbin:/opt/agent-tools-root/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

var workspaceIdleTimeout = 30 * time.Minute
var workspaceMaxLifetime = 8 * time.Hour

const workspacePrepareCommand = "mkdir -p /home/agent/.config/opencode; printf 'export PATH=\"%s\"\\nexport TERMINFO_DIRS=\"%s\"\\n' \"$PATH\" \"$TERMINFO_DIRS\" > /home/agent/.profile; cp /home/agent/.profile /home/agent/.bash_profile; cd /workspace; git config --global --get-all safe.directory 2>/dev/null | grep -qxF '*' || git config --global --add safe.directory '*'; exec sleep 28800"

func workspaceEnvironment(toolRoot, path string) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: "HOME", Value: "/home/agent"},
		{Name: "TMPDIR", Value: "/tmp"},
		{Name: "DOCKER_CONFIG", Value: "/home/agent/.docker"},
		{Name: "GIT_CONFIG_GLOBAL", Value: "/home/agent/.config/opencode/.gitconfig"},
		{Name: "PATH", Value: path},
		{Name: "LD_LIBRARY_PATH", Value: toolRoot + "/lib:" + toolRoot + "/usr/lib"},
		{Name: "TERMINFO_DIRS", Value: toolRoot + "/etc/terminfo:" + toolRoot + "/usr/share/terminfo"},
	}
}

func workspaceIdentityMounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{{Name: "passwd", MountPath: "/etc/passwd", SubPath: "passwd", ReadOnly: true}, {Name: "passwd", MountPath: "/etc/group", SubPath: "group", ReadOnly: true}}
}

var ErrWorkspaceConflict = fmt.Errorf("workspace helper is open; close it first")
var ErrWorkspaceUnavailable = fmt.Errorf("workspace is only available for a finished task with an existing workspace volume")
var ErrWorkspaceEphemeral = fmt.Errorf("workspace was not kept: this task used a temporary (ephemeral) workspace that is deleted when the task ends")

// WorkspaceCredentials contains credential names only. Secret data is never
// returned to API callers.
type WorkspaceCredentials struct {
	Env      []string `json:"env"`
	SSH      []string `json:"ssh"`
	Registry []string `json:"registry"`
}

// WorkspaceStatus describes the helper pod without exposing its Secret data.
type WorkspaceStatus struct {
	Status               string               `json:"status"`
	PodReady             bool                 `json:"podReady"`
	IdleSince            time.Time            `json:"idleSince"`
	IdleDeadline         time.Time            `json:"idleDeadline"`
	IdleSecondsRemaining int64                `json:"idleSecondsRemaining"`
	ClosesAt             time.Time            `json:"closesAt"`
	ActiveExecSessions   int                  `json:"activeExecSessions"`
	Credentials          WorkspaceCredentials `json:"credentials"`
}

type workspaceSession struct {
	lastDetached time.Time
	attached     int
}

type workspaceSessions struct {
	mu      sync.Mutex
	byID    map[string]*workspaceSession
	started time.Time
}

func (p *Provisioner) workspacePodName(id string) string { return "workspace-" + id }

func (p *Provisioner) findWorkspacePod(ctx context.Context, spec StoredSpec) (*corev1.Pod, error) {
	pod, err := p.k8s.CoreV1().Pods(spec.Namespace).Get(ctx, p.workspacePodName(spec.ID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if pod.Labels["agenthive.io/instance-id"] != spec.ID || pod.Labels[workspaceRoleLabel] != "true" {
		return nil, fmt.Errorf("workspace helper ownership labels do not match")
	}
	return pod, nil
}

// WorkspaceStatus returns status for an existing helper. After a controller
// restart, its in-memory idle clock begins at max(pod creation, controller
// start), granting up to one fresh idle window without pod annotation RBAC.
func (p *Provisioner) WorkspaceStatus(ctx context.Context, id string) (WorkspaceStatus, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return WorkspaceStatus{}, ErrNotFound
	}
	if err != nil {
		return WorkspaceStatus{}, err
	}
	if spec.Mode != "task" {
		return WorkspaceStatus{}, ErrWorkspaceUnavailable
	}
	if spec.TaskStatus != "Succeeded" && spec.TaskStatus != "Failed" {
		return WorkspaceStatus{}, ErrWorkspaceUnavailable
	}
	if spec.WorkspaceVolume == "ephemeral" {
		return WorkspaceStatus{}, ErrWorkspaceEphemeral
	}
	if _, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, volumeClaimName(*spec, "workspace"), metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return WorkspaceStatus{}, ErrWorkspaceUnavailable
		}
		return WorkspaceStatus{}, err
	}
	named := p.withCredentialNames(ctx, *spec)
	pod, err := p.findWorkspacePod(ctx, *spec)
	if err != nil {
		return WorkspaceStatus{}, err
	}
	if pod == nil {
		return WorkspaceStatus{Status: "closed", Credentials: workspaceCredentialNames(named)}, nil
	}
	return p.workspaceStatusForPod(named, pod, time.Now()), nil
}

func (s *workspaceSessions) reset(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = map[string]*workspaceSession{}
	}
	s.byID[id] = &workspaceSession{lastDetached: now}
}

func (s *workspaceSessions) delete(id string) {
	s.mu.Lock()
	delete(s.byID, id)
	s.mu.Unlock()
}

// withCredentialNames fills in display names for credentials attached by ID
// only (a create with envCredentialIds stores no names). Names only: no
// Secret data is read.
func (p *Provisioner) withCredentialNames(ctx context.Context, spec StoredSpec) StoredSpec {
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		return spec
	}
	name := func(id string) string {
		if id == "" {
			return ""
		}
		if meta, found, err := reader.CredentialByID(ctx, id); err == nil && found {
			return meta.Name
		}
		return ""
	}
	fill := func(ids, names []string) []string {
		out := make([]string, 0, len(ids))
		for i, id := range ids {
			n := ""
			if i < len(names) {
				n = names[i]
			}
			if n == "" {
				n = name(id)
			}
			if n != "" {
				out = append(out, n)
			}
		}
		if len(ids) == 0 {
			return append(out, names...)
		}
		return out
	}
	spec.EnvCredentialNames = fill(spec.EnvCredentialIDs, spec.EnvCredentialNames)
	spec.DockerConfigCredentialNames = fill(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames)
	if spec.SSHCredentialName == "" {
		spec.SSHCredentialName = name(spec.SSHCredentialID)
	}
	return spec
}

func workspaceCredentialNames(spec StoredSpec) WorkspaceCredentials {
	return WorkspaceCredentials{Env: append([]string{}, spec.EnvCredentialNames...), SSH: nonEmptyCredentialName(spec.SSHCredentialName), Registry: append([]string{}, spec.DockerConfigCredentialNames...)}
}

func nonEmptyCredentialName(name string) []string {
	if name == "" {
		return []string{}
	}
	return []string{name}
}

func (p *Provisioner) workspaceStatusForPod(spec StoredSpec, pod *corev1.Pod, now time.Time) WorkspaceStatus {
	created := pod.CreationTimestamp.Time
	if created.IsZero() {
		created = now
	}
	idleSince := created
	idleSince = p.workspaceSessions.get(spec.ID, created)
	deadline := idleSince.Add(workspaceIdleTimeout)
	closesAt := created.Add(workspaceMaxLifetime)
	p.workspaceSessions.mu.Lock()
	active := 0
	if session := p.workspaceSessions.byID[spec.ID]; session != nil {
		active = session.attached
	}
	p.workspaceSessions.mu.Unlock()
	if active > 0 {
		deadline = closesAt
	}
	if closesAt.Before(deadline) {
		deadline = closesAt
	}
	status := "starting"
	ready := false
	if pod.DeletionTimestamp != nil || pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
		status = "closing"
	} else if pod.Status.Phase == corev1.PodRunning {
		for _, container := range pod.Status.ContainerStatuses {
			if container.Name == workspaceContainer && container.Ready {
				status, ready = "open", true
			}
		}
	}
	remaining := int64(deadline.Sub(now).Seconds() + 0.999)
	if remaining < 0 {
		remaining = 0
	}
	return WorkspaceStatus{Status: status, PodReady: ready, IdleSince: idleSince, IdleDeadline: deadline, IdleSecondsRemaining: remaining, ClosesAt: closesAt, ActiveExecSessions: active, Credentials: workspaceCredentialNames(spec)}
}

func (s *workspaceSessions) get(id string, created time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = map[string]*workspaceSession{}
	}
	entry := s.byID[id]
	if entry == nil {
		base := created
		if s.started.After(base) {
			base = s.started
		}
		entry = &workspaceSession{lastDetached: base}
		s.byID[id] = entry
	}
	return entry.lastDetached
}

// CreateWorkspace opens the toolbox helper on a task's retained PVC. Its
// pod name is deterministic, making retries and concurrent opens idempotent.
func (p *Provisioner) CreateWorkspace(ctx context.Context, id string) (WorkspaceStatus, error) {
	p.workspaceLifecycleMu.Lock()
	defer p.workspaceLifecycleMu.Unlock()
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return WorkspaceStatus{}, ErrNotFound
	}
	if err != nil {
		return WorkspaceStatus{}, err
	}
	if spec.Mode != "task" || (spec.TaskStatus != "Succeeded" && spec.TaskStatus != "Failed") {
		return WorkspaceStatus{}, ErrWorkspaceUnavailable
	}
	if spec.WorkspaceVolume == "ephemeral" {
		return WorkspaceStatus{}, ErrWorkspaceEphemeral
	}
	if _, err = p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, volumeClaimName(*spec, "workspace"), metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return WorkspaceStatus{}, ErrWorkspaceUnavailable
		}
		return WorkspaceStatus{}, err
	}
	if pod, e := p.findWorkspacePod(ctx, *spec); e != nil {
		return WorkspaceStatus{}, e
	} else if pod != nil {
		return p.workspaceStatusForPod(p.withCredentialNames(ctx, *spec), pod, time.Now()), nil
	}
	repo, tag := spec.ToolsImageRepository, spec.ToolsImageTag
	if repo == "" || tag == "" {
		repo, tag, err = p.agentSettings.GetToolsImage(ctx)
		if err != nil {
			return WorkspaceStatus{}, err
		}
	}
	if err = requireToolsImage(repo, tag); err != nil {
		return WorkspaceStatus{}, err
	}
	image := repo + ":" + tag
	volumes := []corev1.Volume{
		{Name: "workspace", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: volumeClaimName(*spec, "workspace")}}},
		{Name: "home", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		{Name: "passwd", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	}
	mounts := append([]corev1.VolumeMount{{Name: "workspace", MountPath: "/workspace"}, {Name: "home", MountPath: "/home/agent"}, {Name: "tmp", MountPath: "/tmp"}}, workspaceIdentityMounts()...)
	path := workspaceToolsPath
	toolRoot := workspaceToolsRoot
	initContainers := []corev1.Container{{Name: "passwd", Image: image, Command: []string{"sh", "-c", "printf 'agent:x:1000:1000::/home/agent:/bin/sh\\n' > /etc/agent-passwd/passwd; printf 'agent:x:1000:\\n' > /etc/agent-passwd/group"}, VolumeMounts: []corev1.VolumeMount{{Name: "passwd", MountPath: "/etc/agent-passwd"}}, SecurityContext: workspaceSecurityContext()}}
	envFrom := []corev1.EnvFromSource{}
	if len(credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames)) > 0 {
		envFrom = append(envFrom, corev1.EnvFromSource{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: envSecretName(spec.releaseName())}}})
	}
	if len(credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames)) > 0 {
		volumes = append(volumes, corev1.Volume{Name: "docker-config", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: dockerConfigSecretName(spec.releaseName()), Items: []corev1.KeyToPath{{Key: ".dockerconfigjson", Path: "config.json"}}}}})
		mounts = append(mounts, corev1.VolumeMount{Name: "docker-config", MountPath: "/home/agent/.docker", ReadOnly: true})
	}
	if spec.SSHCredentialID != "" || spec.SSHCredentialName != "" {
		volumes = append(volumes, corev1.Volume{Name: "ssh-secret", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: sshSecretName(spec.releaseName())}}})
	}
	labels := map[string]string{"agenthive.io/instance-id": spec.ID, workspaceRoleLabel: "true"}
	terminationGrace := int64(1)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: p.workspacePodName(spec.ID), Namespace: spec.Namespace, Labels: labels}, Spec: corev1.PodSpec{RestartPolicy: corev1.RestartPolicyAlways, TerminationGracePeriodSeconds: &terminationGrace, AutomountServiceAccountToken: ptrBool(false), SecurityContext: &corev1.PodSecurityContext{RunAsUser: ptrI64(1000), RunAsGroup: ptrI64(1000), RunAsNonRoot: ptrBool(true), FSGroup: ptrI64(1000), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}}, Volumes: volumes, Containers: []corev1.Container{{Name: workspaceContainer, Image: image, Command: []string{"sh", "-c", workspacePrepareCommand}, Env: workspaceEnvironment(toolRoot, path), EnvFrom: envFrom, VolumeMounts: mounts, SecurityContext: workspaceSecurityContext()}}, InitContainers: append(initContainers, workspaceInitContainers(image, spec)...)}}
	created, err := p.k8s.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{})
	newPod := err == nil
	if apierrors.IsAlreadyExists(err) {
		created, err = p.k8s.CoreV1().Pods(spec.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	}
	if err != nil {
		return WorkspaceStatus{}, err
	}
	if newPod {
		p.workspaceSessions.reset(id, time.Now())
	}
	p.workspaceSessions.mu.Lock()
	if p.workspaceSessions.started.IsZero() {
		p.workspaceSessions.started = time.Now()
	}
	p.workspaceSessions.mu.Unlock()
	return p.workspaceStatusForPod(p.withCredentialNames(ctx, *spec), created, time.Now()), nil
}

func workspaceSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{RunAsUser: ptrI64(1000), RunAsGroup: ptrI64(1000), RunAsNonRoot: ptrBool(true), ReadOnlyRootFilesystem: ptrBool(true), AllowPrivilegeEscalation: ptrBool(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
}
func ptrI64(v int64) *int64 { return &v }
func ptrBool(v bool) *bool  { return &v }
func workspaceInitContainers(image string, spec *StoredSpec) []corev1.Container {
	if spec.SSHCredentialID == "" && spec.SSHCredentialName == "" {
		return nil
	}
	return []corev1.Container{{Name: "ssh-stage", Image: image, Command: []string{"sh", "-c", "set -eu; mkdir -m 700 /home/agent/.ssh; for f in /etc/agent-ssh/*; do [ -f \"$f\" ] || [ -L \"$f\" ] || continue; cp -L \"$f\" /home/agent/.ssh/; done; chmod 600 /home/agent/.ssh/*"}, VolumeMounts: []corev1.VolumeMount{{Name: "ssh-secret", MountPath: "/etc/agent-ssh", ReadOnly: true}, {Name: "home", MountPath: "/home/agent"}}, SecurityContext: workspaceSecurityContext()}}
}

func (p *Provisioner) CloseWorkspace(ctx context.Context, id string) error {
	p.workspaceLifecycleMu.Lock()
	defer p.workspaceLifecycleMu.Unlock()
	if p.k8s == nil {
		return nil
	}
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	pod, err := p.findWorkspacePod(ctx, *spec)
	if err != nil || pod == nil {
		return err
	}
	if err := p.k8s.CoreV1().Pods(spec.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	err = p.waitForPodGone(ctx, spec.Namespace, pod.Name)
	if err == nil || apierrors.IsNotFound(err) {
		p.workspaceSessions.delete(id)
	}
	return err
}

func (p *Provisioner) AttachWorkspaceExec(id string) {
	p.workspaceSessions.mu.Lock()
	defer p.workspaceSessions.mu.Unlock()
	if p.workspaceSessions.byID == nil {
		p.workspaceSessions.byID = map[string]*workspaceSession{}
	}
	s := p.workspaceSessions.byID[id]
	if s == nil {
		s = &workspaceSession{lastDetached: time.Now()}
		p.workspaceSessions.byID[id] = s
	}
	s.attached++
}
func (p *Provisioner) DetachWorkspaceExec(id string) {
	p.workspaceSessions.mu.Lock()
	defer p.workspaceSessions.mu.Unlock()
	if s := p.workspaceSessions.byID[id]; s != nil {
		if s.attached > 0 {
			s.attached--
		}
		if s.attached == 0 {
			s.lastDetached = time.Now()
		}
	}
}

func (p *Provisioner) WorkspaceShellTarget(ctx context.Context, id string) (ShellTarget, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return ShellTarget{}, ErrNotFound
	}
	if err != nil {
		return ShellTarget{}, err
	}
	if spec.Mode != "task" || (spec.TaskStatus != "Succeeded" && spec.TaskStatus != "Failed") {
		return ShellTarget{}, ErrWorkspaceUnavailable
	}
	if spec.WorkspaceVolume == "ephemeral" {
		return ShellTarget{}, ErrWorkspaceEphemeral
	}
	if _, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, volumeClaimName(*spec, "workspace"), metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return ShellTarget{}, ErrWorkspaceUnavailable
		}
		return ShellTarget{}, err
	}
	pod, err := p.findWorkspacePod(ctx, *spec)
	if err != nil {
		return ShellTarget{}, err
	}
	if pod == nil || pod.Status.Phase != corev1.PodRunning {
		return ShellTarget{}, ErrPodNotRunning
	}
	return ShellTarget{Namespace: spec.Namespace, PodName: pod.Name, ContainerName: workspaceContainer}, nil
}

func (p *Provisioner) RunWorkspaceReaper(ctx context.Context) {
	t := time.NewTicker(workspaceReapInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			_ = p.reapWorkspaces(ctx, now)
		}
	}
}
func (p *Provisioner) reapWorkspaces(ctx context.Context, now time.Time) error {
	pods, err := p.k8s.CoreV1().Pods("").List(ctx, metav1.ListOptions{LabelSelector: workspaceRoleLabel + "=true"})
	if err != nil {
		return err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		id := pod.Labels["agenthive.io/instance-id"]
		if id == "" {
			continue
		}
		cr, err := p.store.GetCR(ctx, id)
		if err != nil {
			slog.Debug("skipping workspace pod without an instance", "namespace", pod.Namespace, "pod", pod.Name, "instanceID", id)
			continue
		}
		spec := crToSpec(cr)
		if pod.Namespace != spec.Namespace || pod.Name != p.workspacePodName(id) {
			slog.Debug("skipping workspace pod with mismatched ownership", "namespace", pod.Namespace, "pod", pod.Name, "instanceID", id)
			continue
		}
		since := p.workspaceSessions.get(id, pod.CreationTimestamp.Time)
		p.workspaceSessions.mu.Lock()
		sess := p.workspaceSessions.byID[id]
		active := sess != nil && sess.attached > 0
		p.workspaceSessions.mu.Unlock()
		if now.Sub(pod.CreationTimestamp.Time) >= workspaceMaxLifetime || (!active && now.Sub(since) >= workspaceIdleTimeout) || pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
			if err := p.k8s.CoreV1().Pods(pod.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err == nil || apierrors.IsNotFound(err) {
				p.workspaceSessions.delete(id)
			}
		}
	}
	return nil
}
