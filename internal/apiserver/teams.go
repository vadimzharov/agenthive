package apiserver

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/teams"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type teamRequest struct {
	Name   string               `json:"name"`
	Agents []v1alpha1.TeamAgent `json:"agents"`
}

type teamAgentResponse struct {
	AgentID     string `json:"agentId"`
	AgentName   string `json:"agentName"`
	AgentType   string `json:"agentType"`
	Role        string `json:"role"`
	Description string `json:"description"`
	Status      string `json:"status"`
	HasChat     bool   `json:"hasChat"`
	NeedsUpdate bool   `json:"needsUpdate"`
}

type teamResponse struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Owner     string              `json:"owner"`
	UpdatedBy string              `json:"updatedBy"`
	UpdatedAt *metav1.Time        `json:"updatedAt"`
	Agents    []teamAgentResponse `json:"agents"`
}

type teamCandidateResponse struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	AgentType string `json:"agentType"`
	HasChat   bool   `json:"hasChat"`
	TeamID    string `json:"teamId,omitempty"`
	TeamName  string `json:"teamName,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

var teamRolePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

type teamAPIError struct {
	status int
	code   string
	err    error
}

func (e teamAPIError) Error() string { return e.err.Error() }

func (s *Server) teamsAvailable(w http.ResponseWriter) bool {
	if !s.chatEnabled || s.authMode == AuthModeNone {
		writeError(w, http.StatusServiceUnavailable, errors.New("Teams needs Chat enabled with chat.enabled: true in the Helm chart and sign-in turned on"))
		return false
	}
	if s.teamStore == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("Teams API is not configured"))
		return false
	}
	return true
}

func (s *Server) rejectInstanceKey(w http.ResponseWriter, r *http.Request) bool {
	if identityFromContext(r.Context()).APIKeyScope == "instance" {
		writeError(w, http.StatusForbidden, errors.New("agent API keys cannot use the Teams API"))
		return true
	}
	return false
}

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	if !s.teamsAvailable(w) || s.rejectInstanceKey(w, r) {
		return
	}
	teamsList, err := s.teamStore.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	identity := identityFromContext(r.Context())
	owner := identity.Subject
	filter := r.URL.Query().Get("owner")
	if filter != "" {
		if roleFromContext(r.Context()) != "admin" {
			writeError(w, 403, errors.New("owner filter requires admin"))
			return
		}
		owner = filter
	}
	out := make([]teamResponse, 0)
	for _, team := range teamsList {
		if instances.EffectiveOwner(team.Spec.Owner) == instances.EffectiveOwner(owner) {
			item, err := s.teamResponse(r, team)
			if err != nil {
				writeError(w, 500, err)
				return
			}
			out = append(out, item)
		}
	}
	if roleFromContext(r.Context()) == "admin" && filter != "" && instances.EffectiveOwner(filter) != instances.EffectiveOwner(identity.Subject) {
		s.auditTeamCrossUser(r, "list", filter)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	writeJSON(w, 200, out)
}

func (s *Server) auditTeamCrossUser(r *http.Request, action, owner string) {
	if s.auditLogger == nil {
		return
	}
	var rec AuditRecord
	rec.RequestID = requestIDFromContext(r.Context())
	rec.Action = "teams." + action
	rec.Status = http.StatusOK
	rec.Actor.Subject = identityFromContext(r.Context()).Subject
	rec.Actor.Role = roleFromContext(r.Context())
	rec.Actor.Via = identityFromContext(r.Context()).Via
	rec.Target.Kind = "team"
	rec.Target.Owner = owner
	rec.CrossUser = true
	s.auditLogger.Log(rec)
}

func (s *Server) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	if !s.teamsAvailable(w) || s.rejectInstanceKey(w, r) {
		return
	}
	team, err := s.teamStore.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		teamError(w, err)
		return
	}
	if !s.canReadTeam(r, team) {
		writeError(w, 404, errors.New("team not found"))
		return
	}
	response, err := s.teamResponse(r, *team)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if roleFromContext(r.Context()) == "admin" && instances.EffectiveOwner(team.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject) {
		s.auditTeamCrossUser(r, "read", team.Spec.Owner)
	}
	writeJSON(w, 200, response)
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	if !s.teamsAvailable(w) || s.rejectInstanceKey(w, r) {
		return
	}
	var req teamRequest
	if !decodeTeamRequest(w, r, &req) {
		return
	}
	owner := identityFromContext(r.Context()).Subject
	if owner == "" {
		owner = "none:"
	}
	createdID := ""
	err := s.teamStore.WithOwnerLock(r.Context(), owner, func() error {
		all, err := s.teamStore.List(r.Context())
		if err != nil {
			return err
		}
		if err := s.validateTeamRequest(r, owner, "", req, all); err != nil {
			return err
		}
		id, err := newTeamID()
		if err != nil {
			return err
		}
		createdID = id
		now := metav1.NewTime(time.Now().UTC())
		return s.teamStore.Put(r.Context(), &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: teams.ObjectName(id), Namespace: s.definitionNS}, Spec: v1alpha1.TeamSpec{Name: req.Name, Owner: owner, Agents: req.Agents, UpdatedBy: owner, UpdatedAt: &now}})
	})
	if err != nil {
		teamWriteError(w, err)
		return
	}
	s.syncTeamsAfterTeamChange(r)
	team, err := s.teamStore.Get(r.Context(), createdID)
	if err != nil {
		teamError(w, err)
		return
	}
	response, err := s.teamResponse(r, *team)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, http.StatusCreated, response)
}

func (s *Server) handleUpdateTeam(w http.ResponseWriter, r *http.Request) {
	if !s.teamsAvailable(w) || s.rejectInstanceKey(w, r) {
		return
	}
	var req teamRequest
	if !decodeTeamRequest(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	team, err := s.teamStore.Get(r.Context(), id)
	if err != nil {
		teamError(w, err)
		return
	}
	owner := identityFromContext(r.Context()).Subject
	if instances.EffectiveOwner(team.Spec.Owner) != instances.EffectiveOwner(owner) {
		writeError(w, 404, errors.New("team not found"))
		return
	}
	err = s.teamStore.WithOwnerLock(r.Context(), owner, func() error {
		current, err := s.teamStore.Get(r.Context(), id)
		if err != nil {
			return err
		}
		if instances.EffectiveOwner(current.Spec.Owner) != instances.EffectiveOwner(owner) {
			return teams.ErrNotFound
		}
		all, err := s.teamStore.List(r.Context())
		if err != nil {
			return err
		}
		if err := s.validateTeamRequest(r, owner, id, req, all); err != nil {
			return err
		}
		current.Spec.Name, current.Spec.Agents = req.Name, req.Agents
		current.Spec.UpdatedBy = owner
		now := metav1.NewTime(time.Now().UTC())
		current.Spec.UpdatedAt = &now
		team = current
		return s.teamStore.Update(r.Context(), current)
	})
	if err != nil {
		teamWriteError(w, err)
		return
	}
	s.syncTeamsAfterTeamChange(r)
	response, err := s.teamResponse(r, *team)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, response)
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if !s.teamsAvailable(w) || s.rejectInstanceKey(w, r) {
		return
	}
	team, err := s.teamStore.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		teamError(w, err)
		return
	}
	owner := identityFromContext(r.Context()).Subject
	if instances.EffectiveOwner(team.Spec.Owner) != instances.EffectiveOwner(owner) {
		writeError(w, 404, errors.New("team not found"))
		return
	}
	if err := s.teamStore.WithOwnerLock(r.Context(), owner, func() error { return s.teamStore.Delete(r.Context(), r.PathValue("id")) }); err != nil {
		teamWriteError(w, err)
		return
	}
	s.syncTeamsAfterTeamChange(r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) syncTeamsAfterTeamChange(r *http.Request) {
	adminCtx := actor.WithRole(actor.With(r.Context(), "team-api"), "admin")
	if err := s.syncTeams(r.Context(), adminCtx); err != nil {
		log.Printf("syncing Teams after an API change failed: %v", err)
	}
}

func (s *Server) canReadTeam(r *http.Request, team *v1alpha1.Team) bool {
	return roleFromContext(r.Context()) == "admin" || instances.EffectiveOwner(team.Spec.Owner) == instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
}

func (s *Server) validateTeamRequest(r *http.Request, owner, currentID string, req teamRequest, all []v1alpha1.Team) error {
	if strings.TrimSpace(req.Name) == "" || len([]rune(req.Name)) > 63 {
		return errors.New("team name must be between 1 and 63 characters")
	}
	for _, team := range all {
		if team.Name != teams.ObjectName(currentID) && instances.EffectiveOwner(team.Spec.Owner) == instances.EffectiveOwner(owner) && strings.EqualFold(team.Spec.Name, req.Name) {
			return teamAPIError{status: http.StatusConflict, err: fmt.Errorf("team name %q is already used", req.Name)}
		}
	}
	instancesList, err := s.provisioner.List(r.Context())
	if err != nil {
		return err
	}
	byID := make(map[string]*instances.Instance, len(instancesList))
	for _, instance := range instancesList {
		byID[instance.Spec.ID] = instance
	}
	seenAgents, seenRoles := map[string]bool{}, map[string]bool{}
	for _, agent := range req.Agents {
		role := strings.TrimSpace(agent.Role)
		if !teamRolePattern.MatchString(role) || len(role) > 40 {
			return fmt.Errorf("role %q for agent %q must use lowercase letters, numbers and hyphens", role, agent.AgentID)
		}
		if role == "owner" {
			return fmt.Errorf("role owner is reserved for agent %q", agent.AgentID)
		}
		if seenRoles[role] {
			return fmt.Errorf("role %q is used more than once", role)
		}
		seenRoles[role] = true
		if seenAgents[agent.AgentID] {
			return fmt.Errorf("agent %q appears more than once", agent.AgentID)
		}
		seenAgents[agent.AgentID] = true
		instance := byID[agent.AgentID]
		if instance == nil || instances.EffectiveOwner(instance.Spec.Owner) != instances.EffectiveOwner(owner) {
			return fmt.Errorf("agent %q was not found", agent.AgentID)
		}
		mode := instance.Spec.Mode
		if mode == "" {
			mode = "persistent"
		}
		if mode != "persistent" {
			return fmt.Errorf("agent %q must be persistent", instance.Spec.Name)
		}
		if instance.Spec.ParentID != "" {
			return fmt.Errorf("child agent %q can't be added to a team", instance.Spec.Name)
		}
		if !instanceHasChat(instance.Spec.Capabilities) {
			return teamAPIError{status: http.StatusConflict, code: "chat-required", err: fmt.Errorf("agent %q needs the Chat capability", instance.Spec.Name)}
		}
		for _, team := range all {
			if team.Name == teams.ObjectName(currentID) {
				continue
			}
			for _, member := range team.Spec.Agents {
				if member.AgentID == agent.AgentID {
					return teamAPIError{status: http.StatusConflict, err: fmt.Errorf("%s is in team %s. Remove it there first.", instance.Spec.Name, team.Spec.Name)}
				}
			}
		}
	}
	for _, agent := range req.Agents {
		for _, other := range req.Agents {
			if agent.AgentID != other.AgentID && strings.EqualFold(agent.Role, byID[other.AgentID].Spec.Name) {
				return fmt.Errorf("role %q is already the name of another agent", agent.Role)
			}
		}
	}
	return nil
}

func instanceHasChat(caps map[string]json.RawMessage) bool {
	return instances.CapabilityMapEnables(caps, "chat")
}

func (s *Server) teamResponse(r *http.Request, team v1alpha1.Team) (teamResponse, error) {
	instancesList, err := s.provisioner.List(r.Context())
	if err != nil {
		return teamResponse{}, err
	}
	byID := map[string]*instances.Instance{}
	for _, instance := range instancesList {
		byID[instance.Spec.ID] = instance
	}
	out := teamResponse{ID: teams.IDFromObjectName(team.Name), Name: team.Spec.Name, Owner: team.Spec.Owner, UpdatedBy: team.Spec.UpdatedBy, UpdatedAt: team.Spec.UpdatedAt, Agents: []teamAgentResponse{}}
	for _, member := range team.Spec.Agents {
		instance := byID[member.AgentID]
		if instance == nil {
			continue
		}
		status := "stopped"
		switch instance.Phase {
		case instances.PhaseRunning:
			status = "running"
			if instance.ActiveTask != nil {
				status = "busy"
			}
		case instances.PhaseStarting, instances.PhaseProvisioning, instances.PhaseUpdating, instances.PhaseRestoring:
			status = "starting"
		}
		needsUpdate := false
		if instance.UpdateAvailable != nil {
			for _, reason := range instance.UpdateAvailable.Reasons {
				if strings.HasPrefix(reason, "AgentHive CLI") {
					needsUpdate = true
					break
				}
			}
		}
		out.Agents = append(out.Agents, teamAgentResponse{AgentID: member.AgentID, AgentName: instance.Spec.Name, AgentType: string(instance.Spec.AgentType), Role: member.Role, Description: member.Description, Status: status, HasChat: instanceHasChat(instance.Spec.Capabilities), NeedsUpdate: needsUpdate})
	}
	return out, nil
}

func (s *Server) handleTeamCandidates(w http.ResponseWriter, r *http.Request) {
	if !s.teamsAvailable(w) || s.rejectInstanceKey(w, r) {
		return
	}
	owner := identityFromContext(r.Context()).Subject
	all, err := s.teamStore.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	memberOf := map[string]v1alpha1.Team{}
	for _, team := range all {
		if instances.EffectiveOwner(team.Spec.Owner) != instances.EffectiveOwner(owner) {
			continue
		}
		for _, member := range team.Spec.Agents {
			memberOf[member.AgentID] = team
		}
	}
	items, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	out := make([]teamCandidateResponse, 0)
	for _, item := range items {
		if instances.EffectiveOwner(item.Spec.Owner) != instances.EffectiveOwner(owner) || item.Spec.Mode != "persistent" {
			continue
		}
		candidate := teamCandidateResponse{AgentID: item.Spec.ID, AgentName: item.Spec.Name, AgentType: string(item.Spec.AgentType), HasChat: instanceHasChat(item.Spec.Capabilities)}
		if item.Spec.ParentID != "" {
			candidate.Reason = "Child agents can't be added to a team"
		}
		if team, ok := memberOf[item.Spec.ID]; ok {
			candidate.TeamID, candidate.TeamName = teams.IDFromObjectName(team.Name), team.Spec.Name
		}
		out = append(out, candidate)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].AgentName) < strings.ToLower(out[j].AgentName) })
	writeJSON(w, 200, out)
}

func decodeTeamRequest(w http.ResponseWriter, r *http.Request, req *teamRequest) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(req); err != nil {
		writeError(w, 400, err)
		return false
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Agents == nil {
		req.Agents = []v1alpha1.TeamAgent{}
	}
	if len(req.Agents) > 20 {
		writeError(w, 400, errors.New("a team can have at most 20 agents"))
		return false
	}
	for i := range req.Agents {
		req.Agents[i].Role = strings.TrimSpace(req.Agents[i].Role)
		req.Agents[i].Description = strings.TrimSpace(req.Agents[i].Description)
		if len([]rune(req.Agents[i].Description)) > 300 {
			writeError(w, 400, fmt.Errorf("description for role %q must be 300 characters or fewer", req.Agents[i].Role))
			return false
		}
	}
	return true
}

func teamError(w http.ResponseWriter, err error) {
	if errors.Is(err, teams.ErrNotFound) || apierrors.IsNotFound(err) {
		writeError(w, 404, teams.ErrNotFound)
		return
	}
	writeError(w, 500, err)
}

func teamWriteError(w http.ResponseWriter, err error) {
	var apiErr teamAPIError
	if errors.As(err, &apiErr) {
		if apiErr.code != "" {
			writeJSON(w, apiErr.status, map[string]string{"error": apiErr.Error(), "code": apiErr.code})
		} else {
			writeError(w, apiErr.status, apiErr)
		}
		return
	}
	if errors.Is(err, teams.ErrOwnerLocked) {
		writeError(w, 409, err)
		return
	}
	if apierrors.IsAlreadyExists(err) {
		writeError(w, 409, err)
		return
	}
	if errors.Is(err, teams.ErrNotFound) || apierrors.IsNotFound(err) {
		teamError(w, err)
		return
	}
	writeError(w, http.StatusBadRequest, err)
}

func newTeamID() (string, error) {
	data := make([]byte, 8)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(data)), nil
}
