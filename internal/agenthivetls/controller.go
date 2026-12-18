package agenthivetls

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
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
	CAConfigMap, CASecret, CAKey      string
	Dynamic                           dynamic.Interface
	GracePeriod, RetireAfter          time.Duration
	CAValidity, RenewBefore           time.Duration
	Wake                              chan struct{}
	Now                               func() time.Time
	statusReason                      string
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
		case <-c.Wake:
			c.reconcile(ctx)
		}
	}
}

func (c Controller) reconcile(ctx context.Context) {
	rotationMu.Lock()
	defer rotationMu.Unlock()
	c.reconcileLocked(ctx)
}

var rotationMu sync.Mutex

func (c Controller) reconcileLocked(ctx context.Context) {
	if !c.Enabled {
		c.removePublished(ctx)
		return
	}
	sec, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		sec, err = EnsureSecretWithCAValidity(c.Client, c.Namespace, c.Service, c.ClusterDomain, c.caValidity())
	}
	if err != nil {
		log.Printf("internal TLS: reading certificate Secret: %v", err)
		return
	}
	if !c.CertManagerEnabled {
		state, stateErr := c.loadSwitchState(ctx, nil)
		if stateErr != nil {
			log.Printf("internal TLS: reading rotation state: %v", stateErr)
			return
		}
		if state.Phase == "" {
			state.Phase = SwitchStable
		}
		if state.Phase == SwitchStable {
			expiry, expiryErr := CAExpiry(sec)
			threshold := c.renewBefore()
			now := time.Now()
			if c.Now != nil {
				now = c.Now()
			}
			if expiryErr == nil && !now.Add(threshold).Before(expiry) {
				sec, _, err = c.beginBuiltinRotation(ctx, sec, state, now)
				if err != nil {
					log.Printf("internal TLS: automatic CA rotation: %v", err)
					return
				}
			}
		}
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

// RequestRotation persists a replacement built-in CA. Reconcile owns the
// trust publication and serving transition after this atomic Secret update.
func (c Controller) RequestRotation(ctx context.Context) (map[string]interface{}, string, error) {
	rotationMu.Lock()
	defer rotationMu.Unlock()
	if c.CertManagerEnabled {
		return nil, "cert_manager", nil
	}
	state, err := c.loadSwitchState(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	if state.Phase == SwitchOverlap || state.Phase == SwitchRetiring {
		return nil, "switch_in_progress", nil
	}
	sec, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{})
	if err != nil {
		return nil, "", err
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	_, _, err = c.beginBuiltinRotation(ctx, sec, state, now)
	if err != nil {
		return nil, "", err
	}
	if c.Wake != nil {
		select {
		case c.Wake <- struct{}{}:
		default:
		}
	}
	return c.Status(ctx), "", nil
}

// RequestRetire moves a retiring switch to stable immediately, publishing
// a bundle with only the new CA. Callers hold rotationMu.
func (c Controller) RequestRetire(ctx context.Context) (map[string]interface{}, string, error) {
	rotationMu.Lock()
	defer rotationMu.Unlock()
	if c.CertManagerEnabled {
		return nil, "cert_manager", nil
	}
	state, err := c.loadSwitchState(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	if state.Phase != SwitchRetiring {
		return nil, "not_retiring", nil
	}
	next, bundle, changed := RetireNow(state)
	if !changed {
		return nil, "not_retiring", nil
	}
	if err := c.saveSwitchState(ctx, next); err != nil {
		return nil, "", err
	}
	if _, err := c.publish(ctx, bundle); err != nil {
		return nil, "", err
	}
	if c.Wake != nil {
		select {
		case c.Wake <- struct{}{}:
		default:
		}
	}
	return c.Status(ctx), "", nil
}

// beginBuiltinRotation records the current CA durably before replacing the
// source Secret, then records the overlap. Callers must hold rotationMu.
func (c Controller) beginBuiltinRotation(ctx context.Context, sec *corev1.Secret, state SwitchState, now time.Time) (*corev1.Secret, SwitchState, error) {
	oldCA := state.NewCA
	if oldCA == "" {
		oldCA = NormalizeBundle(sec.Data["ca.crt"])
	}
	if state.ActiveSource == "" {
		state.ActiveSource = "builtin"
	}
	state.Phase, state.NewCA, state.OldCA = SwitchStable, oldCA, ""
	if err := c.saveSwitchState(ctx, state); err != nil {
		return nil, SwitchState{}, fmt.Errorf("saving current CA before replacement: %w", err)
	}
	replacement, err := GenerateWithCAValidity(c.Service, c.Namespace, c.ClusterDomain, now, c.caValidity())
	if err != nil {
		return nil, SwitchState{}, err
	}
	replacement.ObjectMeta = *sec.ObjectMeta.DeepCopy()
	if _, err := c.Client.CoreV1().Secrets(c.Namespace).Update(ctx, replacement, metav1.UpdateOptions{}); err != nil {
		return nil, SwitchState{}, fmt.Errorf("saving replacement CA: %w", err)
	}
	pending := SwitchState{Phase: SwitchOverlap, ActiveSource: state.ActiveSource, TargetSource: "builtin", OldCA: oldCA, NewCA: NormalizeBundle(replacement.Data["ca.crt"]), StartedAt: now}
	if err := c.saveSwitchState(ctx, pending); err != nil {
		return nil, SwitchState{}, fmt.Errorf("saving CA overlap: %w", err)
	}
	return replacement, pending, nil
}

func (c Controller) caValidity() time.Duration {
	if c.CAValidity > 0 {
		return c.CAValidity
	}
	return CAValidity
}
func (c Controller) renewBefore() time.Duration {
	if c.RenewBefore > 0 {
		return c.RenewBefore
	}
	return 365 * 24 * time.Hour
}

const switchStateName = "agenthive-internal-tls-switch"

func (c Controller) reconcileActive(ctx context.Context, builtin *corev1.Secret) error {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	target, source := builtin, "builtin"
	reason := ""
	if c.CertManagerEnabled {
		ready, notReadyReason := c.certificateReady(ctx)
		candidate, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, CertManagerSecretName, metav1.GetOptions{})
		if err == nil {
			ca := candidate.Data["ca.crt"]
			if len(ca) == 0 {
				ca, err = c.readExternalCA(ctx)
				if err != nil {
					notReadyReason = "caFrom: " + err.Error()
				}
			}
			if ready && len(candidate.Data["tls.crt"]) > 0 && len(candidate.Data["tls.key"]) > 0 && len(ca) > 0 {
				candidate.Data["ca.crt"] = ca
				target, source = candidate, "cert-manager"
			} else {
				reason = "cert-manager certificate not ready: " + notReadyReason + ", still using the built-in certificate"
			}
		} else if err != nil && !apierrors.IsNotFound(err) {
			return err
		} else {
			reason = "cert-manager Secret is missing, still using the built-in certificate"
		}
		if reason == "" && !ready {
			reason = "cert-manager certificate not ready: " + notReadyReason + ", still using the built-in certificate"
		}
		if reason != "" {
			log.Printf("internal TLS: %s", reason)
		}
	}
	c.statusReason = reason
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
	next, bundle, activate := AdvanceSwitch(state, source, target.Data["ca.crt"], now, c.GracePeriod, c.RetireAfter)
	if next.Phase == SwitchOverlap && (state.Phase != SwitchOverlap || next.TargetSource != state.TargetSource || BundleHash([]byte(next.NewCA)) != BundleHash([]byte(state.NewCA))) {
		next.PublishedAt = time.Time{}
	}
	persisted := next
	if state.Phase == SwitchOverlap && next.Phase == SwitchRetiring {
		// Keep the serving source durable until this reconcile confirms every
		// managed namespace still has the overlap bundle.
		persisted.Phase, persisted.ActiveSource, persisted.StartedAt = SwitchOverlap, state.ActiveSource, state.StartedAt
		persisted.PublishedAt = state.PublishedAt
	}
	if err := c.saveSwitchState(ctx, persisted); err != nil {
		return err
	}
	publicationChanged, err := c.publish(ctx, bundle)
	if err != nil {
		persisted.PublishedAt = time.Time{}
		_ = c.saveSwitchState(ctx, persisted)
		return err
	}
	if publicationChanged && state.Phase == SwitchOverlap && next.Phase == SwitchRetiring {
		next.Phase, next.ActiveSource, next.TargetSource = SwitchOverlap, state.ActiveSource, source
		next.StartedAt, next.PublishedAt = state.StartedAt, now
		activate = false
	}
	if next.Phase == SwitchOverlap && (next.PublishedAt.IsZero() || publicationChanged) {
		next.PublishedAt = now
	}
	if next.Phase == SwitchOverlap && !next.PublishedAt.IsZero() && now.Sub(next.PublishedAt) >= c.gracePeriod() {
		next.ActiveSource, next.Phase, next.StartedAt = next.TargetSource, SwitchRetiring, now
		activate = true
	}
	// A changed leaf from the active source can be a same-source CA rotation.
	// Keep serving the old leaf until its replacement CA has been published
	// through the full overlap grace period.
	if activate || (next.Phase != SwitchOverlap && next.ActiveSource == source && !sameLeaf(active.Data["tls.crt"], target.Data["tls.crt"])) {
		if err := copyActive(c.Client, c.Namespace, target); err != nil {
			return err
		}
	}
	return c.saveSwitchState(ctx, next)
}

func (c Controller) gracePeriod() time.Duration {
	if c.GracePeriod > 0 {
		return c.GracePeriod
	}
	return SwitchGracePeriod
}

func (c Controller) readExternalCA(ctx context.Context) ([]byte, error) {
	if c.CAKey == "" {
		return nil, errors.New("no ca.crt or caFrom configured")
	}
	if c.CAConfigMap != "" {
		obj, err := c.Client.CoreV1().ConfigMaps(c.Namespace).Get(ctx, c.CAConfigMap, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		value := obj.Data[c.CAKey]
		if value == "" {
			return nil, fmt.Errorf("key %q is empty or missing", c.CAKey)
		}
		return []byte(value), nil
	}
	if c.CASecret != "" {
		obj, err := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, c.CASecret, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		value := obj.Data[c.CAKey]
		if len(value) == 0 {
			return nil, fmt.Errorf("key %q is empty or missing", c.CAKey)
		}
		return value, nil
	}
	return nil, errors.New("no ca.crt or caFrom configured")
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
	published, _ := time.Parse(time.RFC3339Nano, d["publishedAt"])
	if c.statusReason == "" {
		c.statusReason = d["reason"]
	}
	return SwitchState{Phase: SwitchPhase(d["phase"]), ActiveSource: d["activeSource"], TargetSource: d["targetSource"], OldCA: d["oldCA"], NewCA: d["newCA"], StartedAt: started, PublishedAt: published}, nil
}

func (c Controller) saveSwitchState(ctx context.Context, state SwitchState) error {
	d := map[string]string{"phase": string(state.Phase), "activeSource": state.ActiveSource, "targetSource": state.TargetSource, "oldCA": state.OldCA, "newCA": state.NewCA, "startedAt": timeString(state.StartedAt), "publishedAt": timeString(state.PublishedAt), "reason": c.statusReason}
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

// Status returns operational transition metadata without exposing CA or key material.
func (c Controller) Status(ctx context.Context) map[string]interface{} {
	// Status intentionally does not acquire rotationMu; RequestRotation calls it while holding that lock.
	cm, err := c.Client.CoreV1().ConfigMaps(c.Namespace).Get(ctx, switchStateName, metav1.GetOptions{})
	d := map[string]string{}
	if err == nil {
		d = cm.Data
	} else {
		if builtin, getErr := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{}); getErr == nil {
			d["newCA"] = NormalizeBundle(builtin.Data["ca.crt"])
		}
	}
	phase, source := d["phase"], d["activeSource"]
	if phase == "" {
		phase = string(SwitchStable)
	}
	if source == "" {
		source = "builtin"
	}
	activeSecret := ActiveSecretName
	started, _ := time.Parse(time.RFC3339Nano, d["startedAt"])
	published, _ := time.Parse(time.RFC3339Nano, d["publishedAt"])
	retireAt := ""
	if phase == string(SwitchRetiring) && !started.IsZero() {
		retireAt = started.Add(c.retireAfter()).Format(time.RFC3339Nano)
	}
	mode := "built-in"
	if c.CertManagerEnabled {
		mode = "cert-manager"
	}
	activeCA := d["newCA"]
	if phase == string(SwitchOverlap) {
		activeCA = d["oldCA"]
	}
	caExpiresAt, automaticRotationAt, unavailable := "", "", ""
	if !c.CertManagerEnabled {
		if builtin, getErr := c.Client.CoreV1().Secrets(c.Namespace).Get(ctx, SecretName, metav1.GetOptions{}); getErr == nil {
			if expiry, expiryErr := CAExpiry(builtin); expiryErr == nil {
				caExpiresAt = expiry.Format(time.RFC3339Nano)
				automaticRotationAt = expiry.Add(-c.renewBefore()).Format(time.RFC3339Nano)
			}
		}
	} else {
		unavailable = "cert_manager"
	}
	inProgress := phase == string(SwitchOverlap) || phase == string(SwitchRetiring)
	if inProgress {
		unavailable = "switch_in_progress"
	}
	retireAvailable := !c.CertManagerEnabled && phase == string(SwitchRetiring)
	return map[string]interface{}{"mode": mode, "ready": d["reason"] == "", "reason": d["reason"], "phase": phase, "activeSource": source, "activeSecret": activeSecret, "activeCAFingerprint": BundleHash([]byte(activeCA)), "oldCAFingerprint": BundleHash([]byte(d["oldCA"])), "newCAFingerprint": BundleHash([]byte(d["newCA"])), "startedAt": timeString(started), "publishedAt": timeString(published), "retireAt": retireAt, "caExpiresAt": caExpiresAt, "automaticRotationAt": automaticRotationAt, "switchInProgress": inProgress, "rotationAvailable": unavailable == "", "rotationUnavailableReason": unavailable, "retireAvailable": retireAvailable}
}

func timeString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}
func (c Controller) retireAfter() time.Duration {
	if c.RetireAfter > 0 {
		return c.RetireAfter
	}
	return SwitchRetireAfter
}

func (c Controller) publish(ctx context.Context, ca []byte) (bool, error) {
	nss, err := c.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: ManagedByLabel + "=" + ManagedByValue + ",!agenthive.io/capability"})
	if err != nil {
		return false, err
	}
	var failures []error
	changed := false
	for i := range nss.Items {
		updated, err := c.publishNamespaceChanged(ctx, nss.Items[i].Name, ca)
		changed = changed || updated
		if err != nil {
			wrapped := fmt.Errorf("namespace %s: %w", nss.Items[i].Name, err)
			log.Printf("internal TLS: publishing CA: %v", wrapped)
			failures = append(failures, wrapped)
		}
	}
	return changed, errors.Join(failures...)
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
	_, err := c.publishNamespaceChanged(ctx, namespace, ca)
	return err
}

func (c Controller) publishNamespaceChanged(ctx context.Context, namespace string, ca []byte) (bool, error) {
	cms := c.Client.CoreV1().ConfigMaps(namespace)
	cm, err := cms.Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: CAConfigMapName}, Data: map[string]string{"ca.crt": string(ca)}}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return c.publishNamespaceChanged(ctx, namespace, ca)
		}
		return err == nil, err
	}
	if err != nil {
		return false, err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	if cm.Data["ca.crt"] == string(ca) {
		return false, nil
	}
	cm.Data["ca.crt"] = string(ca)
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err == nil, err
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
