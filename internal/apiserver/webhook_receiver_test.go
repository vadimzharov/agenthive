package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestWebhookSignatureVectors(t *testing.T) {
	// GitHub Docs, "Validating webhook deliveries", "Testing the webhook
	// payload validation" (published vector; source: github/docs commit
	// 9fb65586695730468eb620cc391d312f00094793).
	githubBody := []byte("Hello, World!")
	githubHeaders := make(http.Header)
	githubHeaders.Set("X-Hub-Signature-256", "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17")
	if !verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "hmac-sha256", Header: "X-Hub-Signature-256", Prefix: "sha256="}, "It's a Secret to Everybody", githubHeaders, githubBody, time.Now()) {
		t.Fatal("published GitHub signature vector did not verify")
	}
	if verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "hmac-sha256", Header: "X-Hub-Signature-256", Prefix: "sha256="}, "It's a Secret to Everybody", githubHeaders, []byte("Hello, World!\n"), time.Now()) {
		t.Fatal("signature verified after raw-body mutation")
	}

	// Standard Webhooks official PHP library test vector at
	// standard-webhooks/standard-webhooks commit
	// d897a9ffdcbb694d8b7fcfbbe18aba43fe0dbddf,
	// libraries/php/tests/WebhookTest.php::testSignFunctionWorks.
	standardHeaders := make(http.Header)
	standardHeaders.Set("webhook-id", "msg_p5jXN8AQM9LWM0D4loKWxJek")
	standardHeaders.Set("webhook-timestamp", "1614265330")
	standardHeaders.Set("webhook-signature", "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=")
	standardBody := []byte(`{"test": 2432232314}`)
	if !verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "standard-webhooks", Header: "webhook-signature"}, "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", standardHeaders, standardBody, time.Unix(1614265330, 0)) {
		t.Fatal("published Standard Webhooks signature vector did not verify")
	}
	if verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "standard-webhooks", Header: "webhook-signature"}, "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", standardHeaders, standardBody, time.Now()) {
		t.Fatal("stale Standard Webhooks timestamp was accepted")
	}
	standardHeaders.Set("webhook-timestamp", "1614265631")
	if verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "standard-webhooks", Header: "webhook-signature"}, "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", standardHeaders, standardBody, time.Unix(1614265330, 0)) {
		t.Fatal("future Standard Webhooks timestamp was accepted")
	}
}

func TestWebhookTaskStartFailureMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		reason string
	}{
		{"invalid repositories", fmt.Errorf("%w: repository invalid", instances.ErrTaskInvalid), http.StatusConflict, "task repositories or request are invalid"},
		{"queue full", fmt.Errorf("%w: task queue is full", instances.ErrTaskConflict), http.StatusServiceUnavailable, "target agent is unavailable"},
		{"stopped", fmt.Errorf("%w: agent stopped", instances.ErrTaskConflict), http.StatusServiceUnavailable, "target agent is unavailable"},
		{"starting", fmt.Errorf("%w: agent is not Running", instances.ErrTaskConflict), http.StatusServiceUnavailable, "target agent is unavailable"},
		{"restarting", fmt.Errorf("%w: agent is restarting", instances.ErrTaskConflict), http.StatusServiceUnavailable, "target agent is unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, reason := webhookTaskStartFailure(tc.err)
			if status != tc.status || reason != tc.reason {
				t.Fatalf("got (%d,%q), want (%d,%q)", status, reason, tc.status, tc.reason)
			}
		})
	}
}

func TestWebhookDeliveryEarlyStatuses(t *testing.T) {
	for _, tc := range []struct {
		name        string
		body        string
		contentType string
		enabled     bool
		secret      bool
		filter      bool
		duplicate   bool
		invalidVars bool
		rateLimited bool
		stopped     bool
		want        int
	}{
		{name: "content type", body: "{}", contentType: "text/plain", enabled: true, secret: true, want: 415},
		{name: "oversize", body: strings.Repeat("x", webhookBodyLimit+1), contentType: "application/json", enabled: true, secret: true, want: 413},
		{name: "unknown credentials", body: "{}", contentType: "application/json", enabled: true, secret: true, want: 401},
		{name: "missing secret", body: "{}", contentType: "application/json", enabled: true, secret: false, want: 401},
		{name: "invalid JSON", body: "not-json", contentType: "application/json", enabled: true, secret: true, want: 400},
		{name: "disabled", body: "{}", contentType: "application/json", enabled: false, secret: true, want: 403},
		{name: "ignored", body: `{}`, contentType: "application/json", enabled: true, secret: true, filter: true, want: 200},
		{name: "duplicate", body: `{}`, contentType: "application/json", enabled: true, secret: true, duplicate: true, want: 200},
		{name: "invalid variables", body: `{}`, contentType: "application/json", enabled: true, secret: true, invalidVars: true, want: 422},
		{name: "hourly limit", body: `{}`, contentType: "application/json", enabled: true, secret: true, rateLimited: true, want: 429},
		{name: "missing target", body: `{}`, contentType: "application/json", enabled: true, secret: true, want: 409},
		{name: "stopped target", body: `{}`, contentType: "application/json", enabled: true, secret: true, stopped: true, want: 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := webhookTestServer(t)
			const id = "wh-receiver-test"
			if tc.name != "unknown credentials" {
				spec := v1alpha1.AgentWebhookSpec{Name: "receiver-test", Owner: "local:alice", Enabled: tc.enabled, Auth: v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"}, Target: v1alpha1.AgentWebhookTarget{Agent: &v1alpha1.AgentWebhookAgentTarget{ID: "bcdfghjklmnp"}}}
				status := v1alpha1.AgentWebhookStatus{}
				if tc.filter {
					spec.Filters = []v1alpha1.AgentWebhookFilter{
						{Path: "event", In: []string{"match"}},
						{Path: "action", In: []string{"create"}},
						{Path: "kind", In: []string{"issue"}},
					}
				}
				if tc.duplicate {
					spec.Duplicates = &v1alpha1.AgentWebhookDuplicates{Header: "X-Event-ID", Window: "1h"}
					key, _ := webhookDuplicateKey(spec.Duplicates, http.Header{"X-Event-Id": []string{"same"}}, []byte(`{}`))
					status.DuplicateKeys = []v1alpha1.AgentWebhookDuplicateKey{{Hash: key, Time: metav1.Now(), TaskID: "first-task", AgentID: "first-agent"}}
				}
				if tc.invalidVars {
					spec.Prompt = "{{value}}"
					spec.Variables = map[string]v1alpha1.AgentWebhookVariable{"value": {Path: "missing", Type: "number"}}
				}
				if tc.rateLimited {
					spec.MaxPerHour = 1
					status.StartedTimes = []metav1.Time{metav1.Now()}
				}
				obj := &v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}, Spec: spec, Status: status}
				if err := s.templateClient.Create(context.Background(), obj); err != nil {
					t.Fatal(err)
				}
				if tc.secret {
					sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}, Data: map[string][]byte{"secret": []byte("test-secret")}}
					if err := s.templateClient.Create(context.Background(), sec); err != nil {
						t.Fatal(err)
					}
				}
				if tc.stopped {
					stored := s.addInstance(t, "stopped-agent", "bcdfghjklmnp", "local:alice")
					stored.Stopped = true
					if err := s.store.SaveSpec(context.Background(), stored, "test"); err != nil {
						t.Fatal(err)
					}
				}
			}
			req := httptest.NewRequest(http.MethodPost, "/hooks/"+strings.TrimPrefix(id, "wh-"), strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("X-Token", "test-secret")
			if tc.duplicate {
				req.Header.Set("X-Event-ID", "same")
			}
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.name == "ignored" {
				stored := &v1alpha1.AgentWebhook{}
				if err := s.templateClient.Get(context.Background(), types.NamespacedName{Name: id, Namespace: ownershipTestNS}, stored); err != nil {
					t.Fatal(err)
				}
				if len(stored.Status.Ignored) != 1 || stored.Status.Ignored[0].Filter != 0 {
					t.Fatalf("ignored entries = %+v, want one entry for filter 0", stored.Status.Ignored)
				}
			}
		})
	}
}

type webhookReadError struct{}

func (webhookReadError) Read([]byte) (int, error) { return 0, errors.New("simulated read timeout") }

func TestWebhookDeliveryReadFailure(t *testing.T) {
	s := webhookTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/hooks/read-error", webhookReadError{})
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != 408 {
		t.Fatalf("status=%d want 408", rec.Code)
	}
}

func TestWebhookUnknownIDsDoNotAllocateAuthFailureState(t *testing.T) {
	s := webhookTestServer(t)
	for i := 0; i < 10000; i++ {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/hooks/random-%d", i), strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d for unknown id", rec.Code)
		}
	}
	s.webhookCoalesceMu.Lock()
	defer s.webhookCoalesceMu.Unlock()
	if len(s.webhookPendingAuth) != 0 || len(s.webhookLastStatusWrite) != 0 || len(s.webhookFlushScheduled) != 0 {
		t.Fatalf("unknown IDs allocated maps: auth=%d last=%d scheduled=%d", len(s.webhookPendingAuth), len(s.webhookLastStatusWrite), len(s.webhookFlushScheduled))
	}
}

func TestWebhookReceiverUnavailableInNoneModeThroughMux(t *testing.T) {
	s := webhookTestServer(t)
	s.authMode = AuthModeNone
	req := httptest.NewRequest(http.MethodPost, "/hooks/no-auth", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d want 404", rec.Code)
	}
}

func TestDedicatedWebhookHandlerIsNarrowAndUsesSameNoneModeGuard(t *testing.T) {
	s := webhookTestServer(t)
	for _, path := range []string{"/", "/api/version", "/docs", "/hooks/id"} {
		rec := httptest.NewRecorder()
		s.WebhookHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status=%d want 404", path, rec.Code)
		}
	}
	s.authMode = AuthModeNone
	rec := httptest.NewRecorder()
	s.WebhookHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/id", strings.NewReader(`{}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("none-mode status=%d want 404", rec.Code)
	}
}

func TestWebhookReceiverSameResultOnBothHandlers(t *testing.T) {
	s := webhookTestServer(t)
	const id = "wh-handler-parity"
	s.addInstance(t, "parity-agent", "bcdfghjklmnp", "local:alice")
	obj := &v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}, Spec: v1alpha1.AgentWebhookSpec{
		Name: "handler-parity", Owner: "local:alice", Enabled: true,
		Auth:       v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"},
		Target:     v1alpha1.AgentWebhookTarget{Agent: &v1alpha1.AgentWebhookAgentTarget{ID: "bcdfghjklmnp"}},
		Duplicates: &v1alpha1.AgentWebhookDuplicates{Header: "X-Event-ID", Window: "1h"},
	}}
	if err := s.templateClient.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}, Data: map[string][]byte{"secret": []byte("test-secret")}}
	if err := s.templateClient.Create(context.Background(), sec); err != nil {
		t.Fatal(err)
	}
	s.webhookTaskStarter = webhookTaskStarterFunc(func(context.Context, string, instances.TaskRequest) (instances.TaskRecord, error) {
		return instances.TaskRecord{ID: "task-parity", Status: "Queued"}, nil
	})
	var audit bytes.Buffer
	s.auditLogger = NewAuditLogger(&audit)

	type deliveryResult struct {
		status int
		body   string
		audit  AuditRecord
	}
	deliver := func(handler http.Handler, eventID, token string) deliveryResult {
		audit.Reset()
		req := httptest.NewRequest(http.MethodPost, "/hooks/handler-parity", strings.NewReader(`{"event":42}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Token", token)
		req.Header.Set("X-Event-ID", eventID)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		lines := strings.Split(strings.TrimSpace(audit.String()), "\n")
		if len(lines) != 1 || lines[0] == "" {
			t.Fatalf("audit records=%d, want exactly one: %q", len(lines), audit.String())
		}
		var record AuditRecord
		if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
			t.Fatalf("decode audit record: %v", err)
		}
		return deliveryResult{status: rec.Code, body: rec.Body.String(), audit: record}
	}
	assertSameAudit := func(a, b AuditRecord) {
		t.Helper()
		if a.Actor != b.Actor || a.Action != b.Action || a.Target != b.Target {
			t.Fatalf("audit records differ: first actor=%+v action=%q target=%+v; second actor=%+v action=%q target=%+v", a.Actor, a.Action, a.Target, b.Actor, b.Action, b.Target)
		}
		if a.Action != "webhook.delivery" {
			t.Fatalf("audit action=%q want webhook.delivery", a.Action)
		}
	}

	mainOK := deliver(s.Handler(), "success-main", "test-secret")
	dedicatedOK := deliver(s.WebhookHandler(), "success-dedicated", "test-secret")
	if mainOK.status != http.StatusAccepted || dedicatedOK.status != mainOK.status {
		t.Fatalf("success statuses main=%d dedicated=%d, want both 202", mainOK.status, dedicatedOK.status)
	}
	if mainOK.body != dedicatedOK.body {
		t.Fatalf("success response bodies differ: main=%q dedicated=%q", mainOK.body, dedicatedOK.body)
	}
	assertSameAudit(mainOK.audit, dedicatedOK.audit)
	if mainOK.audit.Actor.Subject != "webhook:handler-parity" || mainOK.audit.Target.Kind != "webhook" || mainOK.audit.Target.ID != "handler-parity" {
		t.Fatalf("unexpected webhook audit actor/target: actor=%+v target=%+v", mainOK.audit.Actor, mainOK.audit.Target)
	}

	mainBad := deliver(s.Handler(), "bad-main", "wrong-secret")
	dedicatedBad := deliver(s.WebhookHandler(), "bad-dedicated", "wrong-secret")
	if mainBad.status != http.StatusUnauthorized || dedicatedBad.status != mainBad.status {
		t.Fatalf("bad signature statuses main=%d dedicated=%d, want both 401", mainBad.status, dedicatedBad.status)
	}
	if mainBad.body != dedicatedBad.body {
		t.Fatalf("bad signature response bodies differ: main=%q dedicated=%q", mainBad.body, dedicatedBad.body)
	}
	assertSameAudit(mainBad.audit, dedicatedBad.audit)

	audit.Reset()
	rec := httptest.NewRecorder()
	s.WebhookHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hooks/handler-parity", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("dedicated GET status=%d want 404", rec.Code)
	}
	if audit.Len() != 0 {
		t.Fatalf("dedicated GET emitted an audit record: %q", audit.String())
	}
}

func TestWebhookHistoryAndIgnoredStatusCaps(t *testing.T) {
	s := webhookTestServer(t)
	const id = "wh-status-caps"
	obj := &v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}}
	if err := s.templateClient.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	rows := make([]v1alpha1.AgentWebhookIgnoredDelivery, 12)
	for i := range rows {
		rows[i] = v1alpha1.AgentWebhookIgnoredDelivery{Filter: int32(i), Value: fmt.Sprint(i)}
	}
	s.flushCoalescedWebhookStatus(context.Background(), id, 0, rows)
	for i := 0; i < 55; i++ {
		s.recordWebhook(context.Background(), id, "rejected", fmt.Sprint(i), nil, "", "", false)
	}
	stored := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), types.NamespacedName{Namespace: ownershipTestNS, Name: id}, stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Status.Ignored) != 10 || len(stored.Status.History) != 50 {
		t.Fatalf("ignored=%d history=%d", len(stored.Status.Ignored), len(stored.Status.History))
	}
}

type webhookTaskStarterFunc func(context.Context, string, instances.TaskRequest) (instances.TaskRecord, error)

func (f webhookTaskStarterFunc) StartTask(ctx context.Context, id string, req instances.TaskRequest) (instances.TaskRecord, error) {
	return f(ctx, id, req)
}

type staleWebhookReader struct {
	client.Reader
	webhook *v1alpha1.AgentWebhook
}

func (r staleWebhookReader) Get(_ context.Context, _ types.NamespacedName, out client.Object, _ ...client.GetOption) error {
	if dst, ok := out.(*v1alpha1.AgentWebhook); ok {
		*dst = *r.webhook.DeepCopy()
		return nil
	}
	return errors.New("unexpected uncached read type")
}

func TestWebhookConcurrentDuplicateStartsOneTask(t *testing.T) {
	s := webhookTestServer(t)
	const id = "wh-concurrent-hook"
	s.addInstance(t, "persistent-agent", "bcdfghjklmnp", "local:alice")
	obj := &v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}, Spec: v1alpha1.AgentWebhookSpec{Name: "concurrent-hook", Owner: "local:alice", Enabled: true, Auth: v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"}, Prompt: "Run {{event}}", Variables: map[string]v1alpha1.AgentWebhookVariable{"event": {Path: "event", Type: "number"}}, Target: v1alpha1.AgentWebhookTarget{Agent: &v1alpha1.AgentWebhookAgentTarget{ID: "bcdfghjklmnp"}}, MaxPerHour: 1, Duplicates: &v1alpha1.AgentWebhookDuplicates{Header: "X-Event-ID", Window: "1h"}}}
	if err := s.templateClient.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	s.SetWebhookStatusReader(staleWebhookReader{Reader: s.templateClient, webhook: obj.DeepCopy()})
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: ownershipTestNS}, Data: map[string][]byte{"secret": []byte("test-secret")}}
	if err := s.templateClient.Create(context.Background(), sec); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	starts := 0
	actors := []string{}
	s.webhookTaskStarter = webhookTaskStarterFunc(func(ctx context.Context, _ string, _ instances.TaskRequest) (instances.TaskRecord, error) {
		mu.Lock()
		defer mu.Unlock()
		starts++
		actors = append(actors, instances.ActorFrom(ctx))
		return instances.TaskRecord{ID: "task-1", Status: "Queued"}, nil
	})
	start := make(chan struct{})
	type response struct {
		code int
		body string
	}
	codes := make(chan response, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "/hooks/"+id, strings.NewReader(`{"event":42}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Token", "test-secret")
			req.Header.Set("X-Event-ID", "event-1")
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, req)
			codes <- response{code: rec.Code, body: rec.Body.String()}
		}()
	}
	close(start)
	wg.Wait()
	close(codes)
	got := map[int]int{}
	var startedBody string
	for result := range codes {
		got[result.code]++
		if result.code == http.StatusAccepted {
			startedBody = result.body
		}
	}
	if got[202] != 1 || got[200] != 1 {
		stored := &v1alpha1.AgentWebhook{}
		_ = s.templateClient.Get(context.Background(), types.NamespacedName{Namespace: ownershipTestNS, Name: id}, stored)
		t.Fatalf("responses=%v, status=%+v, want one 202 and one 200", got, stored.Status)
	}
	mu.Lock()
	defer mu.Unlock()
	if starts != 1 {
		t.Fatalf("task starts=%d, want 1", starts)
	}
	if len(actors) != 1 || actors[0] != "webhook: concurrent-hook" {
		t.Fatalf("task actors=%v", actors)
	}
	var responseBody webhookResponse
	if err := json.Unmarshal([]byte(startedBody), &responseBody); err != nil || responseBody.AgentID != "bcdfghjklmnp" || responseBody.TaskID != "task-1" {
		t.Fatalf("202 response=%q err=%v", startedBody, err)
	}
	stored := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), types.NamespacedName{Namespace: ownershipTestNS, Name: id}, stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status.Started != 1 || len(stored.Status.StartedTimes) != 1 || len(stored.Status.History) != 1 {
		t.Fatalf("started=%d times=%d history=%d", stored.Status.Started, len(stored.Status.StartedTimes), len(stored.Status.History))
	}
	h := stored.Status.History[0]
	if h.Result != "started" || h.AgentID != responseBody.AgentID || h.TaskID != responseBody.TaskID || h.Variables["event"] != "42" {
		t.Fatalf("history=%+v", h)
	}
	if len(stored.Status.DuplicateKeys) != 1 || len(stored.Status.DuplicateKeys[0].Hash) != 64 || stored.Status.DuplicateKeys[0].Hash == "event-1" {
		t.Fatalf("duplicate key was not stored as a short hash: %+v", stored.Status.DuplicateKeys)
	}
	req := httptest.NewRequest(http.MethodPost, "/hooks/"+id, strings.NewReader(`{"event":43}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Token", "test-secret")
	req.Header.Set("X-Event-ID", "event-2")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("stale-reader hourly limit status=%d want 429 body=%s", rec.Code, rec.Body.String())
	}
}

func TestWebhookMaxPerHourCountsPersistedAndInMemoryStartsOnce(t *testing.T) {
	s := webhookTestServer(t)
	const objectName = "wh-rate-limit-hook"
	s.addInstance(t, "persistent-agent", "bcdfghjklmnp", "local:alice")
	obj := &v1alpha1.AgentWebhook{
		ObjectMeta: metav1.ObjectMeta{Name: objectName, Namespace: ownershipTestNS},
		Spec: v1alpha1.AgentWebhookSpec{
			Name: "rate-limit-hook", Owner: "local:alice", Enabled: true,
			Auth:       v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"},
			Target:     v1alpha1.AgentWebhookTarget{Agent: &v1alpha1.AgentWebhookAgentTarget{ID: "bcdfghjklmnp"}},
			MaxPerHour: 3,
			Duplicates: &v1alpha1.AgentWebhookDuplicates{Header: "X-Event-ID", Window: "1h"},
		},
	}
	if err := s.templateClient.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: objectName, Namespace: ownershipTestNS}, Data: map[string][]byte{"secret": []byte("test-secret")}}
	if err := s.templateClient.Create(context.Background(), sec); err != nil {
		t.Fatal(err)
	}
	starts := 0
	s.webhookTaskStarter = webhookTaskStarterFunc(func(context.Context, string, instances.TaskRequest) (instances.TaskRecord, error) {
		starts++
		return instances.TaskRecord{ID: fmt.Sprintf("task-%d", starts), Status: "Queued"}, nil
	})
	for i, want := range []int{http.StatusAccepted, http.StatusAccepted, http.StatusAccepted, http.StatusTooManyRequests} {
		req := httptest.NewRequest(http.MethodPost, "/hooks/rate-limit-hook", strings.NewReader(`{"event":42}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Token", "test-secret")
		req.Header.Set("X-Event-ID", fmt.Sprintf("event-%d", i))
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != want {
			stored := &v1alpha1.AgentWebhook{}
			_ = s.templateClient.Get(context.Background(), types.NamespacedName{Namespace: ownershipTestNS, Name: objectName}, stored)
			t.Fatalf("delivery %d status=%d want %d body=%s max=%d started=%d times=%d recent=%d", i+1, rec.Code, want, rec.Body.String(), stored.Spec.MaxPerHour, stored.Status.Started, len(stored.Status.StartedTimes), len(s.recentWebhookDeliveries(objectName, time.Now()).starts))
		}
	}
	stored := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), types.NamespacedName{Namespace: ownershipTestNS, Name: objectName}, stored); err != nil {
		t.Fatal(err)
	}
	if starts != 3 || stored.Status.Started != 3 || len(stored.Status.StartedTimes) != 3 {
		t.Fatalf("starts=%d persisted=%d times=%d, want three", starts, stored.Status.Started, len(stored.Status.StartedTimes))
	}
}

func TestWebhookTokenAndMalformedSignatures(t *testing.T) {
	h := make(http.Header)
	h.Set("X-Token", "Bearer secret")
	if !verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token", Prefix: "Bearer "}, "secret", h, nil, time.Now()) {
		t.Fatal("valid token rejected")
	}
	h.Set("X-Token", "secret")
	if verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token", Prefix: "Bearer "}, "secret", h, nil, time.Now()) {
		t.Fatal("token without configured prefix accepted")
	}
	h.Set("X-Token", "")
	if verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "token", Header: "X-Token"}, "secret", h, nil, time.Now()) {
		t.Fatal("empty token accepted")
	}
	h.Set("webhook-id", "id")
	h.Set("webhook-timestamp", "not-a-time")
	h.Set("webhook-signature", "v1,not-base64")
	if verifyWebhookSignature(v1alpha1.AgentWebhookAuth{Type: "standard-webhooks", Header: "webhook-signature"}, "whsec_%%%", h, []byte("{}"), time.Now()) {
		t.Fatal("malformed Standard Webhooks credential accepted")
	}
}
