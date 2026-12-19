package apiserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	webhookeval "github.com/vadimzharov/agenthive/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const webhookBodyLimit = 1 << 20

type webhookTaskStarter interface {
	StartTask(context.Context, string, instances.TaskRequest) (instances.TaskRecord, error)
}

type webhookResponse struct {
	Result  string `json:"result"`
	Reason  string `json:"reason,omitempty"`
	AgentID string `json:"agentId,omitempty"`
	TaskID  string `json:"taskId,omitempty"`
}

type webhookRecentDeliveries struct {
	keys   []v1alpha1.AgentWebhookDuplicateKey
	starts []time.Time
}

func deliveryOutcome(status int) string {
	switch status {
	case 202:
		return "started"
	case 200:
		return "ignored or duplicate"
	default:
		return "rejected"
	}
}

func deliveryAuditReason(status int) string {
	switch status {
	case 200:
		return "delivery ignored or duplicate"
	case 202:
		return "task queued"
	case 400:
		return "invalid JSON body"
	case 401:
		return "invalid webhook credentials"
	case 403:
		return "webhook disabled"
	case 408:
		return "request body read timed out"
	case 409:
		return "owner rights or target unavailable"
	case 413:
		return "request body too large"
	case 415:
		return "unsupported content type"
	case 422:
		return "webhook variables rejected"
	case 429:
		return "webhook rate limit exceeded"
	case 503:
		return "target unavailable"
	default:
		return "delivery rejected"
	}
}

func (s *Server) webhookLock(id string) *sync.Mutex {
	s.webhookLocksMu.Lock()
	defer s.webhookLocksMu.Unlock()
	if s.webhookLocks == nil {
		s.webhookLocks = map[string]*sync.Mutex{}
	}
	if s.webhookLocks[id] == nil {
		s.webhookLocks[id] = &sync.Mutex{}
	}
	return s.webhookLocks[id]
}

func (s *Server) handleWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	if blocked, reason := s.restoreBlocked(r.Context()); blocked {
		writeRestoreBlocked(w, reason)
		return
	}
	if s.templateClient == nil || s.definitionNS == "" {
		writeError(w, 503, errors.New("webhook storage unavailable"))
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(6 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, webhookBodyLimit)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, 413, errors.New("request body too large"))
		} else {
			writeError(w, 408, errors.New("request body read timed out"))
		}
		return
	}
	if !strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
		writeError(w, 415, errors.New("Content-Type must be application/json"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	id := r.PathValue("id")
	if !strings.HasPrefix(id, "wh-") {
		id = "wh-" + id
	}
	obj := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: id}, obj); err != nil {
		if !apierrors.IsNotFound(err) {
			s.authFailure(ctx, id)
		}
		writeError(w, 401, errors.New("invalid webhook credentials"))
		return
	}
	secret := &corev1.Secret{}
	if err := s.templateClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: id}, secret); err != nil || len(secret.Data["secret"]) == 0 || !verifyWebhookSignature(obj.Spec.Auth, string(secret.Data["secret"]), r.Header, body, time.Now()) {
		s.authFailure(ctx, id)
		writeError(w, 401, errors.New("invalid webhook credentials"))
		return
	}
	target := resourceTargetFromContext(r.Context())
	if target != nil {
		target.owner = obj.Spec.Owner
	}
	if !obj.Spec.Enabled {
		s.recordWebhook(ctx, id, "rejected", "webhook is disabled", nil, "", "", false)
		writeError(w, 403, errors.New("webhook is disabled"))
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		s.recordWebhook(ctx, id, "rejected", "body must be a JSON object", nil, "", "", false)
		writeError(w, 400, errors.New("body must be a JSON object"))
		return
	}
	filters := make([]webhookeval.Filter, len(obj.Spec.Filters))
	for i, f := range obj.Spec.Filters {
		filters[i] = webhookeval.Filter{Header: f.Header, Path: f.Path, In: f.In, NotIn: f.NotIn}
	}
	outcomes, matched, err := webhookeval.EvaluateFilters(filters, r.Header, body)
	if err != nil {
		s.recordWebhook(ctx, id, "rejected", "invalid JSON body", nil, "", "", false)
		writeError(w, 400, errors.New("invalid JSON body"))
		return
	}
	if !matched {
		ignored := make([]v1alpha1.AgentWebhookIgnoredDelivery, 0, 1)
		for _, o := range outcomes {
			if !o.Matched {
				ignored = append(ignored, v1alpha1.AgentWebhookIgnoredDelivery{Time: metav1.Now(), Filter: int32(o.Index), Value: o.Value})
				break
			}
		}
		s.coalesceWebhookStatus(ctx, id, 0, ignored)
		if target != nil {
			target.reason = "delivery ignored"
		}
		writeJSON(w, 200, webhookResponse{Result: "ignored"})
		return
	}
	lock := s.webhookLock(id)
	lock.Lock()
	defer lock.Unlock()
	// A concurrent delivery may have committed while this request waited.
	// Re-fetch status under the per-webhook lock before duplicate/rate checks.
	if err := s.webhookReader().Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: id}, obj); err != nil {
		writeError(w, 503, errors.New("webhook state is unavailable"))
		return
	}
	key, hasKey := webhookDuplicateKey(obj.Spec.Duplicates, r.Header, body)
	recent := s.recentWebhookDeliveries(id, time.Now())
	if hasKey {
		allKeys := append(append([]v1alpha1.AgentWebhookDuplicateKey(nil), obj.Status.DuplicateKeys...), recent.keys...)
		for _, old := range allKeys {
			if old.Hash == key && time.Since(old.Time.Time) < mustWebhookDuration(obj.Spec.Duplicates.Window) {
				if target != nil {
					target.reason = "delivery duplicate"
				}
				writeJSON(w, 200, webhookResponse{Result: "duplicate", AgentID: old.AgentID, TaskID: old.TaskID})
				return
			}
		}
	}
	vars := map[string]webhookeval.Variable{}
	for name, v := range obj.Spec.Variables {
		vars[name] = webhookeval.Variable{Path: v.Path, Type: v.Type, Values: v.Values, Pattern: v.Pattern, Default: v.Default}
	}
	prompt, values, err := webhookeval.RenderPrompt(obj.Spec.Prompt, vars, body)
	if err != nil {
		s.recordWebhook(ctx, id, "rejected", "variables did not validate", nil, "", "", false)
		writeError(w, 422, errors.New("webhook variables did not validate"))
		return
	}
	if obj.Spec.MaxPerHour > 0 && countRecentWebhookStartsWithMemory(obj.Status.StartedTimes, recent.starts, time.Now()) >= int(obj.Spec.MaxPerHour) {
		s.recordWebhook(ctx, id, "rejected", "rate limit exceeded", values, "", "", false)
		writeError(w, 429, errors.New("webhook rate limit exceeded"))
		return
	}
	var roleResolver subjectRoleResolver
	if s.localAuth != nil {
		roleResolver = s.localAuth
	}
	ownerRole, ownerExists := resolveOwnerRole(s.authMode, obj.Spec.Owner, "", "", false, roleResolver, s.configuredAdminUsers)
	if !ownerExists {
		s.recordWebhook(ctx, id, "rejected", "webhook owner no longer exists", values, "", "", false)
		writeError(w, 409, errors.New("webhook owner is no longer available"))
		return
	}
	if obj.Spec.Target.Template != nil {
		s.startWebhookTemplateTask(w, r, ctx, obj, id, prompt, values, key, hasKey, ownerRole)
		return
	}
	specs, err := s.provisioner.Specs(ctx)
	if err != nil {
		s.recordWebhook(ctx, id, "rejected", "target unavailable", values, "", "", false)
		writeError(w, 409, errors.New("webhook target is unavailable"))
		return
	}
	var targetSpec *instances.StoredSpec
	for i := range specs {
		if specs[i].ID == obj.Spec.Target.Agent.ID {
			targetSpec = &specs[i]
			break
		}
	}
	if targetSpec == nil || (ownerRole != "admin" && instances.EffectiveOwner(targetSpec.Owner) != instances.EffectiveOwner(obj.Spec.Owner)) {
		s.recordWebhook(ctx, id, "rejected", "owner rights or target changed", values, "", "", false)
		writeError(w, 409, errors.New("webhook owner rights or target are no longer valid"))
		return
	}
	if targetSpec.Stopped || targetSpec.Provisioning {
		s.recordWebhook(ctx, id, "rejected", "target agent is not running", values, "", "", false)
		writeError(w, 503, errors.New("target agent is not running"))
		return
	}
	repos := make([]instances.RepoSpec, len(obj.Spec.Repositories))
	for i, v := range obj.Spec.Repositories {
		repos[i] = instances.RepoSpec{URL: v.URL, Ref: v.Branch}
	}
	taskCtx := instances.WithActor(ctx, "webhook: "+obj.Spec.Name)
	starter := webhookTaskStarter(s.provisioner)
	if s.webhookTaskStarter != nil {
		starter = s.webhookTaskStarter
	}
	record, err := starter.StartTask(taskCtx, obj.Spec.Target.Agent.ID, instances.TaskRequest{Instructions: prompt, Repos: repos, TimeoutSeconds: int(obj.Spec.Target.Agent.TimeoutSeconds)})
	if err != nil {
		status, reason := webhookTaskStartFailure(err)
		s.recordWebhook(ctx, id, "rejected", reason, values, "", "", false)
		writeError(w, status, errors.New(reason))
		return
	}
	now := metav1.Now()
	s.rememberWebhookDelivery(id, key, hasKey, obj.Spec.Target.Agent.ID, record.ID, now.Time)
	if err := s.mutateWebhookStatus(ctx, id, func(st *v1alpha1.AgentWebhookStatus) {
		st.Started++
		st.StartedTimes = append(st.StartedTimes, now)
		starts := st.StartedTimes[:0]
		for _, started := range st.StartedTimes {
			if now.Sub(started.Time) < time.Hour {
				starts = append(starts, started)
			}
		}
		st.StartedTimes = starts
		if len(st.StartedTimes) > 500 {
			st.StartedTimes = st.StartedTimes[len(st.StartedTimes)-500:]
		}
		keep := st.StartedTimes[:0]
		for _, t := range st.StartedTimes {
			if time.Since(t.Time) < time.Hour {
				keep = append(keep, t)
			}
		}
		st.StartedTimes = keep
		st.History = append(st.History, v1alpha1.AgentWebhookDelivery{Time: now, Result: "started", Variables: values, AgentID: obj.Spec.Target.Agent.ID, TaskID: record.ID})
		if len(st.History) > 50 {
			st.History = st.History[len(st.History)-50:]
		}
		if hasKey {
			st.DuplicateKeys = append(st.DuplicateKeys, v1alpha1.AgentWebhookDuplicateKey{Hash: key, Time: now, AgentID: obj.Spec.Target.Agent.ID, TaskID: record.ID})
			if len(st.DuplicateKeys) > 500 {
				st.DuplicateKeys = st.DuplicateKeys[len(st.DuplicateKeys)-500:]
			}
		}
	}); err != nil {
		log.Printf("webhook %s started a task but status update failed: %v", id, err)
	}
	if target != nil {
		target.reason = "delivery started"
	}
	writeJSON(w, 202, webhookResponse{Result: "started", AgentID: obj.Spec.Target.Agent.ID, TaskID: record.ID})
}

func webhookTaskStartFailure(err error) (int, string) {
	if errors.Is(err, instances.ErrTaskInvalid) {
		return http.StatusConflict, "task repositories or request are invalid"
	}
	return http.StatusServiceUnavailable, "target agent is unavailable"
}

func webhookTemplateCreateFailure(err error) (int, string) {
	if errors.Is(err, instances.ErrOwnerQuotaLimit) {
		return http.StatusServiceUnavailable, err.Error()
	}
	if apierrors.IsInvalid(err) || apierrors.IsForbidden(err) || apierrors.IsBadRequest(err) {
		return http.StatusConflict, "template task agent is not permitted by current settings"
	}
	message := strings.ToLower(err.Error())
	for _, permanent := range []string{"quota", "field is disabled", "not authorized", "credential rights", "not permitted", "credential \"", "credential ", "does not exist", "of kind", "ambiguous", "not supported for mode", "requires kubernetes"} {
		if strings.Contains(message, permanent) {
			return http.StatusConflict, "template task agent is not permitted by current settings"
		}
	}
	return http.StatusServiceUnavailable, "webhook task agent could not be created"
}

func (s *Server) startWebhookTemplateTask(w http.ResponseWriter, r *http.Request, ctx context.Context, hook *v1alpha1.AgentWebhook, webhookID, prompt string, variables map[string]string, key string, hasKey bool, ownerRole string) {
	recent := s.recentWebhookDeliveries(webhookID, time.Now())
	target := hook.Spec.Target.Template
	if target == nil || s.templateClient == nil {
		writeError(w, http.StatusConflict, errors.New("webhook template target is unavailable"))
		return
	}
	tpl, err := s.getTemplate(ctx, "tpl-"+target.ID)
	if err != nil || !s.templateVisible(ownerRequest(r, hook.Spec.Owner, ownerRole), *tpl) {
		s.recordWebhook(ctx, webhookID, "rejected", "template or owner rights unavailable", variables, "", "", false)
		writeError(w, http.StatusConflict, errors.New("webhook template or owner rights are no longer valid"))
		return
	}
	var fixed instances.CreateRequest
	if err := json.Unmarshal(tpl.Spec.Instance.Raw, &fixed); err != nil || fixed.Mode != "task" || fixed.VolumeRetentionPolicy == "retain" || !templateParameterOpen(tpl.Spec.Parameters, "taskInstructions") {
		s.recordWebhook(ctx, webhookID, "rejected", "template is not eligible for webhook task agents", variables, "", "", false)
		writeError(w, http.StatusConflict, errors.New("template is no longer eligible for webhook task agents"))
		return
	}
	parameters := map[string]json.RawMessage{}
	if len(target.Parameters.Raw) > 0 && string(target.Parameters.Raw) != "null" {
		if err := json.Unmarshal(target.Parameters.Raw, &parameters); err != nil || parameters == nil {
			writeError(w, http.StatusConflict, errors.New("webhook template parameters are invalid"))
			return
		}
	}
	if raw, err := json.Marshal(prompt); err == nil {
		parameters["taskInstructions"] = raw
	}
	if len(hook.Spec.Repositories) > 0 {
		if !templateParameterOpen(tpl.Spec.Parameters, "repos") {
			s.recordWebhook(ctx, webhookID, "rejected", "template does not allow webhook repositories", variables, "", "", false)
			writeError(w, http.StatusConflict, errors.New("template does not allow webhook repositories"))
			return
		}
		repos := make([]instances.RepoSpec, len(hook.Spec.Repositories))
		for i, repo := range hook.Spec.Repositories {
			repos[i] = instances.RepoSpec{URL: repo.URL, Ref: repo.Branch}
		}
		parameters["repos"], _ = json.Marshal(repos)
	}
	name, err := instances.NewID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("could not allocate task agent name"))
		return
	}
	instanceName := "wh-task-" + name
	deployBody, _ := json.Marshal(map[string]any{"name": instanceName, "templateId": target.ID, "parameters": parameters})
	ownerCtx := instances.WithActor(ctx, hook.Spec.Owner)
	ownerCtx = actor.WithRole(ownerCtx, ownerRole)
	ownerCtx = withIdentity(ownerCtx, Identity{Subject: hook.Spec.Owner, Role: ownerRole, Via: "webhook"}, ownerRole)
	deployReq := r.Clone(ownerCtx)
	deployReq.Body = io.NopCloser(strings.NewReader(string(deployBody)))
	deployRec := httptest.NewRecorder()
	createReq, ok := s.decodeCreateRequest(deployRec, deployReq)
	if !ok {
		reason := "webhook template validation failed"
		s.recordWebhook(ctx, webhookID, "rejected", reason, variables, "", "", false)
		writeError(w, http.StatusConflict, errors.New(reason))
		return
	}
	// Webhook-triggered tasks default to ephemeral workspace unless the
	// template explicitly set workspaceVolume: "persistent".
	if createReq.WorkspaceVolume == "" {
		createReq.WorkspaceVolume = "ephemeral"
	}
	agents, err := s.listWebhookAgents(ctx, webhookID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("webhook capacity is unavailable"))
		return
	}
	running := webhookRunningAgentCount(agents, recent.starts, time.Now())
	if running >= int(target.MaxRunning) {
		s.recordWebhook(ctx, webhookID, "rejected", "webhook capacity reached", variables, "", "", false)
		writeError(w, http.StatusServiceUnavailable, errors.New("webhook task-agent capacity reached"))
		return
	}
	createReq.WebhookID = webhookID
	createReq.TaskTimeoutSeconds = target.TimeoutSeconds
	createReq.WebhookDeleteAfter = target.DeleteFinishedAfter
	createCtx := instances.WithActor(ownerCtx, hook.Spec.Owner)
	created, err := s.provisioner.Create(createCtx, createReq, false)
	if err != nil {
		log.Printf("webhook %s: creating template task agent: %v", webhookID, err)
		status, reason := webhookTemplateCreateFailure(err)
		historyReason := "template task agent could not be created"
		if errors.Is(err, instances.ErrOwnerQuotaLimit) {
			historyReason = reason
		}
		s.recordWebhook(ctx, webhookID, "rejected", historyReason, variables, "", "", false)
		writeError(w, status, errors.New(reason))
		return
	}
	now := metav1.Now()
	s.rememberWebhookDelivery(webhookID, key, hasKey, created.Spec.ID, "", now.Time)
	_ = s.mutateWebhookStatus(ctx, webhookID, func(st *v1alpha1.AgentWebhookStatus) {
		st.Started++
		st.StartedTimes = append(st.StartedTimes, now)
		st.History = append(st.History, v1alpha1.AgentWebhookDelivery{Time: now, Result: "started", Variables: variables, AgentID: created.Spec.ID})
		if len(st.History) > 50 {
			st.History = st.History[len(st.History)-50:]
		}
		if hasKey {
			st.DuplicateKeys = append(st.DuplicateKeys, v1alpha1.AgentWebhookDuplicateKey{Hash: key, Time: now, AgentID: created.Spec.ID})
			if len(st.DuplicateKeys) > 500 {
				st.DuplicateKeys = st.DuplicateKeys[len(st.DuplicateKeys)-500:]
			}
		}
	})
	writeJSON(w, http.StatusAccepted, webhookResponse{Result: "started", AgentID: created.Spec.ID})
}

func webhookRunningAgentCount(instancesList []v1alpha1.AgentInstance, recentStarts []time.Time, now time.Time) int {
	running := 0
	for _, inst := range instancesList {
		if !webhookAgentFinished(inst) {
			running++
		}
	}
	for _, started := range recentStarts {
		if now.Sub(started) >= 0 && now.Sub(started) < time.Minute {
			running++
		}
	}
	return running
}

func webhookAgentFinished(instance v1alpha1.AgentInstance) bool {
	if instance.Status.Phase == "Failed" {
		return true
	}
	if instance.Status.TaskStatus == "Succeeded" || instance.Status.TaskStatus == "Failed" {
		return true
	}
	return !instance.Status.Provisioning && (instance.Status.WorkloadPhase == "Succeeded" || instance.Status.WorkloadPhase == "Failed")
}

func ownerRequest(r *http.Request, owner, role string) *http.Request {
	ctx := instances.WithActor(r.Context(), owner)
	ctx = actor.WithRole(ctx, role)
	return r.WithContext(withIdentity(ctx, Identity{Subject: owner, Role: role, Via: "webhook"}, role))
}

func templateParameterOpen(parameters []v1alpha1.AgentTemplateParameter, field string) bool {
	for _, parameter := range parameters {
		if parameter.Field == field {
			return true
		}
	}
	return false
}

// listWebhookAgents lists the AgentInstances a webhook started, through the
// uncached reader so an agent created a moment ago is counted. The list is
// scoped to AgentHive's own namespace: the chart's namespaced Role grants
// list there, and AgentInstances live nowhere else.
func (s *Server) listWebhookAgents(ctx context.Context, webhookID string) ([]v1alpha1.AgentInstance, error) {
	list := &v1alpha1.AgentInstanceList{}
	if err := s.webhookReader().List(ctx, list, client.InNamespace(s.definitionNS), client.MatchingLabels{"agenthive.io/webhook": webhookID}); err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (s *Server) webhookReader() client.Reader {
	if s.webhookStatusReader != nil {
		return s.webhookStatusReader
	}
	return s.templateClient
}

func (s *Server) recentWebhookDeliveries(id string, now time.Time) webhookRecentDeliveries {
	s.webhookRecentMu.Lock()
	defer s.webhookRecentMu.Unlock()
	entry := s.webhookRecent[id]
	keys := entry.keys[:0]
	for _, v := range entry.keys {
		if now.Sub(v.Time.Time) < 7*24*time.Hour {
			keys = append(keys, v)
		}
	}
	starts := entry.starts[:0]
	for _, v := range entry.starts {
		if now.Sub(v) < time.Hour {
			starts = append(starts, v)
		}
	}
	entry.keys, entry.starts = keys, starts
	if s.webhookRecent != nil {
		s.webhookRecent[id] = entry
	}
	return entry
}

func (s *Server) rememberWebhookDelivery(id, key string, hasKey bool, agent, task string, at time.Time) {
	s.webhookRecentMu.Lock()
	defer s.webhookRecentMu.Unlock()
	if s.webhookRecent == nil {
		s.webhookRecent = map[string]webhookRecentDeliveries{}
	}
	entry := s.webhookRecent[id]
	entry.starts = append(entry.starts, at)
	if len(entry.starts) > 500 {
		entry.starts = entry.starts[len(entry.starts)-500:]
	}
	if hasKey {
		entry.keys = append(entry.keys, v1alpha1.AgentWebhookDuplicateKey{Hash: key, Time: metav1.NewTime(at), AgentID: agent, TaskID: task})
		if len(entry.keys) > 500 {
			entry.keys = entry.keys[len(entry.keys)-500:]
		}
	}
	s.webhookRecent[id] = entry
}

func verifyWebhookSignature(auth v1alpha1.AgentWebhookAuth, secret string, h http.Header, body []byte, now time.Time) bool {
	headerName := auth.Header
	if auth.Type == "standard-webhooks" {
		headerName = "webhook-signature"
	}
	value := strings.TrimSpace(h.Get(headerName))
	if value == "" || secret == "" {
		return false
	}
	switch auth.Type {
	case "token":
		if auth.Prefix != "" {
			if !strings.HasPrefix(value, auth.Prefix) {
				return false
			}
			value = strings.TrimPrefix(value, auth.Prefix)
		}
		return hmac.Equal([]byte(value), []byte(secret))
	case "hmac-sha256":
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		expected := hex.EncodeToString(mac.Sum(nil))
		if auth.Encoding == "base64" {
			expected = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		return hmac.Equal([]byte(value), []byte(auth.Prefix+expected))
	case "standard-webhooks":
		id, ts := h.Get("webhook-id"), h.Get("webhook-timestamp")
		unix, e := strconv.ParseInt(ts, 10, 64)
		if e != nil || id == "" || absDuration(now.Sub(time.Unix(unix, 0))) > 5*time.Minute {
			return false
		}
		key := strings.TrimPrefix(secret, "whsec_")
		decoded, e := base64.StdEncoding.DecodeString(key)
		if e != nil {
			decoded, e = base64.RawStdEncoding.DecodeString(key)
		}
		if e != nil {
			return false
		}
		mac := hmac.New(sha256.New, decoded)
		mac.Write([]byte(id + "." + ts + "."))
		mac.Write(body)
		want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
		for _, candidate := range strings.Fields(value) {
			if hmac.Equal([]byte(candidate), []byte(want)) {
				return true
			}
		}
		return false
	}
	return false
}
func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
func webhookDuplicateKey(d *v1alpha1.AgentWebhookDuplicates, h http.Header, b []byte) (string, bool) {
	if d == nil {
		return "", false
	}
	var v string
	if d.Header != "" {
		v = h.Get(d.Header)
	} else {
		values, found, e := webhookeval.ResolvePath(b, d.Path)
		if e == nil && found && len(values) > 0 {
			v = values[0]
		}
	}
	if v == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:]), true
}
func mustWebhookDuration(s string) time.Duration {
	d, e := parseWebhookDuration(s)
	if e != nil || d <= 0 {
		return 24 * time.Hour
	}
	return d
}
func countRecentWebhookStarts(v []metav1.Time, now time.Time) int {
	n := 0
	for _, t := range v {
		if now.Sub(t.Time) < time.Hour {
			n++
		}
	}
	return n
}
func countRecentWebhookStartsWithMemory(persisted []metav1.Time, recent []time.Time, now time.Time) int {
	persistedBySecond := make(map[int64]int, len(persisted))
	recentBySecond := make(map[int64]int, len(recent))
	for _, t := range persisted {
		if now.Sub(t.Time) < time.Hour {
			persistedBySecond[t.Unix()]++
		}
	}
	for _, t := range recent {
		if now.Sub(t) < time.Hour {
			recentBySecond[t.Unix()]++
		}
	}
	count := 0
	for second, persistedCount := range persistedBySecond {
		if recentCount := recentBySecond[second]; recentCount > persistedCount {
			count += recentCount
		} else {
			count += persistedCount
		}
		delete(recentBySecond, second)
	}
	for _, recentCount := range recentBySecond {
		count += recentCount
	}
	return count
}
func (s *Server) authFailure(ctx context.Context, id string) {
	s.coalesceWebhookStatus(ctx, id, 1, nil)
}

// coalesceWebhookStatus batches auth-only and ignored-delivery status writes
// to at most one update per webhook every ten seconds.
func (s *Server) coalesceWebhookStatus(ctx context.Context, id string, authFailures int64, ignored []v1alpha1.AgentWebhookIgnoredDelivery) {
	s.webhookCoalesceMu.Lock()
	if s.webhookPendingAuth == nil {
		s.webhookPendingAuth = map[string]int64{}
	}
	if s.webhookPendingIgnored == nil {
		s.webhookPendingIgnored = map[string][]v1alpha1.AgentWebhookIgnoredDelivery{}
	}
	if s.webhookLastStatusWrite == nil {
		s.webhookLastStatusWrite = map[string]time.Time{}
	}
	if s.webhookFlushScheduled == nil {
		s.webhookFlushScheduled = map[string]bool{}
	}
	s.webhookPendingAuth[id] += authFailures
	s.webhookPendingIgnored[id] = append(s.webhookPendingIgnored[id], ignored...)
	delay := 10*time.Second - time.Since(s.webhookLastStatusWrite[id])
	if s.webhookLastStatusWrite[id].IsZero() || delay <= 0 {
		auth, rows := s.takeCoalescedWebhookStatusLocked(id)
		s.webhookLastStatusWrite[id] = time.Now()
		s.webhookFlushScheduled[id] = false
		s.webhookCoalesceMu.Unlock()
		s.flushCoalescedWebhookStatus(ctx, id, auth, rows)
		return
	}
	if !s.webhookFlushScheduled[id] {
		s.webhookFlushScheduled[id] = true
		time.AfterFunc(delay, func() { s.flushScheduledWebhookStatus(id) })
	}
	s.webhookCoalesceMu.Unlock()
}

func (s *Server) takeCoalescedWebhookStatusLocked(id string) (int64, []v1alpha1.AgentWebhookIgnoredDelivery) {
	auth, rows := s.webhookPendingAuth[id], s.webhookPendingIgnored[id]
	delete(s.webhookPendingAuth, id)
	delete(s.webhookPendingIgnored, id)
	return auth, rows
}

func (s *Server) flushScheduledWebhookStatus(id string) {
	s.webhookCoalesceMu.Lock()
	s.webhookFlushScheduled[id] = false
	if s.webhookPendingAuth[id] == 0 && len(s.webhookPendingIgnored[id]) == 0 {
		s.webhookCoalesceMu.Unlock()
		return
	}
	delay := 10*time.Second - time.Since(s.webhookLastStatusWrite[id])
	if delay > 0 {
		s.webhookFlushScheduled[id] = true
		time.AfterFunc(delay, func() { s.flushScheduledWebhookStatus(id) })
		s.webhookCoalesceMu.Unlock()
		return
	}
	auth, rows := s.takeCoalescedWebhookStatusLocked(id)
	s.webhookLastStatusWrite[id] = time.Now()
	s.webhookCoalesceMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s.flushCoalescedWebhookStatus(ctx, id, auth, rows)
}

func (s *Server) flushCoalescedWebhookStatus(ctx context.Context, id string, auth int64, rows []v1alpha1.AgentWebhookIgnoredDelivery) {
	if auth == 0 && len(rows) == 0 {
		return
	}
	_ = s.mutateWebhookStatus(ctx, id, func(st *v1alpha1.AgentWebhookStatus) {
		if auth > 0 {
			st.AuthFailures += auth
			now := metav1.Now()
			st.LastAuthFailure = &now
		}
		st.Ignored = append(st.Ignored, rows...)
		if len(st.Ignored) > 10 {
			st.Ignored = st.Ignored[len(st.Ignored)-10:]
		}
	})
}
func (s *Server) recordWebhook(ctx context.Context, id, result, reason string, values map[string]string, agent, task string, started bool) {
	_ = s.mutateWebhookStatus(ctx, id, func(st *v1alpha1.AgentWebhookStatus) {
		st.History = append(st.History, v1alpha1.AgentWebhookDelivery{Time: metav1.Now(), Result: result, Reason: reason, Variables: values, AgentID: agent, TaskID: task})
		if len(st.History) > 50 {
			st.History = st.History[len(st.History)-50:]
		}
		if started {
			st.Started++
		}
	})
}
func (s *Server) mutateWebhookStatus(ctx context.Context, id string, fn func(*v1alpha1.AgentWebhookStatus)) error {
	for i := 0; i < 5; i++ {
		obj := &v1alpha1.AgentWebhook{}
		if e := s.webhookReader().Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: id}, obj); e != nil {
			return e
		}
		fn(&obj.Status)
		if e := s.templateClient.Status().Update(ctx, obj); e == nil {
			return nil
		} else if !apierrors.IsConflict(e) {
			return e
		}
	}
	return fmt.Errorf("webhook status conflict retries exhausted")
}
