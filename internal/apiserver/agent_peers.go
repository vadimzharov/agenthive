package apiserver

import (
	"errors"
	"net/http"
	"strings"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/teams"
)

type agentPeer struct {
	Role        string `json:"role"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

type agentPeersResponse struct {
	TeamName string      `json:"teamName"`
	Role     string      `json:"role"`
	Peers    []agentPeer `json:"peers"`
}

type askPeerRequest struct {
	To        string `json:"to"`
	Text      string `json:"text"`
	SessionID string `json:"sessionId,omitempty"`
	TaskID    string `json:"taskId,omitempty"`
	New       bool   `json:"new,omitempty"`
}

func (s *Server) handleAgentPeers(w http.ResponseWriter, r *http.Request) {
	spec, team, ok := s.agentTeamContext(w, r)
	if !ok {
		return
	}
	agents, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("AgentHive couldn't read the team agents. Try again."))
		return
	}
	byID := make(map[string]*instances.Instance, len(agents))
	for _, agent := range agents {
		if agent != nil {
			byID[agent.Spec.ID] = agent
		}
	}
	var ownRole string
	peers := make([]agentPeer, 0, len(team.Spec.Agents)-1)
	for _, member := range team.Spec.Agents {
		if member.AgentID == spec.ID {
			ownRole = member.Role
			continue
		}
		other := byID[member.AgentID]
		if other == nil || instances.EffectiveOwner(other.Spec.Owner) != instances.EffectiveOwner(spec.Owner) || other.Spec.ParentID != "" {
			continue
		}
		peers = append(peers, agentPeer{Role: member.Role, Name: other.Spec.Name, Type: string(other.Spec.AgentType), Status: teamAgentStatus(other.Spec.Stopped, other.Spec.Provisioning, other.Phase, other.ActiveTask != nil), Description: member.Description})
	}
	if ownRole == "" {
		writeError(w, http.StatusNotFound, errors.New("You aren't in a team. Your owner adds you on the Teams page."))
		return
	}
	writeJSON(w, http.StatusOK, agentPeersResponse{TeamName: team.Spec.Name, Role: ownRole, Peers: peers})
}

func (s *Server) handleAgentAskPeer(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		chatError(w, chatapi.ErrUnavailable)
		return
	}
	spec, team, ok := s.agentTeamContext(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, chatapi.MaxTextBytes*6+2048)
	var req askPeerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req.To = strings.TrimSpace(req.To)
	if req.To == "" || req.Text == "" || len([]byte(req.Text)) > chatapi.MaxTextBytes || (req.SessionID != "" && req.TaskID != "") {
		writeError(w, http.StatusBadRequest, chatapi.ErrInvalid)
		return
	}
	var from, to *v1alpha1.TeamAgent
	for i := range team.Spec.Agents {
		member := &team.Spec.Agents[i]
		if member.AgentID == spec.ID {
			from = member
		}
	}
	if from == nil {
		writeError(w, http.StatusNotFound, peerNotFound(req.To))
		return
	}
	agents, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("AgentHive couldn't read the team agents. Try again."))
		return
	}
	byID := make(map[string]*instances.Instance, len(agents))
	for _, agent := range agents {
		if agent != nil {
			byID[agent.Spec.ID] = agent
		}
	}
	for i := range team.Spec.Agents {
		if team.Spec.Agents[i].Role == req.To {
			to = &team.Spec.Agents[i]
			break
		}
	}
	if to == nil {
		for i := range team.Spec.Agents {
			if agent := byID[team.Spec.Agents[i].AgentID]; agent != nil && agent.Spec.Name == req.To {
				to = &team.Spec.Agents[i]
				break
			}
		}
	}
	if to == nil {
		writeError(w, http.StatusNotFound, peerNotFound(req.To))
		return
	}
	if to.AgentID == spec.ID {
		writeError(w, http.StatusBadRequest, errors.New("an agent can't ask itself"))
		return
	}
	other := byID[to.AgentID]
	if other == nil || instances.EffectiveOwner(other.Spec.Owner) != instances.EffectiveOwner(spec.Owner) || other.Spec.ParentID != "" {
		writeError(w, http.StatusNotFound, peerNotFound(req.To))
		return
	}
	status := teamAgentStatus(other.Spec.Stopped, other.Spec.Provisioning, other.Phase, other.ActiveTask != nil)
	if status == "stopped" {
		writeError(w, http.StatusConflict, errors.New(to.Role+" is stopped"))
		return
	}
	if !instances.CapabilityMapEnables(other.Spec.Capabilities, "chat") {
		writeError(w, http.StatusConflict, errors.New(to.Role+" doesn't have Chat"))
		return
	}
	if req.TaskID != "" {
		if _, err := s.provisioner.TaskRecord(r.Context(), spec.ID, req.TaskID); err != nil && !s.isActiveChatRun(r, spec.ID, req.TaskID) {
			writeError(w, http.StatusBadRequest, errors.New("taskId must be a run of this agent"))
			return
		}
	}
	result, err := s.teams.AskAgent(r.Context(), chatapi.NewAgentQuestion{
		From:  chatapi.Peer{AgentID: spec.ID, AgentName: spec.Name, Role: from.Role},
		To:    chatapi.Peer{AgentID: other.Spec.ID, AgentName: other.Spec.Name, Role: to.Role},
		Owner: spec.Owner, TeamID: teams.IDFromObjectName(team.Name), TeamName: team.Spec.Name,
		Origin: chatapi.Origin{SessionID: req.SessionID, TaskID: req.TaskID}, Text: req.Text, New: req.New,
	})
	if err != nil {
		switch {
		case errors.Is(err, chatapi.ErrTooManyWaiting):
			writeError(w, http.StatusTooManyRequests, errors.New("too many messages wait for this agent; wait until it has worked on some of them"))
			return
		case errors.Is(err, chatapi.ErrTooManyMessages):
			writeError(w, http.StatusTooManyRequests, errors.New("this agent got too many messages in the last hour; try again later"))
			return
		case errors.Is(err, chatapi.ErrConversationClosed):
			writeError(w, http.StatusConflict, errors.New("The conversation is closed."))
			return
		}
		if !writeAgentChatLimitError(w, err) {
			chatError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) agentTeamContext(w http.ResponseWriter, r *http.Request) (*instances.StoredSpec, *v1alpha1.Team, bool) {
	if s.chat == nil || !s.chatEnabled {
		chatError(w, chatapi.ErrUnavailable)
		return nil, nil, false
	}
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || id.Instance == "" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, nil, false
	}
	if s.teamLookup == nil {
		chatError(w, chatapi.ErrUnavailable)
		return nil, nil, false
	}
	spec, err := s.provisioner.GetStoredSpecByID(r.Context(), id.Instance)
	if errors.Is(err, instances.ErrNotFound) || (err == nil && (instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(id.Subject) || spec.ParentID != "")) {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, nil, false
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("AgentHive couldn't read this agent. Try again."))
		return nil, nil, false
	}
	team, err := s.teamLookup.ForAgent(r.Context(), spec.ID)
	if err != nil {
		if errors.Is(err, teams.ErrNotInTeam) {
			writeError(w, http.StatusNotFound, errors.New("You aren't in a team. Your owner adds you on the Teams page."))
		} else {
			writeError(w, http.StatusServiceUnavailable, errors.New("AgentHive couldn't read your team. Try again."))
		}
		return nil, nil, false
	}
	if team == nil {
		writeError(w, http.StatusNotFound, errors.New("You aren't in a team. Your owner adds you on the Teams page."))
		return nil, nil, false
	}
	if instances.EffectiveOwner(team.Spec.Owner) != instances.EffectiveOwner(spec.Owner) {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, nil, false
	}
	return spec, team, true
}

func peerNotFound(to string) error {
	return errors.New("There's no \"" + to + "\" in your team. Run: ah peers")
}
