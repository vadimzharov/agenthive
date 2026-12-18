package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func TestCheckPersistentVolumeUpdate(t *testing.T) {
	allow := true
	scName := "expandable"
	base := func(t *testing.T, templates, expansionAllowed bool) (*Provisioner, StoredSpec) {
		t.Helper()
		ns := "hive-abc"
		sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: ns}}
		if templates {
			sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "data"}}}
		}
		claimName := ns + "-data"
		if templates {
			claimName = "data-opencode-0"
		}
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: claimName, Namespace: ns}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &scName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}}}}
		allow = expansionAllowed
		p := &Provisioner{k8s: fake.NewSimpleClientset(sts, pvc, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: scName}, AllowVolumeExpansion: &allow})}
		return p, StoredSpec{Namespace: ns, WorkloadName: "opencode", StorageDataSize: "5Gi"}
	}
	t.Run("shrink", func(t *testing.T) {
		p, spec := base(t, false, true)
		err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "4Gi"})
		if err == nil || !strings.Contains(err.Error(), "cannot be shrunk") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("unmigrated", func(t *testing.T) {
		p, spec := base(t, true, true)
		err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "6Gi"})
		if err != nil {
			t.Fatalf("migration update should allow size growth: %v", err)
		}
	})
	t.Run("growth with expansion", func(t *testing.T) {
		p, spec := base(t, false, true)
		if err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "6Gi"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("storage class without expansion", func(t *testing.T) {
		p, spec := base(t, false, false)
		err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "6Gi"})
		if err == nil || !strings.Contains(err.Error(), "StorageClass `expandable` doesn't allow volume expansion") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("unclassed PVC", func(t *testing.T) {
		p, spec := base(t, false, true)
		pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(context.Background(), spec.Namespace+"-data", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		pvc.Spec.StorageClassName = nil
		if _, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Update(context.Background(), pvc, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		err = p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "6Gi"})
		if err == nil || !strings.Contains(err.Error(), "no StorageClass") {
			t.Fatalf("error = %v", err)
		}
	})
}

// Exercise the public update entry points as well as the low-level volume
// precheck. A storage validation placed after the precheck can otherwise
// accidentally keep rejecting growth (issue #548 regression).
func TestPersistentVolumeUpdateEntryPoints(t *testing.T) {
	ctx := context.Background()
	newProvisioner := func(t *testing.T, mode string) (*Provisioner, StoredSpec) {
		t.Helper()
		p := newTestProvisionerWithVersion(t, "v1.31.0")
		allow := true
		scName := "expandable"
		ns := "hive-resize123"
		spec := StoredSpec{Name: "resize", ID: "resize123", Namespace: ns, AgentType: AgentOpenCode, Mode: mode, WorkloadName: "opencode", StorageConfigSize: "5Gi", StorageDataSize: "5Gi", StorageWorkspaceSize: "5Gi"}
		if mode == "task" {
			spec.StorageConfigSize, spec.StorageWorkspaceSize = "", ""
		}
		if err := p.store.Reserve(ctx, spec, "create-1"); err != nil {
			t.Fatalf("Reserve: %v", err)
		}
		sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: ns}}
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-data", Namespace: ns}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &scName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}}}}
		_, _ = p.k8s.AppsV1().StatefulSets(ns).Create(ctx, sts, metav1.CreateOptions{})
		_, _ = p.k8s.CoreV1().PersistentVolumeClaims(ns).Create(ctx, pvc, metav1.CreateOptions{})
		_, _ = p.k8s.StorageV1().StorageClasses().Create(ctx, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: scName}, AllowVolumeExpansion: &allow}, metav1.CreateOptions{})
		return p, spec
	}
	for _, entry := range []struct {
		name string
		call func(*Provisioner, StoredSpec, UpdateRequest) error
	}{
		{"Update", func(p *Provisioner, s StoredSpec, r UpdateRequest) error {
			_, err := p.Update(ctx, s.ID, r, false)
			return err
		}},
		{"CheckUpdateAvailable", func(p *Provisioner, s StoredSpec, r UpdateRequest) error {
			_, err := p.CheckUpdateAvailable(ctx, s.ID, r)
			return err
		}},
	} {
		t.Run(entry.name+" allows persistent growth", func(t *testing.T) {
			p, spec := newProvisioner(t, "persistent")
			err := entry.call(p, spec, UpdateRequest{StorageDataSize: "6Gi"})
			if err != nil {
				t.Fatalf("persistent growth should be accepted: %v", err)
			}
		})
		t.Run(entry.name+" rejects persistent shrink", func(t *testing.T) {
			p, spec := newProvisioner(t, "persistent")
			err := entry.call(p, spec, UpdateRequest{StorageDataSize: "4Gi"})
			if err == nil || !strings.Contains(err.Error(), "data volume cannot be shrunk") {
				t.Fatalf("error = %v, want shrink rejection", err)
			}
		})
		t.Run(entry.name+" retains task size guard", func(t *testing.T) {
			p, spec := newProvisioner(t, "task")
			// Task instances have no data PVC, and preserve their historical
			// validation message for any attempted size change.
			err := entry.call(p, spec, UpdateRequest{StorageDataSize: "6Gi"})
			if err == nil || !strings.Contains(err.Error(), "volumes can't be resized from AgentHive yet") {
				t.Fatalf("error = %v, want existing task size guard", err)
			}
		})
	}
}

func TestCheckCodeServerVolumeResize(t *testing.T) {
	ctx := context.Background()
	ns := "hive-ide-size"
	scName := "no-expand"
	allow := false
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: ns}}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-code-server-data", Namespace: ns}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &scName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(sts, pvc, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: scName}, AllowVolumeExpansion: &allow})}
	spec := StoredSpec{Namespace: ns, WorkloadName: "opencode", Mode: "persistent"}
	for _, tc := range []struct {
		name, settings, wantError string
	}{
		{name: "equal size", settings: `{"volumeSize":"5Gi"}`},
		{name: "shrink", settings: `{"volumeSize":"4Gi"}`, wantError: "IDE volume cannot be shrunk (currently 5Gi)"},
		{name: "non expandable", settings: `{"volumeSize":"6Gi"}`, wantError: "StorageClass `no-expand` doesn't allow volume expansion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := p.checkPersistentVolumeUpdate(ctx, spec, UpdateRequest{Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(tc.settings)}})
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestCodeServerResizePrecheckAndUpdateRejectUnsupportedGrowth(t *testing.T) {
	ctx := context.Background()
	for _, entry := range []struct {
		name string
		call func(*Provisioner, string, UpdateRequest) error
	}{
		{"CheckUpdateAvailable", func(p *Provisioner, id string, req UpdateRequest) error {
			_, err := p.CheckUpdateAvailable(ctx, id, req)
			return err
		}},
		{"Update", func(p *Provisioner, id string, req UpdateRequest) error {
			_, err := p.Update(ctx, id, req, false)
			return err
		}},
	} {
		t.Run(entry.name, func(t *testing.T) {
			p := newTestProvisionerWithVersion(t, "v1.31.0")
			ns, id, scName := "hive-codeserver", "codeserver", "no-expand"
			spec := StoredSpec{Name: "ide", ID: id, Namespace: ns, AgentType: AgentOpenCode, Mode: "persistent", WorkloadName: "opencode", Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(`{"volumeSize":"5Gi"}`)}}
			if err := p.store.Reserve(ctx, spec, "create-1"); err != nil {
				t.Fatal(err)
			}
			_, _ = p.k8s.AppsV1().StatefulSets(ns).Create(ctx, &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: ns}}, metav1.CreateOptions{})
			_, _ = p.k8s.CoreV1().PersistentVolumeClaims(ns).Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-code-server-data", Namespace: ns}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &scName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}}}}, metav1.CreateOptions{})
			allow := false
			_, _ = p.k8s.StorageV1().StorageClasses().Create(ctx, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: scName}, AllowVolumeExpansion: &allow}, metav1.CreateOptions{})
			if err := addCodeServerSeedToProvisioner(p); err != nil {
				t.Fatal(err)
			}
			err := entry.call(p, id, UpdateRequest{Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(`{"volumeSize":"6Gi"}`)}})
			if err == nil || !strings.Contains(err.Error(), "StorageClass `no-expand` doesn't allow volume expansion") {
				t.Fatalf("error = %v, want unsupported expansion error", err)
			}
		})
	}
}

func addCodeServerSeedToProvisioner(p *Provisioner) error {
	var definition v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "code-server" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &definition); err != nil {
				return err
			}
			definition.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue}}
			break
		}
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return err
	}
	client := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&definition).Build()
	p.extensionRenderer = NewExtensionRenderer(client, "agenthive")
	return nil
}

// An old 2Gi IDE claim on a StorageClass without expansion must stay
// editable when no size is set: only an explicit size is checked (#1123).
func TestCodeServerVolumeResizeChecksOnlyExplicitSize(t *testing.T) {
	ctx := context.Background()
	ns := "hive-ide-old"
	scName := "no-expand"
	allow := false
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: ns}}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-code-server-data", Namespace: ns}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &scName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")}}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(sts, pvc, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: scName}, AllowVolumeExpansion: &allow})}
	spec := StoredSpec{Namespace: ns, WorkloadName: "opencode", Mode: "persistent"}
	for _, tc := range []struct {
		name, settings, wantError string
	}{
		{name: "empty size", settings: `{"volumeSize":""}`},
		{name: "no size key", settings: `{"inheritAgentConfig":true}`},
		{name: "explicit default size", settings: `{"volumeSize":"5Gi"}`, wantError: "doesn't allow volume expansion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := p.checkPersistentVolumeUpdate(ctx, spec, UpdateRequest{Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(tc.settings)}})
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
		})
	}
}
