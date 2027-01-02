package egressproxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

func TestRegistryWaitTrackAndRevoke(t *testing.T) {
	r := NewRegistry()
	ip := netip.MustParseAddr("10.1.2.3")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.Identify(ctx, ip); done <- err }()
	time.Sleep(10 * time.Millisecond)
	if err := r.Replace(egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{{IP: ip, AgentID: "one", Part: egressproxyapi.PartAgent}}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	left, right := net.Pipe()
	defer right.Close()
	if _, err := r.TrackAgent(egressproxyapi.Agent{IP: ip, AgentID: "one", Part: egressproxyapi.PartAgent}, ip, left); err != nil {
		t.Fatal(err)
	}
	if err := r.Replace(egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{}}); err != nil {
		t.Fatal(err)
	}
	_ = left.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := left.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection wasn't closed after address removal")
	}
	_ = left.Close()
}

func TestUnknownWaitersDoNotBlockKnownAddresses(t *testing.T) {
	r := NewRegistry()
	known := netip.MustParseAddr("10.1.2.3")
	if err := r.Replace(egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{{IP: known, AgentID: "a", Part: egressproxyapi.PartAgent}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 128; i++ {
		go r.Identify(context.Background(), netip.MustParseAddr("10.9.9.9"))
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := r.Identify(context.Background(), known); err != nil {
		t.Fatalf("known agent refused: %v", err)
	}
}

func TestRegistryCapsUnknownWaitersPerAddress(t *testing.T) {
	r := NewRegistry()
	ip := netip.MustParseAddr("10.9.9.9")
	for i := 0; i < 8; i++ {
		r.waitingByIP[ip]++
	}
	if _, err := r.Identify(context.Background(), ip); err != ErrWaiterLimit {
		t.Fatalf("waiter limit error=%v", err)
	}
}

func TestControlRequiresBearerAndReplacesSnapshot(t *testing.T) {
	secretFile := t.TempDir() + "/secret"
	if err := os.WriteFile(secretFile, []byte("01234567890123456789012345678901\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Control{Registry: NewRegistry(), SecretFile: secretFile}
	for _, tc := range []struct {
		auth   string
		status int
	}{{"", 401}, {"Bearer wrong", 401}, {"Bearer 01234567890123456789012345678901", 204}} {
		r := httptest.NewRequest("PUT", egressproxyapi.AgentsPath, strings.NewReader(`{"agents":[],"futureField":true}`))
		r.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("status = %d, want %d", w.Code, tc.status)
		}
	}
	if !c.Registry.Ready() {
		t.Fatal("valid snapshot didn't make registry ready")
	}
}

func TestControlRejectsEmptySecretFile(t *testing.T) {
	secretFile := t.TempDir() + "/secret"
	if err := os.WriteFile(secretFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := &Control{Registry: NewRegistry(), SecretFile: secretFile}
	r := httptest.NewRequest("PUT", egressproxyapi.AgentsPath, strings.NewReader(`{"agents":[]}`))
	r.Header.Set("Authorization", "Bearer ")
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code == http.StatusNoContent {
		t.Fatal("empty secret accepted")
	}
}

func TestRegistryLimitsConnectionsPerAgentAcrossAddresses(t *testing.T) {
	r := NewRegistry()
	a := netip.MustParseAddr("10.1.0.1")
	b := netip.MustParseAddr("10.1.0.2")
	if err := r.Replace(egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{{IP: a, AgentID: "one", Part: egressproxyapi.PartAgent}, {IP: b, AgentID: "one", Part: egressproxyapi.PartBuild}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxAgentConnections; i++ {
		ip := a
		if i%2 != 0 {
			ip = b
		}
		if _, _, err := r.Reserve(context.Background(), ip); err != nil {
			t.Fatalf("reserve %d: %v", i, err)
		}
	}
	if _, _, err := r.Reserve(context.Background(), a); err != ErrTooManyConnections {
		t.Fatalf("limit error = %v", err)
	}
}
