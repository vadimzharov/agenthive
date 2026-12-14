package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

func TestWebhookInstanceMetadataRoundTrip(t *testing.T) {
	want := StoredSpec{ID: "instance123", Name: "agent", WebhookID: "wh-hook", TaskTimeoutSeconds: 600, WebhookDeleteAfter: "2h"}
	cr := specToCR(want, "agenthive")
	if cr.Labels["agenthive.io/webhook"] != want.WebhookID {
		t.Fatalf("webhook label = %q", cr.Labels["agenthive.io/webhook"])
	}
	got := crToSpec(cr)
	if got.WebhookID != want.WebhookID || got.TaskTimeoutSeconds != want.TaskTimeoutSeconds || got.WebhookDeleteAfter != want.WebhookDeleteAfter {
		t.Fatalf("webhook metadata did not round trip: %#v", got)
	}
	encoded, err := json.Marshal(&Instance{WebhookID: want.WebhookID, Spec: got})
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]any
	if err := json.Unmarshal(encoded, &response); err != nil {
		t.Fatal(err)
	}
	if response["webhookId"] != want.WebhookID || strings.Contains(string(encoded), "taskTimeoutSeconds") {
		t.Fatalf("unexpected public instance fields: %s", encoded)
	}
}

func TestWebhookSweepCompletesFailedProvisioning(t *testing.T) {
	ctx := context.Background()
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "webhook-task", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", Mode: "task", TaskStatus: "Running", WebhookID: "wh-test"}
	if err := p.store.Reserve(ctx, spec, "request"); err != nil {
		t.Fatal(err)
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	cr.Status.Phase = "Failed"
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}
	if check, err := p.store.GetByID(ctx, spec.ID); err != nil || check.StatusPhase != "Failed" {
		t.Fatalf("failed phase was not available to sweep: status=%v phase=%q err=%v", check, func() string {
			if check == nil {
				return ""
			}
			return check.StatusPhase
		}(), err)
	}
	listed, err := p.store.ListWebhookSpecs(ctx, spec.WebhookID)
	if err != nil || len(listed) != 1 || listed[0].StatusPhase != "Failed" || listed[0].TaskStatus != "Running" {
		t.Fatalf("failed webhook record missing from sweep list: records=%+v err=%v", listed, err)
	}
	finishedAt := time.Now().UTC()
	p.SweepWebhookAgents(ctx, spec.WebhookID, finishedAt)
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TaskStatus != "Failed" || got.TaskCompletedAt == nil || finishedAt.Sub(*got.TaskCompletedAt) > time.Second || got.TaskCompletedAt.Sub(finishedAt) > time.Second {
		t.Fatalf("failed provisioning was not completed for retention: status=%q completedAt=%v", got.TaskStatus, got.TaskCompletedAt)
	}
}

func TestTaskJobDeadlineIsOptional(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		timeout int
		want    *int64
	}{{0, nil}, {600, int64Ptr(600)}} {
		values, err := chartutil.ToRenderValues(chart, map[string]any{
			"agentType": "opencode", "mode": "task",
			"runtimeImage": map[string]any{"repository": "example/runtime", "tag": "test"},
			"task":         map[string]any{"instructions": "test", "timeoutSeconds": tc.timeout},
			"buildkit":     map[string]any{"enabled": false},
		}, chartutil.ReleaseOptions{Name: "webhook-task", Namespace: "default"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		rendered, err := engine.Render(chart, values)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for name, document := range rendered {
			if !strings.HasSuffix(name, "templates/task-job.yaml") || strings.TrimSpace(document) == "" {
				continue
			}
			var job batchv1.Job
			if err := yaml.Unmarshal([]byte(document), &job); err != nil {
				t.Fatal(err)
			}
			found = true
			if (job.Spec.ActiveDeadlineSeconds == nil) != (tc.want == nil) || tc.want != nil && *job.Spec.ActiveDeadlineSeconds != *tc.want {
				t.Fatalf("timeout %d rendered activeDeadlineSeconds=%v", tc.timeout, job.Spec.ActiveDeadlineSeconds)
			}
		}
		if !found {
			t.Fatalf("task Job was not rendered for timeout %d", tc.timeout)
		}
	}
}

func int64Ptr(v int64) *int64 { return &v }
