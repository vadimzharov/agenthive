// Package chatserver exposes the private JSON API used by AgentHive.
package chatserver

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

const maxBody = 256 << 10
const maxArchive = 256 << 20

type Server struct {
	Service    chatapi.Service
	Secret     string
	SecretFile string
}
type request struct {
	ID             int64                  `json:"id"`
	Question       chatapi.NewQuestion    `json:"question"`
	Filter         chatapi.Filter         `json:"filter"`
	Take           chatapi.Take           `json:"take"`
	Answer         chatapi.Answer         `json:"answer"`
	Delivery       chatapi.DeliveryResult `json:"delivery"`
	Settings       chatapi.Settings       `json:"settings"`
	AgentID        string                 `json:"agentId"`
	Name           string                 `json:"name"`
	Owner          string                 `json:"owner"`
	WaitSeconds    int                    `json:"waitSeconds"`
	LinkCode       chatapi.LinkCode       `json:"linkCode"`
	Channel        string                 `json:"channel"`
	CodeHash       string                 `json:"codeHash"`
	ExternalUserID string                 `json:"externalUserId"`
	DisplayName    string                 `json:"displayName"`
}
type response struct {
	Result   any               `json:"result,omitempty"`
	Error    string            `json:"error,omitempty"`
	Question *chatapi.Question `json:"question,omitempty"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	secret := s.Secret
	if s.SecretFile != "" {
		data, err := os.ReadFile(s.SecretFile)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		secret = string(data)
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")), []byte(secret)) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bodyLimit := int64(maxBody)
	if r.URL.Path == "/v1/import" {
		bodyLimit = maxArchive
	}
	r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
	if r.URL.Path == "/v1/export" {
		w.Header().Set("Content-Type", "application/x-ndjson")
		if err := s.Service.Export(r.Context(), w); err != nil {
			writeError(w, err)
		}
		return
	}
	if r.URL.Path == "/v1/import" {
		if err := s.Service.Import(r.Context(), r.Body); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var in request
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var out any
	var err error
	switch r.URL.Path {
	case "/v1/ask":
		out, err = s.Service.Ask(ctx, in.Question)
	case "/v1/get":
		out, err = s.Service.Get(ctx, in.ID)
	case "/v1/list":
		out, err = s.Service.List(ctx, in.Filter)
	case "/v1/count-open":
		out, err = s.Service.CountOpen(ctx, in.Owner)
	case "/v1/take":
		out, err = s.Service.Take(ctx, in.ID, in.Take)
	case "/v1/answer":
		out, err = s.Service.AnswerQuestion(ctx, in.ID, in.Answer)
	case "/v1/close":
		out, err = s.Service.Close(ctx, in.ID)
	case "/v1/redeliver":
		out, err = s.Service.Redeliver(ctx, in.ID)
	case "/v1/deliveries":
		out, err = s.Service.Deliveries(ctx, time.Duration(in.WaitSeconds)*time.Second)
	case "/v1/delivered":
		err = s.Service.Delivered(ctx, in.ID, in.Delivery)
	case "/v1/update-agent":
		err = s.Service.UpdateAgent(ctx, in.AgentID, in.Name, in.Owner)
	case "/v1/delete-agent":
		err = s.Service.DeleteAgent(ctx, in.AgentID)
	case "/v1/settings":
		if r.URL.Query().Get("write") == "true" {
			err = s.Service.PutSettings(ctx, in.Settings)
		} else {
			out, err = s.Service.GetSettings(ctx)
		}
	case "/v1/agents":
		out, err = s.Service.Agents(ctx)
	case "/v1/link-code":
		cs, ok := s.Service.(chatapi.ChannelService)
		if !ok {
			err = chatapi.ErrUnavailable
		} else {
			err = cs.PutLinkCode(ctx, in.LinkCode)
		}
	case "/v1/complete-link":
		cs, ok := s.Service.(chatapi.ChannelService)
		if !ok {
			err = chatapi.ErrUnavailable
		} else {
			var owner string
			var previous []chatapi.ChannelLink
			owner, previous, err = cs.CompleteLink(ctx, in.Channel, in.CodeHash, in.ExternalUserID, in.DisplayName, time.Now().UTC())
			out = map[string]any{"owner": owner, "previous": previous}
		}
	case "/v1/links":
		cs, ok := s.Service.(chatapi.ChannelService)
		if !ok {
			err = chatapi.ErrUnavailable
		} else {
			out, err = cs.Links(ctx, in.Owner)
		}
	case "/v1/unlink":
		cs, ok := s.Service.(chatapi.ChannelService)
		if !ok {
			err = chatapi.ErrUnavailable
		} else {
			out, err = cs.UnlinkOwner(ctx, in.Channel, in.Owner)
		}
	case "/v1/telegram-bot":
		cs, ok := s.Service.(chatapi.ChannelService)
		if !ok {
			err = chatapi.ErrUnavailable
		} else {
			out, err = cs.TelegramBotUsername(ctx)
		}
	case "/v1/telegram-status":
		cs, ok := s.Service.(chatapi.ChannelService)
		if !ok {
			err = chatapi.ErrUnavailable
		} else {
			var name, state, detail string
			name, state, detail, err = cs.TelegramStatus(ctx)
			out = map[string]string{"botUsername": name, "state": state, "error": detail}
		}

	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response{Result: out})
}
func writeError(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, chatapi.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, chatapi.ErrAlreadyAnswered):
		code = http.StatusConflict
	case errors.Is(err, chatapi.ErrClosed):
		code = http.StatusGone
	case errors.Is(err, chatapi.ErrTooManyOpen) || errors.Is(err, chatapi.ErrTooManyPerHour):
		code = http.StatusTooManyRequests
	case errors.Is(err, chatapi.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, chatapi.ErrUnavailable):
		code = http.StatusServiceUnavailable
	}
	var q *chatapi.Question
	if e, ok := err.(interface{ Question() chatapi.Question }); ok {
		x := e.Question()
		q = &x
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(response{Error: err.Error(), Question: q})
}
