package instances

import (
	"context"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// The saved-config editor (issue #25): "Access files" on the Saved
// configs page opens a terminal into a short-lived helper pod holding
// one saved config's files, extracted from its tarball. A saved config
// isn't a PVC (see SavedConfigStore -- it's a tarball on AgentHive's own
// RWO PVC, already mounted by AgentHive itself), so this is the same
// stream-a-tarball-into-a-helper-pod shape restoreConfig uses, just with
// an emptyDir instead of a new instance's PVC, and with the tarball
// streamed back out again on "Save changes". Nothing outlives a session
// except what's explicitly saved back.
//
// The helper pod lives in AgentHive's own namespace (p.store.namespace),
// labeled configEditorLabel=<saved config name> -- the pod itself is the
// session's identity (one per saved config), so a second "Access files"
// reattaches to it and Delete refuses while it exists. Whether its
// extraction finished, and the idle bookkeeping, are in memory
// (configEditorSession) -- consistent with the pods because, on startup,
// CleanupConfigEditors removes every leftover editor pod, which nothing
// in memory knows about anymore. (In memory rather than a pod annotation
// on purpose: AgentHive's ClusterRole has no pod "patch", and widening
// it cluster-wide for this alone isn't worth it.)

const (
	configEditorLabel     = "agenthive.io/config-editor"
	configEditorContainer = "editor"
	// The emptyDir's mount point, and the directory the saved config is
	// extracted into, one level below it. Not the mount point itself: a
	// volume root is root-owned (mode 0777, or 2777 with fsGroup), and a
	// save would write that into the tarball's "./" entry. A subdirectory
	// the shell user creates itself is a plain uid-1000 0755 directory.
	// (BusyBox tar never re-chmods a directory that already exists, so
	// the archive's own "./" mode isn't applied here -- nor by
	// restoreConfig, which extracts onto an existing PVC root the same
	// way.)
	configEditorMountPath = "/session"
	configEditorDir       = configEditorMountPath + "/config"
	// Hard cap on a session's lifetime, enforced by the kubelet itself
	// (activeDeadlineSeconds), so even a session AgentHive loses track of
	// can't run forever.
	configEditorDeadline = time.Hour
	// How long a session may sit with no terminal attached before the
	// reaper discards it. Not zero: a browser reload or a brief network
	// drop closes the WebSocket too, and shouldn't throw away unsaved
	// edits on its own.
	configEditorIdleTimeout = 5 * time.Minute
	configEditorReapEvery   = time.Minute
	configEditorNetPolName  = "agenthive-config-editor-deny-all"
	// The toolbox's alternate apk root (agents/agent-tools/Dockerfile's
	// fetch-apkroot stage) -- where vim/less/bash live in the tools image.
	configEditorToolsRoot = "/opt/agent-tools-root"
)

var ErrEditSessionNotFound = fmt.Errorf("no open edit session for this saved config")
var ErrEditSessionOpen = fmt.Errorf("this saved config has an open \"Access files\" session -- save or discard it first")

// EditSession is what the edit-session endpoints return -- identity and
// timing only. Never file contents: the terminal is the only way to see
// what's inside a saved config (AGENTS.md's "Never round-trip secrets";
// saved configs hold login tokens).
type EditSession struct {
	Name      string    `json:"name"`
	AgentType AgentType `json:"agentType"`
	StartedAt time.Time `json:"startedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// configEditorSession is the in-memory half of a session: whether the
// pod's files are fully extracted (ready -- a pod from a start that died
// mid-extract must never be reattached to), and how many terminals are
// attached and when the last one detached, for the idle reaper. lock
// serializes start/save/discard for this one saved config; the other
// fields are guarded by configEditors.mu.
type configEditorSession struct {
	lock         sync.Mutex
	ready        bool
	attached     int
	lastDetached time.Time
}

type configEditors struct {
	mu       sync.Mutex
	sessions map[string]*configEditorSession
}

func (e *configEditors) get(name string) *configEditorSession {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sessions == nil {
		e.sessions = map[string]*configEditorSession{}
	}
	s, ok := e.sessions[name]
	if !ok {
		s = &configEditorSession{lastDetached: time.Now()}
		e.sessions[name] = s
	}
	return s
}

func (e *configEditors) setReady(s *configEditorSession, ready bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s.ready = ready
	s.lastDetached = time.Now()
}

func (e *configEditors) isReady(s *configEditorSession) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return s.ready
}

func configEditorPodName(name string) string { return "config-editor-" + name }

// findConfigEditorPod returns name's editor pod, or nil if there isn't one.
func (p *Provisioner) findConfigEditorPod(ctx context.Context, name string) (*corev1.Pod, error) {
	pod, err := p.k8s.CoreV1().Pods(p.store.namespace).Get(ctx, configEditorPodName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting config editor pod: %w", err)
	}
	return pod, nil
}

func editSessionFromPod(pod *corev1.Pod, agentType AgentType) *EditSession {
	started := pod.CreationTimestamp.Time
	return &EditSession{
		Name:      pod.Labels[configEditorLabel],
		AgentType: agentType,
		StartedAt: started,
		ExpiresAt: started.Add(configEditorDeadline),
	}
}

// podUsable is false for a pod that's past its deadline, crashed, or
// being deleted -- StartEditSession replaces one of those instead of
// reattaching to it.
func podUsable(pod *corev1.Pod) bool {
	return pod.DeletionTimestamp == nil && pod.Status.Phase != corev1.PodFailed && pod.Status.Phase != corev1.PodSucceeded
}

// StartEditSession opens name's edit session, or returns the one already
// open (a second "Access files" reattaches rather than racing a second
// pod into existence). A fresh session waits for the pod and extracts
// the tarball before returning, so the terminal never opens onto an
// empty directory.
func (p *Provisioner) StartEditSession(ctx context.Context, name string) (*EditSession, error) {
	cfg, err := p.savedConfigs.Get(ctx, name)
	if err != nil {
		return nil, err
	}

	sess := p.configEditors.get(name)
	sess.lock.Lock()
	defer sess.lock.Unlock()

	existing, err := p.findConfigEditorPod(ctx, name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if podUsable(existing) && p.configEditors.isReady(sess) {
			return editSessionFromPod(existing, cfg.AgentType), nil
		}
		// Expired, crashed, or a start that never finished extracting --
		// none of these hold anything worth keeping.
		if err := p.deleteConfigEditorPod(ctx, name); err != nil {
			return nil, err
		}
		if err := p.waitForPodGone(ctx, p.store.namespace, configEditorPodName(name)); err != nil {
			return nil, fmt.Errorf("waiting for the previous editor pod to go away: %w", err)
		}
	}

	toolsRepository, toolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving tools image: %w", err)
	}
	if err := requireToolsImage(toolsRepository, toolsTag); err != nil {
		return nil, err
	}
	p.ensureConfigEditorNetworkPolicy(ctx)

	pod, err := p.k8s.CoreV1().Pods(p.store.namespace).Create(ctx, configEditorPod(p.store.namespace, name, toolsRepository+":"+toolsTag), metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("creating config editor pod: %w", err)
	}
	// Anything failing from here on leaves a pod with no usable contents
	// -- take it down rather than let a later reattach open onto it.
	// Named startErr, not err: see AGENTS.md on := shadowing a value a
	// deferred cleanup reads.
	var startErr error
	defer func() {
		if startErr != nil {
			if delErr := p.deleteConfigEditorPod(context.Background(), name); delErr != nil {
				log.Printf("config editor %q: failed to clean up after a failed start: %v", name, delErr)
			}
		}
	}()

	// Longer than restoreConfig's wait: the first session on a node may
	// have to pull the whole tools image.
	if startErr = p.waitForPodRunning(ctx, p.store.namespace, pod.Name, 5*time.Minute); startErr != nil {
		return nil, fmt.Errorf("waiting for config editor pod: %w", startErr)
	}

	tarball, startErr := p.savedConfigs.Open(ctx, name)
	if startErr != nil {
		return nil, startErr
	}
	defer tarball.Close()
	if startErr = p.execWithStdin(ctx, p.store.namespace, pod.Name, configEditorContainer, []string{"sh", "-c", "mkdir " + configEditorDir + " && tar xzf - -C " + configEditorDir}, tarball); startErr != nil {
		return nil, fmt.Errorf("extracting saved config: %w", startErr)
	}

	p.configEditors.setReady(sess, true)
	return editSessionFromPod(pod, cfg.AgentType), nil
}

// configEditorPod is the helper pod spec: the tools image (busybox `tar`
// and `vi` from its alpine base, vim/less/bash from its apk root), idling
// on `sleep` until execs arrive, with the saved config extracted into an
// emptyDir. Locked down as far as an interactive shell allows -- non-root,
// no service account token, no privilege escalation, no capabilities --
// and cut off from the network by ensureConfigEditorNetworkPolicy (exec
// goes through the kubelet, not the pod network, so the terminal itself
// still works).
func configEditorPod(namespace, name, image string) *corev1.Pod {
	uid := int64(1000)
	deadline := int64(configEditorDeadline / time.Second)
	f := false
	t := true
	toolsRoot := configEditorToolsRoot
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configEditorPodName(name),
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue, configEditorLabel: name},
		},
		Spec: corev1.PodSpec{
			RestartPolicy:                 corev1.RestartPolicyNever,
			ActiveDeadlineSeconds:         &deadline,
			AutomountServiceAccountToken:  &f,
			EnableServiceLinks:            &f,
			TerminationGracePeriodSeconds: ptrInt64(0),
			// Same uid the agent containers write their config directory
			// as, so a re-tar carries the ownership a restored instance
			// expects.
			SecurityContext: &corev1.PodSecurityContext{
				RunAsUser:      &uid,
				RunAsGroup:     &uid,
				RunAsNonRoot:   &t,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:    configEditorContainer,
				Image:   image,
				Command: []string{"sleep", fmt.Sprint(deadline)},
				Env: []corev1.EnvVar{
					// Base alpine first (busybox's own sh/tar/vi), then the
					// toolbox's apk root for vim/less/bash. LD_LIBRARY_PATH
					// and TERMINFO_DIRS for the same prefixed-root reasons
					// statefulset.yaml sets them -- see AGENTS.md's
					// TERMINFO_DIRS gotcha.
					{Name: "PATH", Value: "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:" + toolsRoot + "/usr/bin:" + toolsRoot + "/bin"},
					{Name: "LD_LIBRARY_PATH", Value: toolsRoot + "/lib:" + toolsRoot + "/usr/lib"},
					{Name: "TERMINFO_DIRS", Value: toolsRoot + "/etc/terminfo:" + toolsRoot + "/usr/share/terminfo"},
					{Name: "TERM", Value: "xterm-256color"},
					// Outside configEditorDir, so .viminfo/.bash_history never end
					// up in the saved tarball.
					{Name: "HOME", Value: "/tmp"},
					{Name: "PS1", Value: "[" + name + "] \\w $ "},
				},
				VolumeMounts: []corev1.VolumeMount{{Name: "config", MountPath: configEditorMountPath}},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("10m"),
						corev1.ResourceMemory: resource.MustParse("32Mi"),
					},
					Limits: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("256Mi"),
					},
				},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &f,
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
			Volumes: []corev1.Volume{{
				Name:         "config",
				VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
			}},
		},
	}
}

func ptrInt64(v int64) *int64 { return &v }

// ensureConfigEditorNetworkPolicy denies all ingress and egress for
// editor pods. Best-effort: the pod is already non-root and tokenless,
// so a cluster without NetworkPolicy support (or a create that fails) is
// logged, not fatal.
func (p *Provisioner) ensureConfigEditorNetworkPolicy(ctx context.Context) {
	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configEditorNetPolName,
			Namespace: p.store.namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key:      configEditorLabel,
				Operator: metav1.LabelSelectorOpExists,
			}}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
		},
	}
	_, err := p.k8s.NetworkingV1().NetworkPolicies(p.store.namespace).Create(ctx, np, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		log.Printf("config editor: couldn't create deny-all NetworkPolicy %q: %v", configEditorNetPolName, err)
	}
}

// resolveEditSession returns name's ready editor pod, or
// ErrEditSessionNotFound.
func (p *Provisioner) resolveEditSession(ctx context.Context, name string) (*corev1.Pod, error) {
	pod, err := p.findConfigEditorPod(ctx, name)
	if err != nil {
		return nil, err
	}
	if pod == nil || !podUsable(pod) || pod.Status.Phase != corev1.PodRunning || !p.configEditors.isReady(p.configEditors.get(name)) {
		return nil, ErrEditSessionNotFound
	}
	return pod, nil
}

// CheckEditSession is the shell WebSocket's pre-upgrade check -- same
// role ResolveShellTarget plays for an instance's Shell tab.
func (p *Provisioner) CheckEditSession(ctx context.Context, name string) error {
	_, err := p.resolveEditSession(ctx, name)
	return err
}

// EditSessionShell opens an interactive shell in name's editor pod,
// starting in the extracted config directory -- same exec/TTY shape as Exec (shell.go). bash if
// the tools image has it (it does since agent-tools carries it in its apk
// root), busybox sh otherwise. VIMRUNTIME points vim at its runtime files
// under the prefixed apk root; its compiled-in default is the unprefixed
// path, which doesn't exist here.
func (p *Provisioner) EditSessionShell(ctx context.Context, name string, stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
	pod, err := p.resolveEditSession(ctx, name)
	if err != nil {
		return err
	}

	sess := p.configEditors.get(name)
	p.configEditors.mu.Lock()
	sess.attached++
	p.configEditors.mu.Unlock()
	defer func() {
		p.configEditors.mu.Lock()
		sess.attached--
		sess.lastDetached = time.Now()
		p.configEditors.mu.Unlock()
	}()

	script := `cd ` + configEditorDir + `
for d in ` + configEditorToolsRoot + `/usr/share/vim/vim*; do [ -d "$d" ] && export VIMRUNTIME="$d"; done
if command -v bash >/dev/null 2>&1; then exec bash --norc; fi
exec sh`

	req := p.k8s.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(pod.Namespace).
		Name(pod.Name).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: configEditorContainer,
			Command:   []string{"/bin/sh", "-c", script},
			Stdin:     true,
			Stdout:    true,
			Stderr:    true,
			TTY:       true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("creating exec stream: %w", err)
	}
	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:             stdin,
		Stdout:            stdout,
		Tty:               true,
		TerminalSizeQueue: sizeQueue,
	})
}

// SaveEditSession re-tars the editor pod's config directory and writes it back --
// over name itself (saveAs empty), or as a brand-new saved config saveAs
// (same agent type and source instance as name, which stays untouched).
// Either way the session ends: the pod is deleted once the save lands.
func (p *Provisioner) SaveEditSession(ctx context.Context, name, saveAs string) (*SavedConfig, error) {
	cfg, err := p.savedConfigs.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if saveAs == name {
		saveAs = ""
	}
	if saveAs != "" {
		if err := validateSavedConfigName(saveAs); err != nil {
			return nil, err
		}
	}

	sess := p.configEditors.get(name)
	sess.lock.Lock()
	defer sess.lock.Unlock()

	pod, err := p.resolveEditSession(ctx, name)
	if err != nil {
		return nil, err
	}

	stdout, err := p.execPipedStdout(ctx, pod.Namespace, pod.Name, configEditorContainer,
		[]string{"tar", "czf", "-", "-C", configEditorDir, "."})
	if err != nil {
		return nil, fmt.Errorf("starting config export: %w", err)
	}
	defer stdout.Close()

	var saved *SavedConfig
	if saveAs == "" {
		saved, err = p.savedConfigs.Overwrite(ctx, name, stdout)
	} else {
		saved, err = p.savedConfigs.Save(ctx, saveAs, cfg.AgentType, cfg.SourceInstance, stdout)
	}
	if err != nil {
		return nil, err
	}

	if err := p.deleteConfigEditorPod(ctx, name); err != nil {
		log.Printf("config editor %q: saved, but failed to delete the editor pod (the reaper will retry): %v", name, err)
	}
	return saved, nil
}

// DiscardEditSession ends name's session without saving anything.
func (p *Provisioner) DiscardEditSession(ctx context.Context, name string) error {
	sess := p.configEditors.get(name)
	sess.lock.Lock()
	defer sess.lock.Unlock()

	pod, err := p.findConfigEditorPod(ctx, name)
	if err != nil {
		return err
	}
	if pod == nil {
		return ErrEditSessionNotFound
	}
	return p.deleteConfigEditorPod(ctx, name)
}

func (p *Provisioner) deleteConfigEditorPod(ctx context.Context, name string) error {
	p.configEditors.setReady(p.configEditors.get(name), false)
	err := p.k8s.CoreV1().Pods(p.store.namespace).Delete(ctx, configEditorPodName(name), metav1.DeleteOptions{GracePeriodSeconds: ptrInt64(0)})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting config editor pod: %w", err)
	}
	return nil
}

func (p *Provisioner) waitForPodGone(ctx context.Context, namespace, podName string) error {
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		_, err := p.k8s.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("pod %q still present after a minute", podName)
}

// hasEditSession reports whether name has any editor pod at all (ready or
// not) -- what DeleteSavedConfig refuses on.
func (p *Provisioner) hasEditSession(ctx context.Context, name string) (bool, error) {
	pod, err := p.findConfigEditorPod(ctx, name)
	return pod != nil && pod.DeletionTimestamp == nil, err
}

func (p *Provisioner) listConfigEditorPods(ctx context.Context) ([]corev1.Pod, error) {
	list, err := p.k8s.CoreV1().Pods(p.store.namespace).List(ctx, metav1.ListOptions{LabelSelector: configEditorLabel})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

// CleanupConfigEditors deletes every editor pod -- run once at startup,
// when no in-memory session state exists for any of them, so they're
// leftovers from a previous AgentHive process (crash recovery).
func (p *Provisioner) CleanupConfigEditors(ctx context.Context) {
	pods, err := p.listConfigEditorPods(ctx)
	if err != nil {
		log.Printf("config editor cleanup: listing pods: %v", err)
		return
	}
	for _, pod := range pods {
		log.Printf("config editor cleanup: deleting leftover pod %q", pod.Name)
		if err := p.deleteConfigEditorPod(ctx, pod.Labels[configEditorLabel]); err != nil {
			log.Printf("config editor cleanup: %v", err)
		}
	}
}

// RunConfigEditorReaper discards sessions nobody's attached to for
// configEditorIdleTimeout, plus any pod already past its deadline (the
// kubelet stops it, but the pod object stays until someone deletes it).
// Blocks until ctx is done.
func (p *Provisioner) RunConfigEditorReaper(ctx context.Context) {
	ticker := time.NewTicker(configEditorReapEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pods, err := p.listConfigEditorPods(ctx)
		if err != nil {
			log.Printf("config editor reaper: listing pods: %v", err)
			continue
		}
		for _, pod := range pods {
			name := pod.Labels[configEditorLabel]
			sess := p.configEditors.get(name)
			p.configEditors.mu.Lock()
			idle := sess.attached == 0 && time.Since(sess.lastDetached) > configEditorIdleTimeout
			p.configEditors.mu.Unlock()
			if !idle && podUsable(&pod) {
				continue
			}
			if !sess.lock.TryLock() {
				continue // a start/save/discard is in flight -- next tick
			}
			log.Printf("config editor reaper: discarding session %q (idle or expired)", name)
			if err := p.deleteConfigEditorPod(ctx, name); err != nil {
				log.Printf("config editor reaper: %v", err)
			}
			sess.lock.Unlock()
		}
	}
}
