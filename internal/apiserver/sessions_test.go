package apiserver

import (
	"net/http/httptest"
	"testing"
)

func TestValidSessionName(t *testing.T) {
	for _, name := range []string{"agent", "tab-2", "1", "a-very-long-session-123"} {
		if !validSessionName.MatchString(name) {
			t.Errorf("%q should be valid", name)
		}
	}
	for _, name := range []string{"", "Agent", "-tab", "tab_2", "tab/2", "tab-" + string(make([]byte, 32))} {
		if validSessionName.MatchString(name) {
			t.Errorf("%q should be invalid", name)
		}
	}
}

func TestTerminalSessionArgValidation(t *testing.T) {
	for _, tc := range []struct {
		query  string
		wantOK bool
	}{
		{"", true}, {"?arg=agent", true}, {"?arg=tab-2", true},
		{"?arg=bad_name", false}, {"?arg=one&arg=two", false}, {"?arg=", false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/terminal/"+tc.query, nil)
			w := httptest.NewRecorder()
			if got := validTerminalSessionArg(w, r); got != tc.wantOK {
				t.Fatalf("got valid=%v, want %v", got, tc.wantOK)
			}
			if !tc.wantOK && w.Code != 400 {
				t.Fatalf("status %d, want 400", w.Code)
			}
		})
	}
}
