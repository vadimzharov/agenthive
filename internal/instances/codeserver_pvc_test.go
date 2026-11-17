package instances

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func statefulSetWithTemplates(ns string, names ...string) *appsv1.StatefulSet {
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns}}
	for _, n := range names {
		sts.Spec.VolumeClaimTemplates = append(sts.Spec.VolumeClaimTemplates, corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: n}})
	}
	return sts
}

func TestCodeServerDataInTemplate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		objects []interface{}
		ns      string
		want    bool
	}{
		{"create: no StatefulSet yet", nil, "hive-a", false},
		{"no namespace in spec", nil, "", false},
		{"post-#40 instance", []interface{}{statefulSetWithTemplates("hive-a", "config", "data", "workspace")}, "hive-a", false},
		{"pre-#40 instance with code-server", []interface{}{statefulSetWithTemplates("hive-a", "config", "data", "workspace", "code-server-data")}, "hive-a", true},
		{"other namespace's StatefulSet", []interface{}{statefulSetWithTemplates("hive-b", "code-server-data")}, "hive-a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			for _, o := range tc.objects {
				if err := client.Tracker().Add(o.(*appsv1.StatefulSet)); err != nil {
					t.Fatal(err)
				}
			}
			p := &Provisioner{k8s: client}
			got, err := p.codeServerDataInTemplate(context.Background(), StoredSpec{Namespace: tc.ns})
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
