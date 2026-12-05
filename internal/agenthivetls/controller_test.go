package agenthivetls

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPublisherOnlyTouchesManagedNamespaces(t *testing.T) {
	c := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-a", Labels: map[string]string{ManagedByLabel: ManagedByValue}}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "capability", Labels: map[string]string{ManagedByLabel: ManagedByValue, "agenthive.io/capability": "k8s-sandbox"}}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "foreign"}})
	ctl := Controller{Client: c, Namespace: "control", Enabled: true}
	if _, err := ctl.publish(context.Background(), []byte("public-ca")); err != nil {
		t.Fatal(err)
	}
	cm, err := c.CoreV1().ConfigMaps("agent-a").Get(context.Background(), CAConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data["ca.crt"] != "public-ca" {
		t.Fatal("CA not published")
	}
	if _, err := ctl.publish(context.Background(), []byte("rotated-ca")); err != nil {
		t.Fatal(err)
	}
	cm, err = c.CoreV1().ConfigMaps("agent-a").Get(context.Background(), CAConfigMapName, metav1.GetOptions{})
	if err != nil || cm.Data["ca.crt"] != "rotated-ca" {
		t.Fatalf("CA update was not published: cm=%v err=%v", cm, err)
	}
	if _, err := c.CoreV1().ConfigMaps("foreign").Get(context.Background(), CAConfigMapName, metav1.GetOptions{}); err == nil {
		t.Fatal("published to unmanaged namespace")
	}
	if _, err := c.CoreV1().ConfigMaps("capability").Get(context.Background(), CAConfigMapName, metav1.GetOptions{}); err == nil {
		t.Fatal("published to capability namespace")
	}
}

func TestDisabledControllerRemovesPublishedCA(t *testing.T) {
	c := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-a", Labels: map[string]string{ManagedByLabel: ManagedByValue}}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: CAConfigMapName, Namespace: "agent-a"}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "capability", Labels: map[string]string{ManagedByLabel: ManagedByValue, "agenthive.io/capability": "k8s-sandbox"}}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: CAConfigMapName, Namespace: "capability"}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "foreign"}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: CAConfigMapName, Namespace: "foreign"}})
	(Controller{Client: c, Enabled: false}).removePublished(context.Background())
	if _, err := c.CoreV1().ConfigMaps("agent-a").Get(context.Background(), CAConfigMapName, metav1.GetOptions{}); err == nil {
		t.Fatal("managed CA ConfigMap remains")
	}
	if _, err := c.CoreV1().ConfigMaps("foreign").Get(context.Background(), CAConfigMapName, metav1.GetOptions{}); err != nil {
		t.Fatal("foreign ConfigMap was touched")
	}
	if _, err := c.CoreV1().ConfigMaps("capability").Get(context.Background(), CAConfigMapName, metav1.GetOptions{}); err != nil {
		t.Fatal("capability ConfigMap was touched")
	}
}
