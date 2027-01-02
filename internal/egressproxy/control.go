package egressproxy

import (
	"bytes"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

// Control serves the authenticated AgentHive snapshot channel and probes.
type Control struct {
	Registry   *Registry
	SecretFile string
}

func (c *Control) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == egressproxyapi.LivePath && r.Method == http.MethodGet:
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == egressproxyapi.ReadyPath && r.Method == http.MethodGet:
		if c.Registry.Ready() {
			w.WriteHeader(http.StatusOK)
		} else {
			http.Error(w, "snapshot not received", http.StatusServiceUnavailable)
		}
	case r.URL.Path == egressproxyapi.AgentsPath && r.Method == http.MethodPut:
		c.putAgents(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (c *Control) putAgents(w http.ResponseWriter, r *http.Request) {
	secret, err := os.ReadFile(c.SecretFile)
	if err != nil {
		http.Error(w, "control authentication unavailable", http.StatusUnauthorized)
		return
	}
	secret = bytes.TrimSuffix(secret, []byte("\n"))
	if len(secret) < 32 {
		http.Error(w, "control authentication unavailable", http.StatusUnauthorized)
		return
	}
	provided := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(provided) < len(prefix) || provided[:len(prefix)] != prefix || subtle.ConstantTimeCompare([]byte(provided[len(prefix):]), secret) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, egressproxyapi.MaxSnapshotBytes))
	var snapshot egressproxyapi.Snapshot
	if err := decoder.Decode(&snapshot); err != nil {
		http.Error(w, "invalid agent snapshot", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid agent snapshot", http.StatusBadRequest)
		return
	}
	if err := c.Registry.Replace(snapshot); err != nil {
		http.Error(w, "invalid agent snapshot", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// TLSConfig reloads projected Secret files for each new TLS connection.
func TLSConfig(certFile, keyFile string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		pair, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, err
		}
		return &pair, nil
	}}
}
