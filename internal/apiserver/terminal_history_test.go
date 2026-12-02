package apiserver

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCapTerminalHistory(t *testing.T) {
	plain := []byte("recent output\n")
	got, truncated := capTerminalHistory(plain)
	if truncated || !bytes.Equal(got, plain) {
		t.Fatalf("plain = %q, truncated=%v", got, truncated)
	}

	large := append(bytes.Repeat([]byte("x"), terminalHistoryLimit+17), []byte("\nlatest\n")...)
	got, truncated = capTerminalHistory(large)
	if !truncated {
		t.Fatal("expected truncation")
	}
	if string(got) != "latest\n" {
		t.Fatalf("result = %q, expected newest complete line", got)
	}
}

func TestWriteTerminalHistoryResponse(t *testing.T) {
	t.Run("200 plain text", func(t *testing.T) {
		rr := httptest.NewRecorder()
		writeTerminalHistoryResponse(rr, []byte("pane output\n"), nil)
		if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "text/plain; charset=utf-8" || rr.Body.String() != "pane output\n" {
			t.Fatalf("response = %#v", rr)
		}
	})
	t.Run("truncated", func(t *testing.T) {
		rr := httptest.NewRecorder()
		writeTerminalHistoryResponse(rr, bytes.Repeat([]byte("x"), terminalHistoryLimit+1), nil)
		if rr.Code != http.StatusOK || rr.Header().Get("X-AgentHive-Truncated") != "true" || rr.Body.Len() != terminalHistoryLimit {
			t.Fatalf("code=%d header=%q len=%d", rr.Code, rr.Header().Get("X-AgentHive-Truncated"), rr.Body.Len())
		}
	})
	t.Run("missing tmux session", func(t *testing.T) {
		rr := httptest.NewRecorder()
		writeTerminalHistoryResponse(rr, []byte("__AGENTHIVE_NO_TMUX_SESSION__\n"), errors.New("exec failed"))
		if rr.Code != http.StatusConflict || rr.Body.String() != "terminal tmux session is not available\n" {
			t.Fatalf("code=%d body=%q", rr.Code, rr.Body.String())
		}
	})
}
