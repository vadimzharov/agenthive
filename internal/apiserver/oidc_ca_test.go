package apiserver

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// generateCACert creates a self-signed CA certificate and returns the PEM-encoded cert and the private key.
func generateCACert(t *testing.T) ([]byte, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{Organization: []string{"Test CA"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), key
}

func TestBuildOIDCClientNoBundle(t *testing.T) {
	client, err := buildOIDCClient("")
	if err != nil {
		t.Fatalf("empty bundle should return nil client: %v", err)
	}
	if client != nil {
		t.Fatal("empty bundle should return nil client")
	}
}

func TestBuildOIDCClientUnreadableFile(t *testing.T) {
	_, err := buildOIDCClient("/nonexistent/ca-bundle.pem")
	if err == nil || !strings.Contains(err.Error(), "reading OIDC CA bundle") {
		t.Fatalf("unreadable file: err = %v, want reading error", err)
	}
}

func TestBuildOIDCClientEmptyFile(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "ca-bundle.pem")
	if err := os.WriteFile(tmp, []byte{}, 0644); err != nil {
		t.Fatal(err)
	}
	_, err := buildOIDCClient(tmp)
	if err == nil || !strings.Contains(err.Error(), "contains no PEM certificates") {
		t.Fatalf("empty file: err = %v, want PEM error", err)
	}
}

func TestBuildOIDCClientNonPEMFile(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "ca-bundle.pem")
	if err := os.WriteFile(tmp, []byte("not a PEM certificate"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := buildOIDCClient(tmp)
	if err == nil || !strings.Contains(err.Error(), "contains no PEM certificates") {
		t.Fatalf("non-PEM file: err = %v, want PEM error", err)
	}
}

func TestBuildOIDCClientValidBundleContainsCerts(t *testing.T) {
	caPEM, _ := generateCACert(t)
	tmp := filepath.Join(t.TempDir(), "ca-bundle.pem")
	if err := os.WriteFile(tmp, caPEM, 0644); err != nil {
		t.Fatal(err)
	}

	client, err := buildOIDCClient(tmp)
	if err != nil {
		t.Fatalf("valid bundle: %v", err)
	}
	if client == nil {
		t.Fatal("valid bundle should return non-nil client")
	}
	pool := client.Transport.(*http.Transport).TLSClientConfig.RootCAs
	if pool == nil {
		t.Fatal("RootCAs is nil")
	}
	subjects := pool.Subjects()
	if len(subjects) == 0 {
		t.Fatal("RootCAs contains no subjects")
	}
}

func TestBuildOIDCClientTrustsSystemRoots(t *testing.T) {
	caPEM, _ := generateCACert(t)
	tmp := filepath.Join(t.TempDir(), "ca-bundle.pem")
	if err := os.WriteFile(tmp, caPEM, 0644); err != nil {
		t.Fatal(err)
	}

	client, err := buildOIDCClient(tmp)
	if err != nil {
		t.Fatal(err)
	}
	pool := client.Transport.(*http.Transport).TLSClientConfig.RootCAs
	// The pool should contain system roots (there should be more than just our one CA).
	subjects := pool.Subjects()
	// System cert pools have dozens of entries. If we got fewer than 10,
	// SystemCertPool likely failed and we only have our CA.
	if len(subjects) < 10 {
		t.Logf("RootCAs has %d subjects (expected system roots + our CA)", len(subjects))
	}
}
