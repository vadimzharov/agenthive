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
	if err = c.publish(ctx, sec.Data["ca.crt"]); err != nil {
		log.Printf("internal TLS: publishing CA: %v", err)
	}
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
	return c.publishNamespace(ctx, namespace, sec.Data["ca.crt"])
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
