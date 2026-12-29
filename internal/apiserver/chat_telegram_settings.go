package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const telegramSecretName = "agenthive-chat-telegram"

var telegramTokenPattern = regexp.MustCompile(`^[0-9]{5,}:[A-Za-z0-9_-]{20,}$`)

func telegramTokenFingerprint(token []byte) string {
	sum := sha256.Sum256(token)
	return hex.EncodeToString(sum[:4])
}

// handleTelegramSettings stores the bot token only in a Kubernetes Secret.
func (s *Server) handleTelegramSettings(w http.ResponseWriter, r *http.Request) {
	if s.telegramSecrets == nil || s.telegramNamespace == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Telegram settings are unavailable"})
		return
	}
	secrets := s.telegramSecrets.CoreV1().Secrets(s.telegramNamespace)
	switch r.Method {
	case http.MethodGet:
		secret, err := secrets.Get(r.Context(), telegramSecretName, metav1.GetOptions{})
		configured := err == nil
		if err != nil && !apierrors.IsNotFound(err) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Telegram settings are unavailable"})
			return
		}
		state, detail, username := "off", "", ""
		if configured {
			state = "starting"
			desiredFingerprint := telegramTokenFingerprint(secret.Data["token"])
			if channels, ok := s.chat.(interface {
				TelegramStatus(context.Context) (string, string, string, string, error)
			}); ok {
				var status, activeFingerprint string
				username, status, detail, activeFingerprint, err = channels.TelegramStatus(r.Context())
				if err == nil && activeFingerprint == desiredFingerprint && activeFingerprint != "" && status != "" && status != "off" {
					state = status
				} else {
					username, detail = "", ""
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"configured": configured, "botUsername": username, "state": state, "error": detail})
	case http.MethodPut:
		var in struct {
			Token string `json:"token"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || !telegramTokenPattern.MatchString(in.Token) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Telegram bot token"})
			return
		}
		obj := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: telegramSecretName, Namespace: s.telegramNamespace}, Type: corev1.SecretTypeOpaque, Data: map[string][]byte{"token": []byte(in.Token)}}
		current, err := secrets.Get(r.Context(), telegramSecretName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = secrets.Create(r.Context(), obj, metav1.CreateOptions{})
		} else if err == nil {
			current.Data = obj.Data
			_, err = secrets.Update(r.Context(), current, metav1.UpdateOptions{})
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save Telegram token"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"configured": true, "botUsername": "", "state": "starting", "error": ""})
	case http.MethodDelete:
		err := secrets.Delete(r.Context(), telegramSecretName, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not remove Telegram token"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "botUsername": "", "state": "off", "error": ""})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
