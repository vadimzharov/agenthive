package apiserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestWebhookGeneratedIDsAreDNSNames(t *testing.T) {
	for i := 0; i < 1000; i++ {
		raw, err := instances.NewID()
		if err != nil {
			t.Fatal(err)
		}
		name := "wh-" + raw
		if problems := validation.IsDNS1123Subdomain(name); len(problems) != 0 {
			t.Fatalf("generated ID %q is invalid: %v", name, problems)
		}
	}
}

func TestWebhookGeneratedSecretFormats(t *testing.T) {
	for _, tc := range []struct {
		authType string
		prefixed bool
	}{
		{authType: "hmac-sha256"},
		{authType: "token"},
		{authType: "standard-webhooks", prefixed: true},
	} {
		t.Run(tc.authType, func(t *testing.T) {
			secret, ok := generateWebhookSecret(tc.authType)
			if !ok {
				t.Fatal("failed to generate secret")
			}
			if got := strings.HasPrefix(secret, "whsec_"); got != tc.prefixed {
				t.Fatalf("whsec_ prefix=%t, want %t", got, tc.prefixed)
			}
			encoded := secret
			if tc.prefixed {
				encoded = strings.TrimPrefix(encoded, "whsec_")
			}
			decode := base64.RawURLEncoding.DecodeString
			if tc.prefixed {
				decode = base64.StdEncoding.DecodeString
			}
			decoded, err := decode(encoded)
			if err != nil || len(decoded) != 32 {
				t.Fatalf("generated secret is not 32-byte standard Base64: err=%v length=%d", err, len(decoded))
			}
		})
	}
}

func webhookTestServer(t *testing.T) *ownershipTestServer {
	t.Helper()
	s := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	s.SetTemplateClient(fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentWebhook{}).Build(), ownershipTestNS)
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	return s
}

func webhookRequestAs(s *ownershipTestServer, subject, role, method, path, body string) *httptest.ResponseRecorder {
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: subject, Role: role, Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	s.mux.ServeHTTP(rec, req)
	return rec
}

func seededWebhook(name string, enabled bool) string {
	return `{"name":"` + name + `","enabled":` + strconv.FormatBool(enabled) + `,"auth":{"type":"token","header":"X-Token"},"prompt":"Review","target":{"agent":{"id":"bcdfghjklmnp"}}}`
}

func TestGetWebhookIncludesDeliveryStatus(t *testing.T) {
	s := webhookTestServer(t)
	now := metav1.Now()
	obj := &v1alpha1.AgentWebhook{
		ObjectMeta: metav1.ObjectMeta{Name: "wh-status-hook", Namespace: ownershipTestNS},
		Spec: v1alpha1.AgentWebhookSpec{
			Name: "status-hook", Owner: "local:alice", Enabled: true,
			Auth:   v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"},
			Prompt: "Review", Target: v1alpha1.AgentWebhookTarget{Agent: &v1alpha1.AgentWebhookAgentTarget{ID: "bcdfghjklmnp"}},
		},
		Status: v1alpha1.AgentWebhookStatus{
			Started: 2, AuthFailures: 3, LastAuthFailure: &now,
			History:       []v1alpha1.AgentWebhookDelivery{{Time: now, Result: "started", Variables: map[string]string{"number": "42"}, AgentID: "bcdfghjklmnp", TaskID: "task-1"}},
			Ignored:       []v1alpha1.AgentWebhookIgnoredDelivery{{Time: now, Filter: 0, Value: "pull_request"}},
			DuplicateKeys: []v1alpha1.AgentWebhookDuplicateKey{{Hash: "short-hash", Time: now, AgentID: "bcdfghjklmnp", TaskID: "task-1"}},
			StartedTimes:  []metav1.Time{now},
		},
	}
	if err := s.templateClient.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	if err := s.templateClient.Status().Update(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	rec := webhookRequestAs(s, "local:alice", "user", http.MethodGet, "/api/webhooks/status-hook", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response struct {
		Status v1alpha1.AgentWebhookStatus `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status.Started != 2 || response.Status.AuthFailures != 3 || response.Status.LastAuthFailure == nil || len(response.Status.History) != 1 || len(response.Status.Ignored) != 1 || len(response.Status.DuplicateKeys) != 1 || len(response.Status.StartedTimes) != 1 {
		t.Fatalf("GET status omitted delivery state: %+v", response.Status)
	}
	if strings.Contains(rec.Body.String(), `"secret"`) {
		t.Fatalf("GET response exposed a secret field: %s", rec.Body.String())
	}
}

func TestWebhookForeignAdminMatrix(t *testing.T) {
	s := webhookTestServer(t)
	s.addInstance(t, "alice-agent", "bcdfghjklmnp", "local:alice")
	create := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks", seededWebhook("review-hook", true))
	if create.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", create.Code, create.Body.String())
	}
	var summary webhookSummary
	if err := json.Unmarshal(create.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	path := "/api/webhooks/" + summary.ID
	if got := webhookRequestAs(s, "local:admin", "admin", http.MethodGet, path, ""); got.Code != http.StatusOK {
		t.Fatalf("admin GET status=%d body=%s", got.Code, got.Body.String())
	}
	list := webhookRequestAs(s, "local:admin", "admin", http.MethodGet, "/api/webhooks", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), summary.ID) {
		t.Fatalf("admin list status=%d body=%s", list.Code, list.Body.String())
	}
	if got := webhookRequestAs(s, "local:admin", "admin", http.MethodPut, path, seededWebhook("review-hook", false)); got.Code != http.StatusOK {
		t.Fatalf("admin enabled-only PUT status=%d body=%s", got.Code, got.Body.String())
	}
	promptChange := strings.Replace(seededWebhook("review-hook", false), `"prompt":"Review"`, `"prompt":"Changed"`, 1)
	if got := webhookRequestAs(s, "local:admin", "admin", http.MethodPut, path, promptChange); got.Code != http.StatusForbidden {
		t.Fatalf("admin prompt PUT status=%d body=%s", got.Code, got.Body.String())
	}
	if got := webhookRequestAs(s, "local:admin", "admin", http.MethodPost, path+"/rotate-secret", `{"generateSecret":true}`); got.Code != http.StatusForbidden {
		t.Fatalf("admin rotate status=%d body=%s", got.Code, got.Body.String())
	}
	if got := webhookRequestAs(s, "local:admin", "admin", http.MethodPost, path+"/test", `{"payload":{}}`); got.Code != http.StatusForbidden {
		t.Fatalf("admin test status=%d body=%s", got.Code, got.Body.String())
	}
	if got := webhookRequestAs(s, "local:alice", "user", http.MethodPut, path, strings.Replace(seededWebhook("review-hook", false), `"prompt":"Review"`, `"prompt":"Alice changed"`, 1)); got.Code != http.StatusOK {
		t.Fatalf("owner PUT status=%d body=%s", got.Code, got.Body.String())
	}
	if got := webhookRequestAs(s, "local:alice", "user", http.MethodPost, path+"/rotate-secret", `{"generateSecret":true}`); got.Code != http.StatusOK {
		t.Fatalf("owner rotate status=%d body=%s", got.Code, got.Body.String())
	}
	if got := webhookRequestAs(s, "local:admin", "admin", http.MethodDelete, path, ""); got.Code != http.StatusNoContent {
		t.Fatalf("admin delete status=%d body=%s", got.Code, got.Body.String())
	}
}

func TestWebhookOwnerLimit(t *testing.T) {
	s := webhookTestServer(t)
	s.addInstance(t, "alice-agent", "bcdfghjklmnp", "local:alice")
	for i := 0; i < 21; i++ {
		body := seededWebhook("hook-"+strconv.Itoa(i), true)
		rec := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks", body)
		want := http.StatusCreated
		if i == 20 {
			want = http.StatusConflict
		}
		if rec.Code != want {
			t.Fatalf("create #%d status=%d want=%d body=%s", i+1, rec.Code, want, rec.Body.String())
		}
	}
}

func TestWebhookDurationDefaultsAndLimits(t *testing.T) {
	base := func() webhookRequest {
		return webhookRequest{AgentWebhookSpec: v1alpha1.AgentWebhookSpec{
			Name: "duration-hook", Enabled: true, Auth: v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"},
			Prompt: "Review", Target: v1alpha1.AgentWebhookTarget{Template: &v1alpha1.AgentWebhookTemplateTarget{ID: "tpl"}},
		}}
	}
	req := base()
	req.Duplicates = &v1alpha1.AgentWebhookDuplicates{Header: "X-Event-ID"}
	if err := validateWebhook(&req); err != nil {
		t.Fatal(err)
	}
	if req.Target.Template.MaxRunning != 3 || req.Target.Template.TimeoutSeconds != 3600 || req.Target.Template.DeleteFinishedAfter != "24h" || req.MaxPerHour != 20 || req.Duplicates.Window != "24h" {
		t.Fatalf("unexpected defaults: %+v", req.AgentWebhookSpec)
	}
	for _, value := range []string{"30m", "31d"} {
		t.Run("deleteFinishedAfter_"+value, func(t *testing.T) {
			testReq := base()
			testReq.Target.Template.DeleteFinishedAfter = value
			if err := validateWebhook(&testReq); err == nil {
				t.Fatalf("accepted deleteFinishedAfter=%s", value)
			}
		})
	}
	for _, value := range []string{"8d"} {
		t.Run("duplicates_window_"+value, func(t *testing.T) {
			testReq := base()
			testReq.Duplicates = &v1alpha1.AgentWebhookDuplicates{Header: "X-Event-ID", Window: value}
			if err := validateWebhook(&testReq); err == nil {
				t.Fatalf("accepted duplicates.window=%s", value)
			}
		})
	}
}

func TestWebhookTemplateTargetEligibility(t *testing.T) {
	s := webhookTestServer(t)
	params := []v1alpha1.AgentTemplateParameter{{Field: "taskInstructions"}, {Field: "repos", Allowed: []v1alpha1.AgentTemplateAllowedValue{{URL: "https://example.com/repo.git", Branch: "main"}}}}
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-target", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{
		Name: "task-template", Owner: "local:alice", Instance: apiextensionsv1.JSON{Raw: []byte(`{"mode":"task"}`)}, Parameters: params,
	}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	req := &webhookRequest{AgentWebhookSpec: v1alpha1.AgentWebhookSpec{
		Owner: "local:alice", Repositories: []v1alpha1.AgentWebhookRepository{{URL: "https://example.com/repo.git", Branch: "main"}},
		Target: v1alpha1.AgentWebhookTarget{Template: &v1alpha1.AgentWebhookTemplateTarget{ID: "target"}},
	}}
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice", Role: "user"}, "user"))
	if err := s.validateWebhookTarget(r, req); err == nil || !strings.Contains(err.Error(), "SSH key") {
		t.Fatalf("repository target without SSH credential accepted: %v", err)
	}
	req.Repositories[0].Branch = "main"
	tpl.Spec.Instance.Raw = []byte(`{"mode":"task","sshCredentialId":"credential-id"}`)
	if err := s.templateClient.Update(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	if err := s.validateWebhookTarget(r, req); err != nil {
		t.Fatalf("eligible template rejected: %v", err)
	}
	req.Repositories[0].Branch = "other"
	if err := s.validateWebhookTarget(r, req); err == nil || !strings.Contains(err.Error(), "allowed list") {
		t.Fatalf("disallowed repository accepted: %v", err)
	}
	tpl.Spec.Instance.Raw = []byte(`{"mode":"persistent"}`)
	if err := s.templateClient.Update(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	if err := s.validateWebhookTarget(r, req); err == nil || !strings.Contains(err.Error(), "task mode") {
		t.Fatalf("persistent template accepted: %v", err)
	}
}

func TestWebhookAgentFinishedReleasesSlot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status v1alpha1.AgentInstanceStatus
		want   bool
	}{
		{name: "provisioning counts", status: v1alpha1.AgentInstanceStatus{Provisioning: true, WorkloadPhase: "Failed"}, want: false},
		{name: "failed apply releases", status: v1alpha1.AgentInstanceStatus{WorkloadPhase: "Failed"}, want: true},
		{name: "failed provisioning releases", status: v1alpha1.AgentInstanceStatus{Phase: "Failed", TaskStatus: "Running"}, want: true},
		{name: "failed task releases", status: v1alpha1.AgentInstanceStatus{TaskStatus: "Failed"}, want: true},
		{name: "running counts", status: v1alpha1.AgentInstanceStatus{WorkloadPhase: "Running", TaskStatus: "Running"}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := webhookAgentFinished(v1alpha1.AgentInstance{Status: tc.status}); got != tc.want {
				t.Fatalf("finished=%t want=%t", got, tc.want)
			}
		})
	}
}

func TestWebhookTemplateCreateFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"capacity can pass on retry", errors.New("temporarily unavailable"), http.StatusServiceUnavailable},
		{"quota requires correction", errors.New("resource quota exceeded"), http.StatusConflict},
		{"missing owner credential requires correction", errors.New("ssh credential \"build-key\" does not exist -- detach it or recreate it"), http.StatusConflict},
		{"task-mode terminal requires a template change", errors.New(`opencodeTerminalEnabled is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`), http.StatusConflict},
		{"task-mode browser on an old cluster requires an upgrade", errors.New(`browserEnabled requires Kubernetes >= 1.29 for task mode (native sidecars); your cluster runs v1.28.0`), http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := webhookTemplateCreateFailure(tc.err)
			if got != tc.want {
				t.Fatalf("status=%d want=%d", got, tc.want)
			}
		})
	}
}

func TestWebhookOwnerQuotaCreateFailureIsRetryableAndPreservesReason(t *testing.T) {
	err := &instances.OwnerQuotaLimitError{Used: 2, Limit: 2}
	status, reason := webhookTemplateCreateFailure(err)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status=%d want=%d", status, http.StatusServiceUnavailable)
	}
	if reason != "agent quota reached: 2 of 2 agents in use" {
		t.Fatalf("reason=%q", reason)
	}
}

func TestWebhookTemplateDeliveryQuotaRejectionRecordsHistory(t *testing.T) {
	s := webhookTestServer(t)
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, ownershipTestNS)
	s.provisioner.SetAgentSettings(s.agentSettings)
	zero := 0
	if err := s.agentSettings.SetAgentQuotaSettings(context.Background(), instances.AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-quota", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{
		Name: "quota-task", Owner: "local:alice", Instance: apiextensionsv1.JSON{Raw: []byte(`{"mode":"task"}`)},
		Parameters: []v1alpha1.AgentTemplateParameter{{Field: "taskInstructions"}},
	}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	hook := &v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: "wh-quota-hook", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentWebhookSpec{
		Name: "quota-hook", Owner: "local:alice", Enabled: true,
		Auth: v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"}, Prompt: "Review",
		Target: v1alpha1.AgentWebhookTarget{Template: &v1alpha1.AgentWebhookTemplateTarget{ID: "quota", MaxRunning: 3}},
	}}
	if err := s.templateClient.Create(context.Background(), hook); err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: hook.Name, Namespace: ownershipTestNS}, Data: map[string][]byte{"secret": []byte("test-secret")}}
	if err := s.templateClient.Create(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/hooks/quota-hook", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Token", "test-secret")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "agent quota reached: 0 of 0 agents in use") {
		t.Fatalf("delivery status=%d body=%s, want 503 with quota reason", rec.Code, rec.Body.String())
	}
	stored := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), types.NamespacedName{Name: hook.Name, Namespace: ownershipTestNS}, stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Status.History) != 1 || stored.Status.History[0].Result != "rejected" || stored.Status.History[0].Reason != "agent quota reached: 0 of 0 agents in use" {
		t.Fatalf("webhook history = %+v, want rejected quota reason", stored.Status.History)
	}
}

func TestWebhookCapacityCountsRecentStartsWhenReaderIsStale(t *testing.T) {
	now := time.Now()
	// The uncached list has not observed the instance from the first start yet.
	var staleList []v1alpha1.AgentInstance
	starts := []time.Time{now.Add(-10 * time.Second)}
	if got := webhookRunningAgentCount(staleList, starts, now); got != 1 {
		t.Fatalf("running=%d after first start with stale reader, want 1", got)
	}
	if got := webhookRunningAgentCount(staleList, append(starts, now), now); got != 2 {
		t.Fatalf("running=%d after second start, want 2", got)
	}
}

func TestWebhookWarnings(t *testing.T) {
	s := webhookTestServer(t)
	s.addInstance(t, "alice-agent", "bcdfghjklmnp", "local:alice")
	warning := "No author filter is configured; requests from any sender matching the other filters can start work."
	noAuthor := seededWebhook("warning-hook", true)
	created := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks", noAuthor)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), warning) {
		t.Fatalf("create warning absent: status=%d body=%s", created.Code, created.Body.String())
	}
	var createdSummary webhookSummary
	if err := json.Unmarshal(created.Body.Bytes(), &createdSummary); err != nil {
		t.Fatal(err)
	}
	path := "/api/webhooks/" + createdSummary.ID
	updated := webhookRequestAs(s, "local:alice", "user", http.MethodPut, path, noAuthor)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), warning) {
		t.Fatalf("PUT warning absent: status=%d body=%s", updated.Code, updated.Body.String())
	}
	tested := webhookRequestAs(s, "local:alice", "user", http.MethodPost, path+"/test", `{"payload":{}}`)
	if tested.Code != http.StatusOK || !strings.Contains(tested.Body.String(), warning) {
		t.Fatalf("test warning absent: status=%d body=%s", tested.Code, tested.Body.String())
	}

	withAuthor := strings.TrimSuffix(seededWebhook("author-hook", true), "}") + `,"filters":[{"path":"issue.user.login","in":["alice"]}]}`
	authored := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks", withAuthor)
	if authored.Code != http.StatusCreated || !strings.Contains(authored.Body.String(), `"warnings":[]`) {
		t.Fatalf("author filter should return warnings:[]; status=%d body=%s", authored.Code, authored.Body.String())
	}
}

func TestWebhookURLUsesConfiguredHostOnly(t *testing.T) {
	s := webhookTestServer(t)
	obj := v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: "wh-example"}}
	if got := s.webhookOut(obj, true); got.Path != "/hooks/example" || got.URL != "" {
		t.Fatalf("without public host got path=%q url=%q", got.Path, got.URL)
	}
	s.SetWebhookPublicHost("hooks.example.com")
	got := s.webhookOut(obj, true)
	if got.Path != "/hooks/example" || got.URL != "https://hooks.example.com/hooks/example" {
		t.Fatalf("with public host got path=%q url=%q", got.Path, got.URL)
	}
}

func TestWebhookSecretIsWriteOnlyAndTestDoesNotPersist(t *testing.T) {
	s := webhookTestServer(t)
	s.addInstance(t, "existing", "bcdfghjklmnp", "local:alice")
	var logs bytes.Buffer
	s.auditLogger = NewAuditLogger(&logs)
	const pasted = "sentinel-webhook-secret"
	body := `{"name":"issue-agent","enabled":true,"auth":{"type":"token","header":"X-Token"},"filters":[{"path":"action","in":["labeled"]}],"prompt":"Handle issue #{{issue}}","variables":{"issue":{"path":"issue.number","type":"number"}},"target":{"agent":{"id":"bcdfghjklmnp"}},"secret":"` + pasted + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), pasted) {
		t.Fatal("pasted secret was returned")
	}
	var result webhookSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{}
	if err := s.templateClient.Get(context.Background(), clientKey(result.ID), secret); err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["secret"]) != pasted {
		t.Fatal("secret not stored")
	}
	if strings.Contains(logs.String(), pasted) {
		t.Fatal("secret appeared in audit output")
	}
	update := `{"name":"issue-agent","enabled":true,"auth":{"type":"token","header":"X-Token"},"filters":[{"path":"action","in":["labeled"]}],"prompt":"Handle issue #{{issue}}","variables":{"issue":{"path":"issue.number","type":"number"}},"target":{"agent":{"id":"bcdfghjklmnp"}}}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/webhooks/"+result.ID, strings.NewReader(update))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/webhooks/"+result.ID+"/rotate-secret", strings.NewReader(`{"generateSecret":true}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rotated map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	var generated string
	if err := json.Unmarshal(rotated["secret"], &generated); err != nil || generated == "" {
		t.Fatalf("generated secret absent from rotation response")
	}
	if strings.Contains(logs.String(), generated) {
		t.Fatal("generated secret appeared in audit output")
	}
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/webhooks/"+result.ID, nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), generated) {
		t.Fatal("generated secret was returned after rotation")
	}
	testBody := `{"headers":{},"payload":{"action":"labeled","issue":{"number":42}}}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/webhooks/"+result.ID+"/test", strings.NewReader(testBody))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "This task was started by a webhook") || strings.Contains(rec.Body.String(), pasted) {
		t.Fatalf("dry-run response status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dryRun map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &dryRun); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	if err := json.Unmarshal(dryRun["warnings"], &warnings); err != nil || len(warnings) == 0 {
		t.Fatalf("missing author-filter warning: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/webhooks/"+result.ID+"/test", strings.NewReader(`{"payload":{"action":"labeled","issue":{}}}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), "\"prompt\"") {
		t.Fatalf("invalid variable result leaked a prompt or wrong status: %d %s", rec.Code, rec.Body.String())
	}
	obj := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), clientKey(result.ID), obj); err != nil {
		t.Fatal(err)
	}
	if len(obj.Status.History) != 0 || obj.Status.Started != 0 {
		t.Fatalf("dry-run persisted history/counters: %+v", obj.Status)
	}
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/webhooks/"+result.ID, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	wantActions := map[string]bool{"POST /api/webhooks": false, "PUT /api/webhooks/{id}": false, "DELETE /api/webhooks/{id}": false, "POST /api/webhooks/{id}/rotate-secret": false, "POST /api/webhooks/{id}/test": false}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record AuditRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("invalid audit record: %v", err)
		}
		if _, wanted := wantActions[record.Action]; wanted && record.Target.ID == result.ID {
			wantActions[record.Action] = true
		}
	}
	for action, found := range wantActions {
		if !found {
			t.Errorf("missing audit record for %s targeting webhook %s", action, result.ID)
		}
	}
}

func TestWebhookSecretSentinelLifecycle(t *testing.T) {
	s := webhookTestServer(t)
	s.addInstance(t, "alice-agent", "bcdfghjklmnp", "local:alice")
	var logs bytes.Buffer
	s.auditLogger = NewAuditLogger(&logs)
	// The process log too: a handler that logged a request body would leak
	// the secret there even with a clean audit record.
	var procLogs bytes.Buffer
	prevOut := log.Writer()
	log.SetOutput(&procLogs)
	t.Cleanup(func() { log.SetOutput(prevOut) })
	secrets := []string{"S1-webhook-pasted", "S2-webhook-replacement", "S3-webhook-rotated"}
	responses := make([]string, 0, 10)
	create := func(name, secret string, generate bool) (webhookSummary, string) {
		body := strings.TrimSuffix(seededWebhook(name, true), "}")
		if generate {
			body += `,"generateSecret":true}`
		} else {
			body += `,"secret":"` + secret + `"}`
		}
		rec := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks", body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
		}
		responses = append(responses, rec.Body.String())
		var summary webhookSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
			t.Fatal(err)
		}
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		var generated string
		_ = json.Unmarshal(envelope["secret"], &generated)
		return summary, generated
	}
	first, _ := create("first-hook", secrets[0], false)
	second, g1 := create("second-hook", "", true)
	if g1 == "" {
		t.Fatal("generated create response omitted its secret")
	}
	update := strings.TrimSuffix(seededWebhook("first-hook", true), "}") + `,"secret":"` + secrets[1] + `"}`
	rec := webhookRequestAs(s, "local:alice", "user", http.MethodPut, "/api/webhooks/"+first.ID, update)
	if rec.Code != http.StatusOK {
		t.Fatalf("replacement PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
	responses = append(responses, rec.Body.String())
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/"+first.ID+"/rotate-secret", `{"secret":"`+secrets[2]+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("pasted rotation status=%d body=%s", rec.Code, rec.Body.String())
	}
	responses = append(responses, rec.Body.String())
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/"+first.ID+"/rotate-secret", `{"generateSecret":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("generated rotation status=%d body=%s", rec.Code, rec.Body.String())
	}
	responses = append(responses, rec.Body.String())
	var rotateEnvelope map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rotateEnvelope); err != nil {
		t.Fatal(err)
	}
	var g2 string
	_ = json.Unmarshal(rotateEnvelope["secret"], &g2)
	if g2 == "" {
		t.Fatal("generated rotation response omitted its secret")
	}
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/"+first.ID+"/test", `{"payload":{}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("test status=%d body=%s", rec.Code, rec.Body.String())
	}
	responses = append(responses, rec.Body.String())
	for _, id := range []string{first.ID, second.ID} {
		rec = webhookRequestAs(s, "local:alice", "user", http.MethodGet, "/api/webhooks/"+id, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d", id, rec.Code)
		}
		responses = append(responses, rec.Body.String())
	}
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodGet, "/api/webhooks", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	responses = append(responses, rec.Body.String())
	for _, pasted := range secrets {
		for _, response := range responses {
			if strings.Contains(response, pasted) {
				t.Errorf("pasted sentinel %q appeared in response %s", pasted, response)
			}
		}
		if strings.Contains(logs.String(), pasted) {
			t.Errorf("pasted sentinel %q appeared in captured audit output", pasted)
		}
		if strings.Contains(procLogs.String(), pasted) {
			t.Errorf("pasted sentinel %q appeared in the process log", pasted)
		}
	}
	for i, generated := range []string{g1, g2} {
		responseIndex := 1
		if i == 1 {
			responseIndex = 4
		}
		occurrences := 0
		for j, response := range responses {
			count := strings.Count(response, generated)
			occurrences += count
			if j != responseIndex && count != 0 {
				t.Errorf("generated secret appeared in response %d instead of only response %d", j, responseIndex)
			}
		}
		if occurrences != 1 {
			t.Errorf("generated secret appeared %d times in responses, want exactly once", occurrences)
		}
		if strings.Contains(logs.String(), generated) {
			t.Error("generated sentinel appeared in captured audit output")
		}
		if strings.Contains(procLogs.String(), generated) {
			t.Error("generated sentinel appeared in the process log")
		}
	}
}

func TestWebhookRoutesAreHiddenWhenAuthDisabled(t *testing.T) {
	s := newOwnershipTestServer(t)
	for _, tc := range []struct{ method, path string }{{"GET", "/api/webhooks"}, {"POST", "/api/webhooks"}, {"GET", "/api/webhooks/id"}, {"PUT", "/api/webhooks/id"}, {"DELETE", "/api/webhooks/id"}, {"POST", "/api/webhooks/id/test"}, {"POST", "/api/webhooks/id/rotate-secret"}, {"POST", "/hooks/id"}} {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status=%d want 404", tc.method, tc.path, rec.Code)
		}
	}
}

func TestWebhookTargetRoleUsesPersonalKeyRights(t *testing.T) {
	s := newOwnershipTestServer(t)
	local := &fakeLocalAuth{role: "admin", known: true}
	if role, ok := resolveOwnerRole(AuthModeLocal, "local:owner", "", "", false, local, nil); !ok || role != "admin" {
		t.Fatalf("local admin role=%q ok=%v", role, ok)
	}
	local.role, local.known = "user", true
	if role, ok := resolveOwnerRole(AuthModeLocal, "local:owner", "", "", false, local, nil); !ok || role != "user" {
		t.Fatalf("local user role=%q ok=%v", role, ok)
	}
	s.authMode = AuthModeOIDC
	s.configuredAdminUsers = []string{"known-admin@example.invalid"}
	if got := s.webhookOwnerRole("jwt:https://identity.invalid#subject-from-admin-group"); got != "user" {
		t.Fatalf("identity-provider group role carried into webhook: %q", got)
	}
}

func TestWebhookOwnerRekeyMovesObjectWithoutChangingConfiguration(t *testing.T) {
	s := webhookTestServer(t)
	hook := &v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: "wh-rekey123456", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentWebhookSpec{Name: "rekey-hook", Owner: "local:alice", Prompt: "review", Enabled: true}}
	if err := s.templateClient.Create(context.Background(), hook); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/owners/rekey", nil)
	planned, conflicts, err := s.rekeyAll(req, "local:alice", "jwt:https://identity.invalid#alice", true)
	if err != nil || !conflicts.empty() || len(planned.Webhooks) != 1 {
		t.Fatalf("plan=%+v conflicts=%+v err=%v", planned, conflicts, err)
	}
	got := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), types.NamespacedName{Name: hook.Name, Namespace: ownershipTestNS}, got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Owner != "local:alice" {
		t.Fatal("dry-run changed webhook owner")
	}
	moved, conflicts, err := s.rekeyAll(req, "local:alice", "jwt:https://identity.invalid#alice", false)
	if err != nil || !conflicts.empty() || len(moved.Webhooks) != 1 {
		t.Fatalf("moved=%+v conflicts=%+v err=%v", moved, conflicts, err)
	}
	if err := s.templateClient.Get(context.Background(), types.NamespacedName{Name: hook.Name, Namespace: ownershipTestNS}, got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Owner != "jwt:https://identity.invalid#alice" || got.Spec.Prompt != "review" {
		t.Fatalf("rekey result mutated configuration: %+v", got.Spec)
	}
}

func TestWebhookDayDurations(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
		bad   bool
	}{{"1h", time.Hour, false}, {"30d", 30 * 24 * time.Hour, false}, {"7d", 7 * 24 * time.Hour, false}, {"0d", 0, true}, {"8d", 8 * 24 * time.Hour, false}, {"nonsense", 0, true}} {
		got, err := parseWebhookDuration(tc.value)
		if (err != nil) != tc.bad || (!tc.bad && got != tc.want) {
			t.Errorf("parseWebhookDuration(%q)=%v,%v", tc.value, got, err)
		}
	}
}

func clientKey(id string) types.NamespacedName {
	return types.NamespacedName{Name: "wh-" + id, Namespace: ownershipTestNS}
}

func TestWebhookPreviewValidatesOnlyEvaluationFields(t *testing.T) {
	s := webhookTestServer(t)
	body := `{"spec":{"filters":[{"path":"action","in":["labeled"]}],"variables":{"issue":{"path":"issue.number","type":"number"}},"prompt":"Review issue #{{issue}}"},"payload":{"action":"labeled","issue":{"number":42}}}`
	rec := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/preview", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"matched":true`) {
		t.Fatalf("incomplete preview spec status=%d body=%s", rec.Code, rec.Body.String())
	}
	badFilter := `{"spec":{"filters":[{"path":"action"}],"prompt":"Review"},"payload":{"action":"labeled"}}`
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/preview", badFilter)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad filter status=%d body=%s", rec.Code, rec.Body.String())
	}
	oversized := `{"spec":{"prompt":"Review"},"payload":` + strings.Repeat(" ", (1<<20)) + `{}}`
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/preview", oversized)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized preview status=%d", rec.Code)
	}
	s.authMode = AuthModeNone
	rec = webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/preview", body)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("none-mode preview status=%d", rec.Code)
	}
}

func TestWebhookPresetPreviewFixtures(t *testing.T) {
	cmd := exec.Command("node", "../../web/scripts/export-webhook-preview-fixtures.mjs", "--check")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("preset fixture check: %v: %s", err, output)
	}
	data, err := os.ReadFile("testdata/webhook-presets.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Key    string          `json:"key"`
		Spec   json.RawMessage `json:"spec"`
		Sample json.RawMessage `json:"sample"`
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatal("no webhook presets in fixture")
	}
	s := webhookTestServer(t)
	for _, fixture := range fixtures {
		t.Run(fixture.Key, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{"spec": fixture.Spec, "payload": fixture.Sample})
			rec := webhookRequestAs(s, "local:alice", "user", http.MethodPost, "/api/webhooks/preview", string(body))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"matched":true`) {
				t.Fatalf("preset sample preview status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

// namespaceRequiredReader fails a cluster-wide List, as the API server does
// for a ServiceAccount whose list access comes from a namespaced Role.
type namespaceRequiredReader struct {
	client.Reader
	namespaces []string
}

func (r *namespaceRequiredReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	o := &client.ListOptions{}
	o.ApplyOptions(opts)
	r.namespaces = append(r.namespaces, o.Namespace)
	if o.Namespace == "" {
		return errors.New("forbidden: cluster-scope list")
	}
	return r.Reader.List(ctx, list, opts...)
}

func TestListWebhookAgentsStaysInAgentHiveNamespace(t *testing.T) {
	s := webhookTestServer(t)
	labels := map[string]string{"agenthive.io/webhook": "wh-1"}
	for _, ns := range []string{ownershipTestNS, "elsewhere"} {
		if err := s.templateClient.Create(context.Background(), &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: ns, Labels: labels}}); err != nil {
			t.Fatal(err)
		}
	}
	reader := &namespaceRequiredReader{Reader: s.templateClient}
	s.webhookStatusReader = reader
	agents, err := s.listWebhookAgents(context.Background(), "wh-1")
	if err != nil {
		t.Fatalf("listWebhookAgents: %v", err)
	}
	if len(agents) != 1 || agents[0].Namespace != ownershipTestNS {
		t.Fatalf("agents = %+v, want only the one in %s", agents, ownershipTestNS)
	}
	if len(reader.namespaces) != 1 || reader.namespaces[0] != ownershipTestNS {
		t.Fatalf("list namespaces = %v, want [%s]", reader.namespaces, ownershipTestNS)
	}
}
