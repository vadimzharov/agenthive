package agenthivetls

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	ManagedByLabel = "app.kubernetes.io/managed-by"
	ManagedByValue = "agenthive"
)

// Controller refreshes the serving certificate and distributes the public CA.
type Controller struct {
	Client                            kubernetes.Interface
	Namespace, Service, ClusterDomain string
	Enabled                           bool
	CertManagerEnabled                bool
	ExternalCA                        []byte
	Dynamic                           dynamic.Interface
	GracePeriod, RetireAfter          time.Duration
}

func (c Controller) Start(ctx context.Context) {
	c.reconcile(ctx)
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.reconcile(ctx)
		}
	}
}

func (c Controller) reconcile(ctx context.Context) {
	if !c.Enabled {
		c.removePublished(ctx)
		return
	}
	sec, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		sec, err = EnsureSecret(c.Client, c.Namespace, c.Service, c.ClusterDomain)
	}
	if err != nil {
		log.Printf("internal TLS: reading certificate Secret: %v", err)
		return
	}
	if LeafNeedsRenewal(sec, time.Now()) {
		if err = RenewLeaf(sec, c.Service, c.Namespace, c.ClusterDomain, time.Now()); err == nil {
			_, err = c.Client.CoreV1().Secrets(c.Namespace).Update(ctx, sec, metav1.UpdateOptions{})
		}
		if err != nil {
			log.Printf("internal TLS: renewing serving certificate: %v", err)
			return
		}
		sec, err = c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{})
		if err != nil {
			return
		}
	}
	if err = c.reconcileActive(ctx, sec); err != nil {
		log.Printf("internal TLS: certificate transition: %v", err)
	}
}

const switchStateName = "agenthive-internal-tls-switch"

func (c Controller) reconcileActive(ctx context.Context, builtin *corev1.Secret) error {
	target, source := builtin, "builtin"
	if c.CertManagerEnabled {
		ready, reason := c.certificateReady(ctx)
		candidate, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, CertManagerSecretName, metav1.GetOptions{})
		if err == nil {
			ca := candidate.Data["ca.crt"]
			if len(ca) == 0 {
				ca = c.ExternalCA
			}
			if ready && len(candidate.Data["tls.crt"]) > 0 && len(candidate.Data["tls.key"]) > 0 && len(ca) > 0 {
				candidate.Data["ca.crt"] = ca
				target, source = candidate, "cert-manager"
			} else {
				log.Printf("internal TLS: cert-manager certificate not ready: %s, still using the built-in certificate", reason)
			}
		} else if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	active, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		active, err = EnsureActiveSecret(c.Client, c.Namespace, builtin)
	}
	if err != nil {
		return err
	}
	state, err := c.loadSwitchState(ctx, active)
	if err != nil {
		return err
	}
	next, bundle, activate := AdvanceSwitch(state, source, target.Data["ca.crt"], time.Now(), c.GracePeriod, c.RetireAfter)
	if err := c.publish(ctx, bundle); err != nil {
		return err
	}
	if activate || (next.Phase == SwitchStable && next.ActiveSource == source && !sameLeaf(active.Data["tls.crt"], target.Data["tls.crt"])) {
		if err := copyActive(c.Client, c.Namespace, target); err != nil {
			return err
		}
	}
	return c.saveSwitchState(ctx, next)
}

func (c Controller) certificateReady(ctx context.Context) (bool, string) {
	if c.Dynamic == nil {
		return false, "Certificate status reader is unavailable"
	}
	gvr := schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	obj, err := c.Dynamic.Resource(gvr).Namespace(c.Namespace).Get(ctx, "agenthive-internal-tls", metav1.GetOptions{})
	if err != nil {
		return false, err.Error()
	}
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, item := range conditions {
		condition, ok := item.(map[string]interface{})
		if !ok || condition["type"] != "Ready" {
			continue
		}
		if condition["status"] == "True" {
			return true, "Ready"
		}
		reason, _ := condition["reason"].(string)
		message, _ := condition["message"].(string)
		if reason == "" {
			reason = "not Ready"
		}
		if message != "" {
			return false, reason + ": " + message
		}
		return false, reason
	}
	return false, "Ready condition is not present"
}

func sameLeaf(a, b []byte) bool { return string(a) == string(b) }

func (c Controller) loadSwitchState(ctx context.Context, active *corev1.Secret) (SwitchState, error) {
	cm, err := c.Client.CoreV1().ConfigMaps(c.Namespace).Get(ctx, switchStateName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		builtin, getErr := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{})
		if getErr != nil {
			return SwitchState{}, getErr
		}
		_ = active
		return SwitchState{Phase: SwitchStable, ActiveSource: "builtin", NewCA: NormalizeBundle(builtin.Data["ca.crt"])}, nil
	}
	if err != nil {
		return SwitchState{}, err
	}
	d := cm.Data
	started, _ := time.Parse(time.RFC3339Nano, d["startedAt"])
	return SwitchState{Phase: SwitchPhase(d["phase"]), ActiveSource: d["activeSource"], TargetSource: d["targetSource"], OldCA: d["oldCA"], NewCA: d["newCA"], StartedAt: started}, nil
}

func (c Controller) saveSwitchState(ctx context.Context, state SwitchState) error {
	d := map[string]string{"phase": string(state.Phase), "activeSource": state.ActiveSource, "targetSource": state.TargetSource, "oldCA": state.OldCA, "newCA": state.NewCA, "startedAt": state.StartedAt.Format(time.RFC3339Nano)}
	cms := c.Client.CoreV1().ConfigMaps(c.Namespace)
	cm, err := cms.Get(ctx, switchStateName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: switchStateName}, Data: d}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return c.saveSwitchState(ctx, state)
		}
		return err
	}
	if err != nil {
		return err
	}
	cm.Data = d
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

func (c Controller) publish(ctx context.Context, ca []byte) error {
	nss, err := c.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: ManagedByLabel + "=" + ManagedByValue + ",!agenthive.io/capability"})
	if err != nil {
		return err
	}
	var failures []error
	for i := range nss.Items {
		if err := c.publishNamespace(ctx, nss.Items[i].Name, ca); err != nil {
			wrapped := fmt.Errorf("namespace %s: %w", nss.Items[i].Name, err)
			log.Printf("internal TLS: publishing CA: %v", wrapped)
			failures = append(failures, wrapped)
		}
	}
	return errors.Join(failures...)
}

func (c Controller) PublishNamespace(ctx context.Context, namespace string) error {
	sec, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	ca := sec.Data["ca.crt"]
	state, err := c.Client.CoreV1().ConfigMaps(c.Namespace).Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil {
		switch SwitchPhase(state.Data["phase"]) {
		case SwitchOverlap, SwitchRetiring:
			ca = []byte(state.Data["oldCA"] + state.Data["newCA"])
		case SwitchStable:
			ca = []byte(state.Data["newCA"])
		}
	}
	return c.publishNamespace(ctx, namespace, ca)
}

func (c Controller) publishNamespace(ctx context.Context, namespace string, ca []byte) error {
	cms := c.Client.CoreV1().ConfigMaps(namespace)
	cm, err := cms.Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: CAConfigMapName}, Data: map[string]string{"ca.crt": string(ca)}}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return c.publishNamespace(ctx, namespace, ca)
		}
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	if cm.Data["ca.crt"] == string(ca) {
		return nil
	}
	cm.Data["ca.crt"] = string(ca)
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

func (c Controller) removePublished(ctx context.Context) {
	nss, err := c.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: ManagedByLabel + "=" + ManagedByValue + ",!agenthive.io/capability"})
	if err != nil {
		return
	}
	for i := range nss.Items {
		err := c.Client.CoreV1().ConfigMaps(nss.Items[i].Name).Delete(ctx, CAConfigMapName, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			log.Printf("internal TLS: removing CA from %s: %v", nss.Items[i].Name, err)
		}
	}
}
