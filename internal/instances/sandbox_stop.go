package instances

import (
	"context"
	"fmt"
	"log"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	_ "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const stoppedReplicasAnnotation = "agenthive.io/stopped-replicas"

// SandboxStopPreview is the response for GET /api/instances/{id}/stop-preview.
type SandboxStopPreview struct {
	SandboxNamespace string                `json:"sandboxNamespace,omitempty"`
	Scaled           []SandboxWorkloadInfo `json:"scaled"`
	LeftRunning      []SandboxWorkloadInfo `json:"leftRunning"`
}

type SandboxWorkloadInfo struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Replicas int32  `json:"replicas,omitempty"`
	Source   string `json:"source,omitempty"`
}

// StopPreview returns the list of sandbox workloads that would be scaled
// and those that would keep running.
func (p *Provisioner) StopPreview(ctx context.Context, spec StoredSpec) (*SandboxStopPreview, error) {
	ns := spec.sandboxNamespace()
	if !spec.K8sSandboxEnabled || ns == "" {
		return &SandboxStopPreview{}, nil
	}

	daemonSets, _ := p.k8s.AppsV1().DaemonSets(ns).List(ctx, metav1.ListOptions{})
	replicaSets, _ := p.k8s.AppsV1().ReplicaSets(ns).List(ctx, metav1.ListOptions{})
	cronJobs, _ := p.k8s.BatchV1().CronJobs(ns).List(ctx, metav1.ListOptions{})
	pods, _ := p.k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	deployments, _ := p.k8s.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	statefulSets, _ := p.k8s.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})

	var scaled, leftRunning []SandboxWorkloadInfo

	for i := range deployments.Items {
		d := &deployments.Items[i]
		replicas := int32(1)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		scaled = append(scaled, SandboxWorkloadInfo{Kind: "Deployment", Name: d.Name, Replicas: replicas})
	}
	for i := range statefulSets.Items {
		s := &statefulSets.Items[i]
		replicas := int32(1)
		if s.Spec.Replicas != nil {
			replicas = *s.Spec.Replicas
		}
		scaled = append(scaled, SandboxWorkloadInfo{Kind: "StatefulSet", Name: s.Name, Replicas: replicas})
	}

	for i := range daemonSets.Items {
		ds := &daemonSets.Items[i]
		leftRunning = append(leftRunning, SandboxWorkloadInfo{Kind: "DaemonSet", Name: ds.Name})
	}

	for i := range replicaSets.Items {
		rs := &replicaSets.Items[i]
		if hasDeploymentOwner(rs.OwnerReferences) {
			continue
		}
		replicas := int32(1)
		if rs.Spec.Replicas != nil {
			replicas = *rs.Spec.Replicas
		}
		leftRunning = append(leftRunning, SandboxWorkloadInfo{Kind: "ReplicaSet", Name: rs.Name, Replicas: replicas})
	}

	for i := range cronJobs.Items {
		cj := &cronJobs.Items[i]
		leftRunning = append(leftRunning, SandboxWorkloadInfo{Kind: "CronJob", Name: cj.Name})
	}

	for i := range pods.Items {
		pod := &pods.Items[i]
		if len(pod.OwnerReferences) == 0 {
			leftRunning = append(leftRunning, SandboxWorkloadInfo{Kind: "Pod", Name: pod.Name})
		}
	}

	return &SandboxStopPreview{
		SandboxNamespace: ns,
		Scaled:           scaled,
		LeftRunning:      leftRunning,
	}, nil
}

func hasDeploymentOwner(refs []metav1.OwnerReference) bool {
	for _, ref := range refs {
		if ref.Kind == "Deployment" {
			return true
		}
	}
	return false
}

// ScaleSandboxToZero scales all Deployments and StatefulSets in the sandbox
// to 0, saving the original replica count in an annotation.
func (p *Provisioner) ScaleSandboxToZero(ctx context.Context, spec StoredSpec) error {
	ns := spec.sandboxNamespace()
	if !spec.K8sSandboxEnabled || ns == "" {
		return nil
	}

	deployments, err := p.k8s.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing Deployments in sandbox: %w", err)
	}
	for i := range deployments.Items {
		d := &deployments.Items[i]
		if err := p.scaleWorkloadToZero(ctx, d, ns, "Deployment"); err != nil {
			return err
		}
	}

	statefulSets, err := p.k8s.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing StatefulSets in sandbox: %w", err)
	}
	for i := range statefulSets.Items {
		s := &statefulSets.Items[i]
		if err := p.scaleWorkloadToZero(ctx, s, ns, "StatefulSet"); err != nil {
			return err
		}
	}

	return nil
}

func (p *Provisioner) scaleWorkloadToZero(ctx context.Context, obj interface{}, ns, kind string) error {
	var replicas int32
	var annotations map[string]string
	var name string

	switch w := obj.(type) {
	case *appsv1.Deployment:
		name = w.Name
		replicas = int32(1)
		if w.Spec.Replicas != nil {
			replicas = *w.Spec.Replicas
		}
		annotations = w.Annotations
	case *appsv1.StatefulSet:
		name = w.Name
		replicas = int32(1)
		if w.Spec.Replicas != nil {
			replicas = *w.Spec.Replicas
		}
		annotations = w.Annotations
	default:
		return fmt.Errorf("unsupported workload kind %q", kind)
	}

	if annotations == nil {
		annotations = make(map[string]string)
	}
	annotations[stoppedReplicasAnnotation] = strconv.Itoa(int(replicas))

	zero := int32(0)
	switch w := obj.(type) {
	case *appsv1.Deployment:
		w.Annotations = annotations
		w.Spec.Replicas = &zero
		if _, err := p.k8s.AppsV1().Deployments(ns).Update(ctx, w, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("scaling Deployment %s to 0: %w", name, err)
		}
	case *appsv1.StatefulSet:
		w.Annotations = annotations
		w.Spec.Replicas = &zero
		if _, err := p.k8s.AppsV1().StatefulSets(ns).Update(ctx, w, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("scaling StatefulSet %s to 0: %w", name, err)
		}
	}

	log.Printf("sandbox: scaled %s/%s to 0 (was %d)", ns, name, replicas)
	return nil
}

// ScaleSandboxRestore restores Deployments and StatefulSets in the sandbox
// to their pre-stop replica count from the annotation.
func (p *Provisioner) ScaleSandboxRestore(ctx context.Context, spec StoredSpec) error {
	ns := spec.sandboxNamespace()
	if !spec.K8sSandboxEnabled || ns == "" {
		return nil
	}

	deployments, err := p.k8s.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing Deployments in sandbox: %w", err)
	}
	for i := range deployments.Items {
		d := &deployments.Items[i]
		if err := p.restoreWorkloadReplicas(ctx, d, ns, "Deployment"); err != nil {
			return err
		}
	}

	statefulSets, err := p.k8s.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing StatefulSets in sandbox: %w", err)
	}
	for i := range statefulSets.Items {
		s := &statefulSets.Items[i]
		if err := p.restoreWorkloadReplicas(ctx, s, ns, "StatefulSet"); err != nil {
			return err
		}
	}

	return nil
}

func (p *Provisioner) restoreWorkloadReplicas(ctx context.Context, obj interface{}, ns, kind string) error {
	var annotations map[string]string
	var name string

	switch w := obj.(type) {
	case *appsv1.Deployment:
		name = w.Name
		annotations = w.Annotations
	case *appsv1.StatefulSet:
		name = w.Name
		annotations = w.Annotations
	default:
		return fmt.Errorf("unsupported workload kind %q", kind)
	}

	saved, ok := annotations[stoppedReplicasAnnotation]
	if !ok {
		log.Printf("sandbox: %s/%s has no %s annotation, leaving as-is", ns, name, stoppedReplicasAnnotation)
		return nil
	}

	replicas, err := strconv.ParseInt(saved, 10, 32)
	if err != nil {
		return fmt.Errorf("parsing %s annotation on %s/%s: %w", stoppedReplicasAnnotation, ns, name, err)
	}

	r := int32(replicas)
	delete(annotations, stoppedReplicasAnnotation)

	switch w := obj.(type) {
	case *appsv1.Deployment:
		w.Annotations = annotations
		w.Spec.Replicas = &r
		if _, err := p.k8s.AppsV1().Deployments(ns).Update(ctx, w, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("restoring Deployment %s to %d: %w", name, r, err)
		}
	case *appsv1.StatefulSet:
		w.Annotations = annotations
		w.Spec.Replicas = &r
		if _, err := p.k8s.AppsV1().StatefulSets(ns).Update(ctx, w, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("restoring StatefulSet %s to %d: %w", name, r, err)
		}
	}

	log.Printf("sandbox: restored %s/%s to %d replicas", ns, name, r)
	return nil
}
