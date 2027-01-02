// Package egressproxyclient sends full pod snapshots to proxy control ports.
package egressproxyclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

// Send replaces one proxy pod's complete agent snapshot. TLS is verified
// against caPEM using serviceName even though the TCP connection targets podIP.
func Send(ctx context.Context, podIP netip.Addr, serviceName string, caPEM, secret []byte, snapshot egressproxyapi.Snapshot) error {
	return sendTo(ctx, net.JoinHostPort(podIP.String(), strconv.Itoa(egressproxyapi.ControlPort)), serviceName, caPEM, secret, snapshot)
}

func sendTo(ctx context.Context, dialAddress, serviceName string, caPEM, secret []byte, snapshot egressproxyapi.Snapshot) error {
	if err := snapshot.Validate(); err != nil {
		return fmt.Errorf("invalid egress proxy snapshot: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("egress proxy CA bundle is invalid")
	}
	transport := &http.Transport{
		Proxy:           nil,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: serviceName},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, network, dialAddress)
		},
	}
	defer transport.CloseIdleConnections()
	body, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, "https://"+serviceName+egressproxyapi.AgentsPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+string(secret))
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("egress proxy returned HTTP %d", response.StatusCode)
	}
	return nil
}
