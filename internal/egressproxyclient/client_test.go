package egressproxyclient

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

func TestSendUsesVerifiedTLSAndContract(t *testing.T) {
	secret := []byte("test-bearer-secret")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != egressproxyapi.AgentsPath || r.Header.Get("Authorization") != "Bearer test-bearer-secret" {
			t.Errorf("unexpected control request: %s %s", r.Method, r.URL.Path)
		}
		var got egressproxyapi.Snapshot
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		if err := got.Validate(); err != nil || len(got.Agents) != 1 || got.Agents[0].AgentID != "sample" {
			t.Errorf("unexpected snapshot: %#v (%v)", got, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if _, err := x509.ParseCertificate(server.Certificate().Raw); err != nil {
		t.Fatal(err)
	}
	address, err := netip.ParseAddr("192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	dialAddress := server.Listener.Addr().String()
	if err := sendTo(context.Background(), dialAddress, "example.com", cert, secret, egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{{IP: address, AgentID: "sample", Part: egressproxyapi.PartAgent}}}); err != nil {
		t.Fatal(err)
	}
}
