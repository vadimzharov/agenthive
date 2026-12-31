package apiserver

import (
	"errors"
	"net/http"
	"strings"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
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
	id, spec, team, ok := s.agentTeamContext(w, r)
	if !ok {
		return
	}
	var ownRole string
	peers := make([]agentPeer, 0, len(team.Spec.Agents)-1)
	for _, member := range team.Spec.Agents {
		if member.AgentID == spec.ID {
			ownRole = member.Role
			continue
		}
		other, err := s.provisioner.GetStoredSpecByID(r.Context(), member.AgentID)
		if err != nil || other.Owner != spec.Owner {
			continue
		}
		status := "running"
		if other.Stopped {
			status = "stopped"
		}
		peers = append(peers, agentPeer{Role: member.Role, Name: other.Name, Type: string(other.AgentType), Status: status, Description: member.Description})
	}
	writeJSON(w, http.StatusOK, agentPeersResponse{TeamName: team.Spec.Name, Role: ownRole, Peers: peers})
	_ = id
}

func (s *Server) handleAgentAskPeer(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		chatError(w, chatapi.ErrUnavailable)
		return
	}
	_, spec, team, ok := s.agentTeamContext(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, chatapi.MaxTextBytes+2048)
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
	for i := range team.Spec.Agents {
		member := &team.Spec.Agents[i]
		other, err := s.provisioner.GetStoredSpecByID(r.Context(), member.AgentID)
		if err == nil && (member.Role == req.To || other.Name == req.To) {
			to = member
			if member.AgentID == spec.ID {
				writeError(w, http.StatusBadRequest, errors.New("an agent can't ask itself"))
				return
			}
			if other.Stopped {
				writeError(w, http.StatusConflict, errors.New(other.Name+" is stopped"))
				return
			}
			if !instances.CapabilityMapEnables(other.Capabilities, "chat") {
				writeError(w, http.StatusConflict, errors.New(other.Name+" doesn't have Chat"))
				return
			}
			break
		}
	}
	if to == nil {
		writeError(w, http.StatusNotFound, peerNotFound(req.To))
		return
	}
	other, err := s.provisioner.GetStoredSpecByID(r.Context(), to.AgentID)
	if err != nil {
		writeError(w, http.StatusNotFound, peerNotFound(req.To))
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
		To:    chatapi.Peer{AgentID: other.ID, AgentName: other.Name, Role: to.Role},
		Owner: spec.Owner, TeamID: string(team.UID), TeamName: team.Spec.Name,
		Origin: chatapi.Origin{SessionID: req.SessionID, TaskID: req.TaskID}, Text: req.Text, New: req.New,
	})
	if err != nil {
		if !writeAgentChatLimitError(w, err) {
			chatError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) agentTeamContext(w http.ResponseWriter, r *http.Request) (Identity, *instances.StoredSpec, *v1alpha1.Team, bool) {
	if s.chat == nil || !s.chatEnabled {
		chatError(w, chatapi.ErrUnavailable)
		return Identity{}, nil, nil, false
	}
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || id.Instance == "" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return Identity{}, nil, nil, false
	}
	if s.teamLookup == nil {
		chatError(w, chatapi.ErrUnavailable)
		return Identity{}, nil, nil, false
	}
	spec, err := s.provisioner.GetStoredSpecByID(r.Context(), id.Instance)
	if err != nil || spec.Owner != id.Subject || spec.ParentID != "" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return Identity{}, nil, nil, false
	}
	team, err := s.teamLookup.ForAgent(r.Context(), spec.ID)
	if err != nil || team == nil || team.Spec.Owner != spec.Owner {
		writeError(w, http.StatusNotFound, peerNotFound(""))
		return Identity{}, nil, nil, false
	}
	return id, spec, team, true
}

func peerNotFound(to string) error {
	return errors.New("There's no \"" + to + "\" in your team. Run: ah peers")
}
