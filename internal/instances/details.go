package instances

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Details is the live view of an instance's Kubernetes objects behind the
// agent page's Status tab (issue #42): its pods and their containers, its
// PVCs, and recent events. Read on request, never cached and never part of
// the instance list.
//
// It never includes Secret contents or env values. Container log tails and
// event messages are passed through redactURLCredentials.
type Details struct {
	Pods    []PodDetails    `json:"pods"`
	Volumes []VolumeDetails `json:"volumes"`
	Events  []EventDetails  `json:"events"`
	// Errors are the parts that couldn't be read (RBAC, API errors);
	// the rest is still returned.
	Errors    []string  `json:"errors,omitempty"`
	FetchedAt time.Time `json:"fetchedAt"`
}

type PodDetails struct {
	Name string `json:"name"`
	// Namespace is the Kubernetes namespace this pod runs in. For the
	// agent's own pod this is spec.Namespace; for buildkitd it is
	// spec.Namespace+"-build", etc.
	Namespace  string `json:"namespace"`
	// Workload marks the agent's own pod (StatefulSet replica or task
	// Job pod), as opposed to the clone Job's, buildkitd's, ...
	Workload   bool               `json:"workload"`
	Phase      string             `json:"phase"`
	Node       string             `json:"node,omitempty"`
	StartedAt  *metav1.Time       `json:"startedAt,omitempty"`
	Restarts   int32              `json:"restarts"`
	Reason     string             `json:"reason,omitempty"`
	Conditions []PodCondition     `json:"conditions,omitempty"`
	Containers []ContainerDetails `json:"containers"`
}

type PodCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

type ContainerDetails struct {
	Name  string `json:"name"`
	Init  bool   `json:"init,omitempty"`
	Image string `json:"image"`
	// State is waiting, running or terminated.
	State     string       `json:"state"`
	Reason    string       `json:"reason,omitempty"`
	Message   string       `json:"message,omitempty"`
	ExitCode  *int32       `json:"exitCode,omitempty"`
	Ready     bool         `json:"ready"`
	Restarts  int32        `json:"restarts"`
	StartedAt *metav1.Time `json:"startedAt,omitempty"`
	// LastReason/LastExitCode describe the previous run, after a restart.
	LastReason   string `json:"lastReason,omitempty"`
	LastExitCode *int32 `json:"lastExitCode,omitempty"`
	// LogTail is the end of the log of a container that's crashing or
	// failed: its previous run's when it restarted. Empty otherwise.
	LogTail string `json:"logTail,omitempty"`
}

type VolumeDetails struct {
	Name         string `json:"name"`
	Namespace    string `json:"namespace"`
	Phase        string `json:"phase"`
	Size         string `json:"size,omitempty"`
	StorageClass string `json:"storageClass,omitempty"`
}

type EventDetails struct {
	Time      *metav1.Time `json:"time,omitempty"`
	Type      string       `json:"type"`
	Reason    string       `json:"reason"`
	Object    string       `json:"object"`
	Namespace string       `json:"namespace"`
	Message   string       `json:"message"`
	Count     int32        `json:"count,omitempty"`
}

const (
	detailsMaxEvents   = 20
	detailsLogLines    = 20
	detailsLogMaxBytes = 8 * 1024
)

// detailsNamespaces returns the namespaces where AgentHive installs
// workloads for this instance: the agent namespace, the build namespace
// (when buildkit is enabled), and capability namespaces (when extension
// capabilities with their own namespace are enabled). The k8s-sandbox
// namespace is excluded: those are the agent's own workloads (#753).
// Namespaces that don't exist yet are skipped quietly.
func (p *Provisioner) detailsNamespaces(ctx context.Context, spec StoredSpec) []string {
	ns := []string{spec.Namespace}
	if spec.BuildkitEnabled {
		ns = append(ns, spec.buildNamespace())
	}
	if p.extensionRenderer != nil {
		for id, raw := range spec.Capabilities {
			if raw == nil || string(raw) == "null" || isHardcodedCatalogID(id) {
				continue
			}
			cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
			if err != nil || cap.Spec.Namespace == nil || cap.Spec.ShortName == "" {
				continue
			}
			ns = append(ns, capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName))
		}
	}
	return ns
}

// detailsEventNamespaces returns all namespaces whose events should appear
// in Details: the workload namespaces (from detailsNamespaces) plus the
// k8s-sandbox namespace (if enabled).
func (p *Provisioner) detailsEventNamespaces(ctx context.Context, spec StoredSpec) []string {
	ns := p.detailsNamespaces(ctx, spec)
	if spec.K8sSandboxNamespace != "" {
		ns = append(ns, spec.K8sSandboxNamespace)
	}
	return ns
}

// Details reads the live state of instance name's Kubernetes objects.
func (p *Provisioner) Details(ctx context.Context, id string) (*Details, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d := &Details{Pods: []PodDetails{}, Volumes: []VolumeDetails{}, Events: []EventDetails{}, FetchedAt: time.Now().UTC()}
	if spec.Namespace == "" {
		return d, nil
	}

	// Pods and volumes from all workload namespaces (agent, build,
	// capability namespaces). The agent's own namespace first.
	workloadNS := p.detailsNamespaces(ctx, *spec)
	agentPods := []PodDetails{}
	otherPods := []PodDetails{}
	for idx, ns := range workloadNS {
		pods, err := p.k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			d.Errors = append(d.Errors, fmt.Sprintf("listing pods in %s: %v", ns, err))
			continue
		}
		for i := range pods.Items {
			pd := p.podDetails(ctx, *spec, &pods.Items[i])
			pd.Namespace = ns
			if idx == 0 {
				agentPods = append(agentPods, pd)
			} else {
				otherPods = append(otherPods, pd)
			}
		}
	}
	// Sort within each group: workload first, then by name; other groups
	// by namespace then name.
	sort.SliceStable(agentPods, func(i, j int) bool {
		if agentPods[i].Workload != agentPods[j].Workload {
			return agentPods[i].Workload
		}
		return agentPods[i].Name < agentPods[j].Name
	})
	sort.SliceStable(otherPods, func(i, j int) bool {
		if otherPods[i].Namespace != otherPods[j].Namespace {
			return otherPods[i].Namespace < otherPods[j].Namespace
		}
		return otherPods[i].Name < otherPods[j].Name
	})
	d.Pods = append(agentPods, otherPods...)

	for _, ns := range workloadNS {
		pvcs, err := p.k8s.CoreV1().PersistentVolumeClaims(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			d.Errors = append(d.Errors, fmt.Sprintf("listing volumes in %s: %v", ns, err))
			continue
		}
		for _, pvc := range pvcs.Items {
			v := VolumeDetails{Name: pvc.Name, Namespace: ns, Phase: string(pvc.Status.Phase)}
			if q, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok {
				v.Size = q.String()
			} else if q, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
				v.Size = q.String()
			}
			if pvc.Spec.StorageClassName != nil {
				v.StorageClass = *pvc.Spec.StorageClassName
			}
			d.Volumes = append(d.Volumes, v)
		}
	}
	sort.Slice(d.Volumes, func(i, j int) bool {
		if d.Volumes[i].Namespace != d.Volumes[j].Namespace {
			return d.Volumes[i].Namespace < d.Volumes[j].Namespace
		}
		return d.Volumes[i].Name < d.Volumes[j].Name
	})

	// Events from all namespaces (workload + sandbox).
	eventNS := p.detailsEventNamespaces(ctx, *spec)
	for _, ns := range eventNS {
		events, err := p.k8s.CoreV1().Events(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			d.Errors = append(d.Errors, fmt.Sprintf("listing events in %s: %v", ns, err))
			continue
		}
		for _, e := range events.Items {
			d.Events = append(d.Events, EventDetails{
				Time:      eventTime(e),
				Type:      e.Type,
				Reason:    e.Reason,
				Object:    strings.ToLower(e.InvolvedObject.Kind) + "/" + e.InvolvedObject.Name,
				Namespace: ns,
				Message:   redactURLCredentials(strings.TrimSpace(e.Message)),
				Count:     e.Count,
			})
		}
	}
	sort.SliceStable(d.Events, func(i, j int) bool {
		ti, tj := d.Events[i].Time, d.Events[j].Time
		if ti == nil || tj == nil {
			return tj == nil && ti != nil
		}
		return ti.After(tj.Time)
	})
	if len(d.Events) > detailsMaxEvents {
		d.Events = d.Events[:detailsMaxEvents]
	}
	return d, nil
}

// eventTime is when an event last happened, whichever API generation
// filled it in.
func eventTime(e corev1.Event) *metav1.Time {
	switch {
	case !e.LastTimestamp.IsZero():
		t := e.LastTimestamp
		return &t
	case e.Series != nil && !e.Series.LastObservedTime.IsZero():
		t := metav1.NewTime(e.Series.LastObservedTime.Time)
		return &t
	case !e.EventTime.IsZero():
		t := metav1.NewTime(e.EventTime.Time)
		return &t
	case !e.FirstTimestamp.IsZero():
		t := e.FirstTimestamp
		return &t
	}
	return nil
}

func (p *Provisioner) podDetails(ctx context.Context, spec StoredSpec, pod *corev1.Pod) PodDetails {
	pd := PodDetails{
		Name:       pod.Name,
		Phase:      string(pod.Status.Phase),
		Node:       pod.Spec.NodeName,
		StartedAt:  pod.Status.StartTime,
		Reason:     podReason(pod),
		Containers: []ContainerDetails{},
	}
	if spec.Mode == "task" {
		pd.Workload = pod.Labels["job-name"] == spec.taskJobName()
	} else {
		pd.Workload = pod.Name == spec.podName()
	}
	for _, c := range pod.Status.Conditions {
		pd.Conditions = append(pd.Conditions, PodCondition{Type: string(c.Type), Status: string(c.Status), Reason: c.Reason, Message: oneLine(c.Message)})
	}
	images := map[string]string{}
	for _, c := range pod.Spec.InitContainers {
		images[c.Name] = c.Image
	}
	for _, c := range pod.Spec.Containers {
		images[c.Name] = c.Image
	}
	add := func(statuses []corev1.ContainerStatus, specs []corev1.Container, init bool) {
		seen := map[string]bool{}
		for _, cs := range statuses {
			seen[cs.Name] = true
			pd.Restarts += cs.RestartCount
			pd.Containers = append(pd.Containers, p.containerDetails(ctx, pod, cs, init))
		}
		// Containers without a status yet (pod not scheduled).
		for _, c := range specs {
			if !seen[c.Name] {
				pd.Containers = append(pd.Containers, ContainerDetails{Name: c.Name, Init: init, Image: c.Image, State: "waiting"})
			}
		}
	}
	add(pod.Status.InitContainerStatuses, pod.Spec.InitContainers, true)
	add(pod.Status.ContainerStatuses, pod.Spec.Containers, false)
	for i := range pd.Containers {
		if img := images[pd.Containers[i].Name]; img != "" {
			// The spec's image, as written in the chart: the status's
			// can be a resolved digest.
			pd.Containers[i].Image = img
		}
	}
	return pd
}

func (p *Provisioner) containerDetails(ctx context.Context, pod *corev1.Pod, cs corev1.ContainerStatus, init bool) ContainerDetails {
	cd := ContainerDetails{Name: cs.Name, Init: init, Image: cs.Image, Ready: cs.Ready, Restarts: cs.RestartCount}
	switch {
	case cs.State.Waiting != nil:
		cd.State, cd.Reason, cd.Message = "waiting", cs.State.Waiting.Reason, oneLine(cs.State.Waiting.Message)
	case cs.State.Running != nil:
		cd.State = "running"
		t := cs.State.Running.StartedAt
		cd.StartedAt = &t
	case cs.State.Terminated != nil:
		t := cs.State.Terminated
		code := t.ExitCode
		cd.State, cd.Reason, cd.ExitCode = "terminated", t.Reason, &code
		// The termination message is the container's own (the clone
		// Job's report, say); keep it to one readable block.
		cd.Message = redactURLCredentials(strings.ReplaceAll(strings.TrimSpace(t.Message), "\037", " "))
	}
	if t := cs.LastTerminationState.Terminated; t != nil {
		code := t.ExitCode
		cd.LastReason, cd.LastExitCode = t.Reason, &code
	}

	// The log of a container that's crashing or failed is usually the
	// only place that says why. Its previous run's, if it restarted.
	crashing := cs.State.Waiting != nil && cs.State.Waiting.Reason == "CrashLoopBackOff"
	failed := cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0
	if crashing || failed {
		cd.LogTail = p.logTail(ctx, pod, cs.Name, crashing && cs.RestartCount > 0)
	}
	return cd
}

func (p *Provisioner) logTail(ctx context.Context, pod *corev1.Pod, container string, previous bool) string {
	lines, limit := int64(detailsLogLines), int64(detailsLogMaxBytes)
	stream, err := p.k8s.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
		Container: container, Previous: previous, TailLines: &lines, LimitBytes: &limit,
	}).Stream(ctx)
	if err != nil {
		return ""
	}
	defer stream.Close()
	b, err := io.ReadAll(io.LimitReader(stream, detailsLogMaxBytes))
	if err != nil {
		return ""
	}
	return redactURLCredentials(ansiEscape.ReplaceAllString(strings.TrimRight(string(b), "\n"), ""))
}

// ansiEscape matches terminal escape sequences (colors, cursor moves) that
// agents print to their logs.
var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
