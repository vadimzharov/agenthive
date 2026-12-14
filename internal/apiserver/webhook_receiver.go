package apiserver

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	webhookeval "github.com/vadimzharov/agenthive/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const webhookBodyLimit = 1 << 20

type webhookResponse struct {
	Result  string `json:"result"`
	Reason  string `json:"reason,omitempty"`
	AgentID string `json:"agentId,omitempty"`
	TaskID  string `json:"taskId,omitempty"`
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
	if s.templateClient == nil || s.definitionNS == "" {
		writeError(w, 503, errors.New("webhook storage unavailable"))
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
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
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	id := r.PathValue("id")
	obj := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: id}, obj); err != nil {
		s.authFailure(ctx, id)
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
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload == nil {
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
		for _, o := range outcomes {
			if !o.Matched {
				_ = s.mutateWebhookStatus(ctx, id, func(st *v1alpha1.AgentWebhookStatus) {
					st.Ignored = append(st.Ignored, v1alpha1.AgentWebhookIgnoredDelivery{Time: metav1.Now(), Filter: int32(o.Index), Value: o.Value})
					if len(st.Ignored) > 10 {
						st.Ignored = st.Ignored[len(st.Ignored)-10:]
					}
				})
			}
		}
		if target != nil {
			target.reason = "delivery ignored"
		}
		writeJSON(w, 200, webhookResponse{Result: "ignored"})
		return
	}
	lock := s.webhookLock(id)
	lock.Lock()
	defer lock.Unlock()
	key, hasKey := webhookDuplicateKey(obj.Spec.Duplicates, r.Header, body)
	if hasKey {
		for _, old := range obj.Status.DuplicateKeys {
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
	if obj.Spec.MaxPerHour > 0 && countRecentWebhookStarts(obj.Status.StartedTimes, time.Now()) >= int(obj.Spec.MaxPerHour) {
		s.recordWebhook(ctx, id, "rejected", "rate limit exceeded", values, "", "", false)
		writeError(w, 429, errors.New("webhook rate limit exceeded"))
		return
	}
	ownerRole := s.webhookOwnerRole(obj.Spec.Owner)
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
	taskCtx := instances.WithActor(ctx, "webhook:"+id)
	record, err := s.provisioner.StartTask(taskCtx, obj.Spec.Target.Agent.ID, instances.TaskRequest{Instructions: prompt, Repos: repos, TimeoutSeconds: int(obj.Spec.Target.Agent.TimeoutSeconds)})
	if err != nil {
		s.recordWebhook(ctx, id, "rejected", "target could not accept task", values, "", "", false)
		writeError(w, 503, errors.New("target could not accept task"))
		return
	}
	_ = s.mutateWebhookStatus(ctx, id, func(st *v1alpha1.AgentWebhookStatus) {
		st.Started++
		now := metav1.Now()
		st.StartedTimes = append(st.StartedTimes, now)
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
	})
	if target != nil {
		target.reason = "delivery started"
	}
	writeJSON(w, 202, webhookResponse{Result: "started", AgentID: obj.Spec.Target.Agent.ID, TaskID: record.ID})
}

func verifyWebhookSignature(auth v1alpha1.AgentWebhookAuth, secret string, h http.Header, body []byte, now time.Time) bool {
	value := strings.TrimSpace(h.Get(auth.Header))
	if value == "" || secret == "" {
		return false
	}
	switch auth.Type {
	case "token":
		return hmac.Equal([]byte(strings.TrimPrefix(value, auth.Prefix)), []byte(secret))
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
func (s *Server) authFailure(ctx context.Context, id string) {
	_ = s.mutateWebhookStatus(ctx, id, func(st *v1alpha1.AgentWebhookStatus) {
		st.AuthFailures++
		now := metav1.Now()
		st.LastAuthFailure = &now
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
		if e := s.templateClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: id}, obj); e != nil {
			return e
		}
		before := obj.DeepCopy()
		fn(&obj.Status)
		if e := s.templateClient.Status().Update(ctx, obj); e == nil {
			return nil
		} else if !apierrors.IsConflict(e) {
			return e
		}
		_ = before
	}
	return fmt.Errorf("webhook status conflict retries exhausted")
}
