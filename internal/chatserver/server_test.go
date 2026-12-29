package chatserver

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatstore"
)

func TestServerReadsRotatedSecretFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	srv := &Server{Service: store, SecretFile: path}
	request := func(token string) int {
		r := httptest.NewRequest("POST", "/v1/agents", strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w.Code
	}
	if got := request("old"); got != 200 {
		t.Fatalf("initial token status=%d", got)
	}
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := request("old"); got != 401 {
		t.Fatalf("old token status after rotation=%d", got)
	}
	if got := request("new"); got != 200 {
		t.Fatalf("new token status after rotation=%d", got)
	}
}

func TestChannelLinkRoutesAreBackedByStore(t *testing.T) {
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	srv := &Server{Service: store, Secret: "test"}
	post := func(path, body string) string {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code >= 300 {
			t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	post("/v1/link-code", `{"linkCode":{"channel":"telegram","hash":"sha256","owner":"owner-a","expiresAt":"2099-01-01T00:00:00Z"}}`)
	if err = store.ProcessTelegramUpdate(httptest.NewRequest("POST", "/", nil).Context(), chatstore.TelegramInbound{ExternalUserID: "123", DisplayName: "Ada", CodeAttempt: true, CodeHash: "sha256", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	body := post("/v1/links", `{"owner":"owner-a"}`)
	if !strings.Contains(body, `"externalUserId":"123"`) {
		t.Fatalf("links body=%s", body)
	}
	post("/v1/unlink", `{"channel":"telegram","owner":"owner-a"}`)
	if err = store.SetTelegramStatus(httptest.NewRequest("POST", "/", nil).Context(), "connected", "", "8charabc"); err != nil {
		t.Fatal(err)
	}
	status := post("/v1/telegram-status", `{}`)
	if !strings.Contains(status, `"tokenFingerprint":"8charabc"`) {
		t.Fatalf("Telegram status response=%s", status)
	}
	for _, path := range []string{"/v1/complete-link", "/v1/telegram-bot"} {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("removed route %s status=%d", path, w.Code)
		}
	}
}
