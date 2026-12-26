package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/version"
)

const helperQuestionTimeoutSeconds = 60
const helperQuestionReservationTimeout = 30 * time.Second

type helperQuestionRequest struct {
	Place          string               `json:"place"`
	DocsPage       string               `json:"docsPage"`
	CapabilityDocs string               `json:"capabilityDocs,omitempty"`
	Fields         []helperContextField `json:"fields,omitempty"`
	Question       string               `json:"question"`
	Continue       string               `json:"continue,omitempty"`
}

type helperQuestionResponse struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Answer      string `json:"answer,omitempty"`
	QueuedAhead int    `json:"queuedAhead,omitempty"`
	ErrorCode   string `json:"errorCode,omitempty"`
}

type helperErrorResponse struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

func (s *Server) helperSessionOnly(w http.ResponseWriter, r *http.Request) bool {
	id := identityFromContext(r.Context())
	switch id.Via {
	case "none", "local", "header", "proxy", "oidc", "jwt":
		return true
	default:
		writeJSON(w, http.StatusForbidden, helperErrorResponse{Code: "browser_session_required", Error: "browser sessions are required"})
		return false
	}
}

func (s *Server) helperAvailability(ctx context.Context) (bool, string, string, error) {
	id, err := s.agentSettings.GetHelperAgentID(ctx)
	if err != nil {
		return false, "", "", err
	}
	if id == "" {
		return false, "", "not_configured", nil
	}
	spec, err := s.provisioner.GetStoredSpecByID(ctx, id)
	if err != nil {
		reason, lookupErr := helperAvailabilityLookupError(err)
		if lookupErr != nil {
			return false, "", "", lookupErr
		}
		return false, "", reason, nil
	}
	if reason := instances.HelperAgentReason(*spec); reason != "" {
		return false, "", reason, nil
	}
	if spec.Stopped {
		return false, "", "helper_stopped", nil
	}
	return true, id, "", nil
}

func helperAvailabilityLookupError(err error) (string, error) {
	if errors.Is(err, instances.ErrNotFound) {
		return "agent_not_found", nil
	}
	return "", err
}

func (s *Server) handleGetHelper(w http.ResponseWriter, r *http.Request) {
	if !s.helperSessionOnly(w, r) {
		return
	}
	available, _, reason, err := s.helperAvailability(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": available, "reason": reason})
}

func decodeHelperQuestion(w http.ResponseWriter, r *http.Request) (helperQuestionRequest, bool) {
	var request helperQuestionRequest
	r.Body = http.MaxBytesReader(w, r.Body, 20*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return helperQuestionRequest{}, false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, fmt.Errorf("request body must contain one JSON object"))
		return helperQuestionRequest{}, false
	}
	if err := validateHelperQuestionRequest(request); err != nil {
		writeJSON(w, http.StatusBadRequest, helperErrorResponse{Code: "invalid_question", Error: err.Error()})
		return helperQuestionRequest{}, false
	}
	return request, true
}

func validateHelperQuestionRequest(request helperQuestionRequest) error {
	if len(request.Place) == 0 || len(request.Place) > 100 {
		return fmt.Errorf("place must be between 1 and 100 characters")
	}
	for _, r := range request.Place {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '/') {
			return fmt.Errorf("place may contain only lowercase letters, digits, hyphens, and slashes")
		}
	}
	if strings.TrimSpace(request.Question) == "" || !utf8.ValidString(request.Question) || strings.ContainsRune(request.Question, 0) || len(request.Question) > 4096 {
		return fmt.Errorf("question must be valid text between 1 byte and 4 KiB")
	}
	if _, _, ok := parseHelperDocsReference(request.DocsPage); !ok {
		return fmt.Errorf("docsPage must be a built-in /docs/ page with an optional anchor")
	}
	if request.CapabilityDocs != "" {
		if _, _, ok := parseHelperDocsReference(request.CapabilityDocs); !ok {
			return fmt.Errorf("capabilityDocs must be a built-in /docs/ page with an optional anchor")
		}
	}
	if len(request.Fields) > 16 {
		return fmt.Errorf("at most 16 context fields are allowed")
	}
	total := 0
	for _, field := range request.Fields {
		label := strings.ToLower(strings.TrimSpace(field.Label))
		if label == "" || len(field.Label) > 64 || !utf8.ValidString(field.Label) {
			return fmt.Errorf("context field labels must be valid and at most 64 bytes")
		}
		for _, blocked := range []string{"password", "secret", "token", "credential", "api key", "ssh key", "private key", "environment"} {
			if strings.Contains(label, blocked) {
				return fmt.Errorf("sensitive context field labels are not allowed")
			}
		}
		if !utf8.ValidString(field.Value) || strings.ContainsRune(field.Value, 0) || len(field.Value) > 8192 {
			return fmt.Errorf("context field values must be valid and at most 8 KiB")
		}
		total += len(field.Label) + len(field.Value)
	}
	if total > 8192 {
		return fmt.Errorf("context fields may total at most 8 KiB")
	}
	if request.Continue != "" && (len(request.Continue) != 32 || strings.Trim(request.Continue, "0123456789abcdef") != "") {
		return fmt.Errorf("continue must identify one helper question")
	}
	return nil
}

func randomHelperQuestionID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func (s *Server) handleAskHelper(w http.ResponseWriter, r *http.Request) {
	if !s.helperSessionOnly(w, r) {
		return
	}
	request, ok := decodeHelperQuestion(w, r)
	if !ok {
		return
	}
	hints := []string{request.Place, request.Question}
	for _, field := range request.Fields {
		hints = append(hints, field.Label, field.Value)
	}
	capabilityDocs := ""
	var err error
	if request.CapabilityDocs != "" {
		capabilityDocs, _, err = s.helperDocsPageLimit(request.CapabilityDocs, maxHelperDocsCharacters*3/5, hints...)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, helperErrorResponse{Code: "invalid_capability_docs", Error: "capability docs must be a built-in documentation page"})
			return
		}
	}
	docs, pages, err := s.helperDocsPageLimit(request.DocsPage, maxHelperDocsCharacters-len([]rune(capabilityDocs)), hints...)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, helperErrorResponse{Code: "invalid_docs_page", Error: err.Error()})
		return
	}
	available, agentID, reason, err := s.helperAvailability(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !available {
		code := "helper_unavailable"
		status := http.StatusServiceUnavailable
		if reason == "helper_stopped" {
			code, status = "helper_stopped", http.StatusConflict
		}
		writeJSON(w, status, helperErrorResponse{Code: code, Error: "the helper is unavailable"})
		s.auditHelper(r, "helper.question.refused", "", request.Place, status)
		return
	}
	owner := actor.From(r.Context())
	s.helperMu.Lock()
	defer s.helperMu.Unlock()
	busy, err := s.hasOpenHelperQuestion(r.Context(), owner)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if busy {
		writeJSON(w, http.StatusConflict, helperErrorResponse{Code: "user_busy", Error: "you already have an open question"})
		s.auditHelper(r, "helper.question.refused", "", request.Place, http.StatusConflict)
		return
	}
	questionID := request.Continue
	var prior instances.HelperQuestion
	if questionID != "" {
		prior, err = s.ownedHelperQuestion(r.Context(), questionID, owner)
		if err != nil || prior.AgentID != agentID {
			writeJSON(w, http.StatusNotFound, helperErrorResponse{Code: "question_not_found", Error: "question not found"})
			return
		}
	}
	if request.Continue == "" {
		questionID, err = randomHelperQuestionID()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	question := instances.HelperQuestion{ID: questionID, AgentID: agentID, Owner: owner, Place: request.Place, CreatedAt: time.Now().UTC()}
	if request.Continue != "" {
		question.TaskID = prior.TaskID
		question.CreatedAt = prior.CreatedAt
	}
	if err := s.agentSettings.SaveHelperQuestion(r.Context(), question); err != nil {
		if errors.Is(err, instances.ErrHelperQuestionBusy) {
			writeJSON(w, http.StatusConflict, helperErrorResponse{Code: "user_busy", Error: "you already have an open question"})
			s.auditHelper(r, "helper.question.refused", "", request.Place, http.StatusConflict)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	if capabilityDocs != "" {
		docs = capabilityDocs + "\n\n" + docs
	}
	docs = truncateHelperRunes(docs, maxHelperDocsCharacters)
	goals := ""
	if helperPlaceHasCapabilityGoals(request.Place) {
		goals = s.helperCapabilityGoals()
	}
	prompt := buildHelperPrompt(helperPromptInput{Place: request.Place, Role: roleFromContext(r.Context()), Version: version.Version, DocsPage: request.DocsPage, Fields: request.Fields, DocsSection: docs, CapabilityGoals: goals, OtherPages: pages, Question: request.Question})
	disabled := false
	taskRequest := instances.TaskRequest{Instructions: prompt, TimeoutSeconds: helperQuestionTimeoutSeconds, Handoff: &instances.TaskHandoffRequest{Enabled: &disabled}, OpenCodeTitle: "AgentHive helper question"}
	if request.Continue != "" {
		taskRequest.ContinueTask = prior.TaskID
	}
	record, err := s.provisioner.StartTask(r.Context(), agentID, taskRequest)
	if err != nil {
		if request.Continue == "" {
			_ = s.agentSettings.DeleteHelperQuestion(r.Context(), questionID)
		} else {
			_ = s.agentSettings.CloseHelperQuestion(r.Context(), questionID)
		}
		status, code := helperTaskStartError(err)
		writeJSON(w, status, helperErrorResponse{Code: code, Error: "the helper could not start the question"})
		s.auditHelper(r, "helper.question.start", questionID, request.Place, status)
		return
	}
	question.TaskID = record.ID
	if err := s.agentSettings.SaveHelperQuestion(r.Context(), question); err != nil {
		_, _ = s.provisioner.CancelTask(r.Context(), agentID, record.ID)
		_ = s.agentSettings.CloseHelperQuestion(r.Context(), questionID)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.auditHelper(r, "helper.question.start", questionID, request.Place, http.StatusAccepted)
	queuedAhead, err := s.helperQueuedAhead(r.Context(), agentID, record)
	if err != nil {
		writeJSON(w, http.StatusAccepted, helperAcceptedQuestionResponse(questionID, record, 0, err))
		return
	}
	writeJSON(w, http.StatusAccepted, helperAcceptedQuestionResponse(questionID, record, queuedAhead, nil))
}

func helperAcceptedQuestionResponse(id string, record instances.TaskRecord, queuedAhead int, queueErr error) helperQuestionResponse {
	response := helperQuestionResponse{ID: id, Status: record.Status}
	if queueErr == nil {
		response.QueuedAhead = queuedAhead
	}
	return response
}

func (s *Server) ownedHelperQuestion(ctx context.Context, id, owner string) (instances.HelperQuestion, error) {
	questions, err := s.agentSettings.ListHelperQuestions(ctx)
	if err != nil {
		return instances.HelperQuestion{}, err
	}
	for _, question := range questions {
		if question.ID == id && question.Owner == owner {
			record, taskErr := s.provisioner.TaskRecord(ctx, question.AgentID, question.TaskID)
			if taskErr != nil || record.RequestedBy != owner {
				return instances.HelperQuestion{}, instances.ErrTaskNotFound
			}
			return question, nil
		}
	}
	return instances.HelperQuestion{}, instances.ErrTaskNotFound
}

func (s *Server) hasOpenHelperQuestion(ctx context.Context, owner string) (bool, error) {
	questions, err := s.agentSettings.ListHelperQuestions(ctx)
	if err != nil {
		return false, err
	}
	for _, question := range questions {
		if question.Owner != owner || !question.Open {
			continue
		}
		if question.TaskID == "" {
			if time.Since(question.CreatedAt) >= helperQuestionReservationTimeout {
				if err := s.agentSettings.CloseHelperQuestion(ctx, question.ID); err != nil {
					return false, err
				}
				continue
			}
			return true, nil
		}
		record, taskErr := s.provisioner.TaskRecord(ctx, question.AgentID, question.TaskID)
		if taskErr != nil {
			gone, err := s.closeMissingHelperTask(ctx, question, taskErr)
			if err != nil {
				return false, err
			}
			if gone {
				continue
			}
			return false, taskErr
		}
		if record.RequestedBy == owner && (record.Status == "Queued" || record.Status == "Running") {
			return true, nil
		}
		if err := s.agentSettings.CloseHelperQuestion(ctx, question.ID); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (s *Server) closeMissingHelperTask(ctx context.Context, question instances.HelperQuestion, taskErr error) (bool, error) {
	if !errors.Is(taskErr, instances.ErrTaskNotFound) && !errors.Is(taskErr, instances.ErrNotFound) {
		return false, nil
	}
	if err := s.agentSettings.CloseHelperQuestion(ctx, question.ID); err != nil {
		return false, err
	}
	return true, nil
}

func helperTaskStartError(err error) (int, string) {
	if errors.Is(err, instances.ErrTaskConflict) {
		if strings.Contains(strings.ToLower(err.Error()), "queue is full") {
			return http.StatusTooManyRequests, "queue_full"
		}
		return http.StatusConflict, "helper_busy"
	}
	if errors.Is(err, instances.ErrTaskInvalid) {
		return http.StatusBadRequest, "invalid_question"
	}
	return http.StatusServiceUnavailable, "helper_unavailable"
}

func (s *Server) auditHelper(r *http.Request, action, questionID, place string, status int) {
	if s.auditLogger == nil {
		return
	}
	var record AuditRecord
	record.RequestID = requestIDFromContext(r.Context())
	record.Client = r.RemoteAddr
	record.Action = action
	record.Status = status
	record.Actor.Subject = actor.From(r.Context())
	record.Actor.Role = actor.RoleFrom(r.Context())
	record.Actor.Via = identityFromContext(r.Context()).Via
	record.Target.Kind = "helper-question"
	record.Target.ID = questionID
	record.Target.Name = place
	s.auditLogger.Log(record)
}

func (s *Server) helperQuestionState(ctx context.Context, question instances.HelperQuestion) (helperQuestionResponse, bool, error) {
	record, err := s.provisioner.TaskRecord(ctx, question.AgentID, question.TaskID)
	if err != nil {
		return helperQuestionResponse{}, false, err
	}
	spec, err := s.provisioner.GetStoredSpecByID(ctx, question.AgentID)
	if err != nil {
		return helperQuestionResponse{}, false, err
	}
	output, err := s.provisioner.TaskOutput(ctx, question.AgentID, question.TaskID)
	if err != nil && !errors.Is(err, instances.ErrTaskOutputNotFound) {
		return helperQuestionResponse{}, false, err
	}
	queuedAhead, err := s.helperQueuedAhead(ctx, question.AgentID, record)
	if err != nil {
		return helperQuestionResponse{}, false, err
	}
	result := helperQuestionResponse{ID: question.ID, Status: record.Status, Answer: helperAnswer(spec.AgentType, output), QueuedAhead: queuedAhead}
	terminal := record.Status == "Succeeded" || record.Status == "Failed" || record.Status == "Cancelled"
	if terminal {
		if err := s.agentSettings.CloseHelperQuestionForTask(ctx, question.ID, question.TaskID); err != nil {
			return helperQuestionResponse{}, false, err
		}
	}
	result.ErrorCode = helperQuestionErrorCode(record)
	return result, terminal, nil
}

func (s *Server) helperQueuedAhead(ctx context.Context, agentID string, target instances.TaskRecord) (int, error) {
	if target.Status != "Queued" || target.CreatedAt == nil {
		return 0, nil
	}
	records, err := s.provisioner.TaskRecords(ctx, agentID)
	if err != nil {
		return 0, err
	}
	return helperQueuedAhead(target, records), nil
}

func helperQueuedAhead(target instances.TaskRecord, records []instances.TaskRecord) int {
	if target.Status != "Queued" || target.CreatedAt == nil {
		return 0
	}
	ahead := 0
	for _, record := range records {
		if record.ID != target.ID && record.Status == "Queued" && record.CreatedAt != nil && record.CreatedAt.Before(*target.CreatedAt) {
			ahead++
		}
	}
	return ahead
}

func helperQuestionErrorCode(record instances.TaskRecord) string {
	if record.Status == "Failed" {
		if record.Reason == "timed out" || record.TimeoutSeconds > 0 && record.StartedAt != nil && record.CompletedAt != nil && record.CompletedAt.Sub(*record.StartedAt) >= time.Duration(record.TimeoutSeconds)*time.Second {
			return "time_limit"
		}
		return "task_failed"
	}
	if record.Status == "Cancelled" {
		return "cancelled"
	}
	return ""
}

func (s *Server) handleGetHelperQuestion(w http.ResponseWriter, r *http.Request) {
	if !s.helperSessionOnly(w, r) {
		return
	}
	seconds, err := parseReadWait(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	question, err := s.ownedHelperQuestion(r.Context(), r.PathValue("id"), actor.From(r.Context()))
	if err != nil {
		writeJSON(w, http.StatusNotFound, helperErrorResponse{Code: "question_not_found", Error: "question not found"})
		return
	}
	result, terminal, err := s.helperQuestionState(r.Context(), question)
	if err != nil {
		writeJSON(w, http.StatusNotFound, helperErrorResponse{Code: "question_not_found", Error: "question not found"})
		return
	}
	deadline := time.NewTimer(time.Duration(seconds) * time.Second)
	defer deadline.Stop()
	for seconds > 0 && !terminal {
		select {
		case <-r.Context().Done():
			writeError(w, http.StatusRequestTimeout, r.Context().Err())
			return
		case <-deadline.C:
			seconds = 0
		case <-time.After(time.Second):
			result, terminal, err = s.helperQuestionState(r.Context(), question)
			if err != nil {
				writeJSON(w, http.StatusNotFound, helperErrorResponse{Code: "question_not_found", Error: "question not found"})
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, result)
	s.auditHelper(r, "helper.question.read", question.ID, question.Place, http.StatusOK)
}

func (s *Server) handleCancelHelperQuestion(w http.ResponseWriter, r *http.Request) {
	if !s.helperSessionOnly(w, r) {
		return
	}
	question, err := s.ownedHelperQuestion(r.Context(), r.PathValue("id"), actor.From(r.Context()))
	if err != nil {
		writeJSON(w, http.StatusNotFound, helperErrorResponse{Code: "question_not_found", Error: "question not found"})
		return
	}
	record, err := s.provisioner.TaskRecord(r.Context(), question.AgentID, question.TaskID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, helperErrorResponse{Code: "question_not_found", Error: "question not found"})
		return
	}
	if record.Status != "Queued" && record.Status != "Running" {
		writeJSON(w, http.StatusConflict, helperErrorResponse{Code: "question_closed", Error: "question is already closed"})
		return
	}
	if _, err := s.provisioner.CancelTask(r.Context(), question.AgentID, question.TaskID); err != nil {
		writeTaskError(w, err)
		return
	}
	s.auditHelper(r, "helper.question.cancel", question.ID, question.Place, http.StatusAccepted)
	writeJSON(w, http.StatusAccepted, helperQuestionResponse{ID: question.ID, Status: "Cancelling"})
}
