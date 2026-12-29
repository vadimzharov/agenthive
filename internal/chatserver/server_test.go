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
