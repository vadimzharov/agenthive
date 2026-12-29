package telegram

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTokenFingerprintUsesEightHexCharacters(t *testing.T) {
	token := "123456:abcdefghijklmnopqrstuvwxyzABCDE"
	api, err := NewAPI(token, "http://example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(token))
	want := hex.EncodeToString(sum[:4])
	if got := api.TokenFingerprint(); got != want || len(got) != 8 {
		t.Fatalf("fingerprint=%q want=%q", got, want)
	}
}

func TestCallNeverReturnsBotToken(t *testing.T) {
	const token = "123456:secretTokenValue_abcdefghijklmnopqrstuvwxyz"
	for _, tc := range []struct {
		name   string
		server func(*testing.T) (*httptest.Server, *http.Client)
	}{
		{"connection", func(t *testing.T) (*httptest.Server, *http.Client) {
			s := httptest.NewServer(http.NotFoundHandler())
			s.Close()
			return s, &http.Client{Timeout: time.Second}
		}},
		{"timeout", func(t *testing.T) (*httptest.Server, *http.Client) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(50 * time.Millisecond) }))
			return s, &http.Client{Timeout: 5 * time.Millisecond}
		}},
		{"redirect", func(t *testing.T) (*httptest.Server, *http.Client) {
			var s *httptest.Server
			s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, s.URL+r.URL.Path, http.StatusTemporaryRedirect)
			}))
			return s, &http.Client{Timeout: time.Second}
		}},
		{"unauthorized", func(t *testing.T) (*httptest.Server, *http.Client) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"ok":false,"description":"rejected ` + token + `"}`))
			}))
			return s, &http.Client{Timeout: time.Second}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, client := tc.server(t)
			if s != nil {
				defer s.Close()
			}
			base := "http://127.0.0.1:1"
			if s != nil {
				base = s.URL
			}
			api, err := NewAPI(token, base, client)
			if err != nil {
				t.Fatal(err)
			}
			err = api.Call(context.Background(), "getMe", map[string]any{}, nil)
			if err == nil || strings.Contains(err.Error(), token) {
				t.Fatalf("error leaked token: %v", err)
			}
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	called := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer source.Close()
	api, _ := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", source.URL, source.Client())
	if err := api.Call(context.Background(), "getMe", map[string]any{}, nil); err == nil {
		t.Fatal("redirect was accepted")
	}
	if called {
		t.Fatal("redirect target received a request")
	}
}

func TestNetworkErrorIsReadable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	api, err := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = api.Call(context.Background(), "getMe", map[string]any{}, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "Telegram can't be reached: ") || strings.Contains(err.Error(), "/bot") {
		t.Fatalf("error = %v", err)
	}
}
