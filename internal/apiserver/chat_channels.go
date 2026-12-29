package apiserver

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const linkAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func newLinkCode() (string, error) {
	var raw [10]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var out strings.Builder
	for _, b := range raw {
		out.WriteByte(linkAlphabet[b&31])
	}
	return out.String(), nil
}
func linkCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func (s *Server) handleChatChannels(w http.ResponseWriter, r *http.Request) {
	identity := identityFromContext(r.Context())
	if identity.Subject == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chat channels require a signed-in user"})
		return
	}
	service, ok := s.chat.(chatapi.ChannelService)
	if !ok || s.chat == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "chat service unavailable"})
		return
	}
	if r.Method == http.MethodGet {
		links, err := service.Links(r.Context(), identity.Subject)
		if err != nil {
			chatError(w, err)
			return
		}
		var link *chatapi.ChannelLink
		for i := range links {
			if links[i].Channel == chatapi.ChannelTelegram {
				link = &links[i]
				break
			}
		}
		username, _, _, _, _ := service.TelegramStatus(r.Context())
		configured := false
		if s.telegramSecrets != nil {
			_, err = s.telegramSecrets.CoreV1().Secrets(s.telegramNamespace).Get(r.Context(), telegramSecretName, metav1.GetOptions{})
			configured = err == nil
		}
		entry := map[string]any{"channel": "telegram", "configured": configured, "linked": link != nil, "blocked": false, "botUsername": username}
		if link != nil {
			entry["displayName"] = link.DisplayName
			entry["linkedAt"] = link.LinkedAt
			entry["blocked"] = link.Blocked
		}
		writeJSON(w, http.StatusOK, map[string]any{"channels": []any{entry}})
		return
	}
	if r.Method == http.MethodDelete {
		link, err := service.UnlinkOwner(r.Context(), chatapi.ChannelTelegram, identity.Subject)
		if err != nil {
			chatError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"unlinked": true, "displayName": link.DisplayName})
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	username, state, _, _, err := service.TelegramStatus(r.Context())
	if err != nil || state != "connected" || username == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Telegram bot is not connected"})
		return
	}
	code, err := newLinkCode()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create link code"})
		return
	}
	expires := time.Now().UTC().Add(10 * time.Minute)
	if err = service.PutLinkCode(r.Context(), chatapi.LinkCode{Channel: chatapi.ChannelTelegram, Hash: linkCodeHash(code), Owner: identity.Subject, Expires: expires}); err != nil {
		chatError(w, err)
		return
	}
	if s.telegramSecrets == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Telegram bot is not configured"})
		return
	}
	if _, err = s.telegramSecrets.CoreV1().Secrets(s.telegramNamespace).Get(r.Context(), telegramSecretName, metav1.GetOptions{}); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Telegram bot is not configured"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expiresAt": expires, "botUsername": username, "url": fmt.Sprintf("https://t.me/%s?start=%s", username, url.QueryEscape(code))})
}
