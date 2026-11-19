package instances

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSkillHiveDisplayValidate(t *testing.T) {
	cases := []struct {
		name    string
		d       SkillHiveDisplay
		wantErr string
	}{
		{"off, no label", SkillHiveDisplay{}, ""},
		{"off, label kept", SkillHiveDisplay{HiveLabel: "LINT"}, ""},
		{"on with label", SkillHiveDisplay{ShowOnHive: true, HiveLabel: "LINT"}, ""},
		{"on at max length", SkillHiveDisplay{ShowOnHive: true, HiveLabel: strings.Repeat("X", maxHexLabelLen)}, ""},
		{"on without label", SkillHiveDisplay{ShowOnHive: true}, "required"},
		{"too long", SkillHiveDisplay{ShowOnHive: true, HiveLabel: strings.Repeat("X", maxHexLabelLen+1)}, "longer than"},
		{"too long while off", SkillHiveDisplay{HiveLabel: strings.Repeat("X", maxHexLabelLen+1)}, "longer than"},
		{"surrounding space", SkillHiveDisplay{ShowOnHive: true, HiveLabel: " LINT"}, "whitespace"},
		{"control char", SkillHiveDisplay{ShowOnHive: true, HiveLabel: "A\tB"}, "control"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.d.validate()
			if c.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("got %v, want error containing %q", err, c.wantErr)
			}
		})
	}
}

func TestCustomSkillHiveDisplayRoundTrip(t *testing.T) {
	ctx := context.Background()
	m := NewCustomSkillManager(fake.NewSimpleClientset(), "agenthive")

	created, err := m.Create(ctx, "lint", "Lint code", "body", SkillHiveDisplay{ShowOnHive: true, HiveLabel: "LINT"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Get(ctx, "lint")
	if err != nil {
		t.Fatal(err)
	}
	if !got.ShowOnHive || got.HiveLabel != "LINT" {
		t.Fatalf("stored display = %+v, want on/LINT", got.SkillHiveDisplay)
	}

	// Display-only: changing it must not change the content hash, or
	// every attached instance would show as outdated.
	updated, err := m.Update(ctx, "lint", "Lint code", "body", SkillHiveDisplay{ShowOnHive: true, HiveLabel: "LNT"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ContentHash != created.ContentHash {
		t.Fatalf("content hash changed on a display-only edit")
	}

	// Full replace: omitted (zero) fields turn the hex off.
	if _, err := m.Update(ctx, "lint", "Lint code", "body", SkillHiveDisplay{}); err != nil {
		t.Fatal(err)
	}
	got, _ = m.Get(ctx, "lint")
	if got.ShowOnHive || got.HiveLabel != "" {
		t.Fatalf("after full replace display = %+v, want zero", got.SkillHiveDisplay)
	}

	if _, err := m.Create(ctx, "bad", "d", "b", SkillHiveDisplay{ShowOnHive: true}); err == nil {
		t.Fatal("create accepted showOnHive without a label")
	}
	if _, err := m.Update(ctx, "lint", "d", "b", SkillHiveDisplay{ShowOnHive: true, HiveLabel: "TOOLONG"}); err == nil {
		t.Fatal("update accepted a label longer than maxHexLabelLen")
	}
}

// A skill stored before #121 has no display fields and must decode as off.
func TestCustomSkillLegacyDecodesOff(t *testing.T) {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: customSkillObjectName("old"), Namespace: "agenthive", Labels: map[string]string{customSkillLabel: "true"}},
		Data:       map[string]string{customSkillDataKey: `{"name":"old","description":"d","body":"b","contentHash":"x","createdAt":"2026-01-01T00:00:00Z"}`},
	}
	m := NewCustomSkillManager(fake.NewSimpleClientset(cm), "agenthive")
	got, err := m.Get(context.Background(), "old")
	if err != nil {
		t.Fatal(err)
	}
	if got.ShowOnHive || got.HiveLabel != "" {
		t.Fatalf("legacy skill display = %+v, want zero", got.SkillHiveDisplay)
	}
}
