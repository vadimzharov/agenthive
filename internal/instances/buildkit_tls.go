package instances

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// buildkitTLSSecretName is the Secret in hive-<id>-build with the server
// cert, key, and CA cert for buildkitd's mTLS listener.
func buildkitTLSSecretName(release string) string { return release + "-buildkit-tls" }

// buildkitClientTLSSecretName is the Secret in hive-<id> with the client
// cert, key, and CA cert for buildctl's mTLS connection.
func buildkitClientTLSSecretName(release string) string { return release + "-buildkit-client-tls" }

// buildkitCertValidity is how long each leaf cert is valid (1 year).
const buildkitCertValidity = 365 * 24 * time.Hour

// buildkitCertReissueDays is the threshold at which certs are re-issued
// (30 days before expiry).
const buildkitCertReissueDays = 30

// generateBuildkitCerts generates a per-instance ECDSA P-256 CA, signs a
// server cert (with SANs for the buildkitd Service DNS names) and a client
// cert, then discards the CA private key. Returns PEM-encoded CA cert,
// server cert, server key, client cert, client key, and the server cert's
// NotAfter time.
func generateBuildkitCerts(release, buildNS string) (caPEM, serverCertPEM, serverKeyPEM, clientCertPEM, clientKeyPEM string, notAfter time.Time, err error) {
	caKey, caCert, err := newEcdsaCACert()
	if err != nil {
		return "", "", "", "", "", time.Time{}, fmt.Errorf("generating CA: %w", err)
	}

	// Server cert SANs: <release>-buildkitd.<build-ns>.svc,
	// <release>-buildkitd.<build-ns>.svc.cluster.local, <release>-buildkitd
	sans := []string{
		release + "-buildkitd." + buildNS + ".svc",
		release + "-buildkitd." + buildNS + ".svc.cluster.local",
		release + "-buildkitd",
	}
	serverKey, serverCert, err := signLeafCert(caCert, caKey, x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment, x509.ExtKeyUsageServerAuth, sans, nil)
	if err != nil {
		return "", "", "", "", "", time.Time{}, fmt.Errorf("signing server cert: %w", err)
	}

	// Client cert
	clientKey, clientCert, err := signLeafCert(caCert, caKey, x509.KeyUsageDigitalSignature, x509.ExtKeyUsageClientAuth, nil, nil)
	if err != nil {
		return "", "", "", "", "", time.Time{}, fmt.Errorf("signing client cert: %w", err)
	}

	caPEM = pemBlock("CERTIFICATE", caCert.Raw)
	serverCertPEM = pemBlock("CERTIFICATE", serverCert.Raw)
	serverKeyPEM = pemBlockECDSAKey("EC PRIVATE KEY", serverKey)
	clientCertPEM = pemBlock("CERTIFICATE", clientCert.Raw)
	clientKeyPEM = pemBlockECDSAKey("EC PRIVATE KEY", clientKey)

	// Discard CA key by not returning it.
	return caPEM, serverCertPEM, serverKeyPEM, clientCertPEM, clientKeyPEM, serverCert.NotAfter, nil
}

// newEcdsaCACert generates an ECDSA P-256 CA key and self-signed cert.
func newEcdsaCACert() (*ecdsa.PrivateKey, *x509.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{Organization: []string{"agenthive-buildkit-ca"}},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(buildkitCertValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, nil, err
	}
	return key, cert, nil
}

func signLeafCert(ca *x509.Certificate, caKey *ecdsa.PrivateKey, keyUsage x509.KeyUsage, extKeyUsage x509.ExtKeyUsage, dnsNames []string, ips []net.IP) (*ecdsa.PrivateKey, *x509.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(buildkitCertValidity),
		KeyUsage:              keyUsage,
		ExtKeyUsage:           []x509.ExtKeyUsage{extKeyUsage},
		DNSNames:              dnsNames,
		IPAddresses:           ips,
		BasicConstraintsValid: true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, nil, err
	}
	return key, cert, nil
}

func pemBlock(typ string, data []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: data}))
}

func pemBlockECDSAKey(typ string, key *ecdsa.PrivateKey) string {
	b, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return ""
	}
	return pemBlock(typ, b)
}

// ensureBuildkitTLS creates or re-issues the buildkit TLS Secrets.
// Returns the server cert's NotAfter time. Issues when:
//   - either Secret is missing
//   - the server cert has < buildkitCertReissueDays days left
//
// The CA private key is never stored; rotation always generates a new CA.
func (p *Provisioner) ensureBuildkitTLS(ctx context.Context, spec StoredSpec) (time.Time, error) {
	release := spec.releaseName()
	buildNS := spec.buildNamespace()
	ns := spec.Namespace

	serverSecretName := buildkitTLSSecretName(release)
	clientSecretName := buildkitClientTLSSecretName(release)

	// Check existing server cert expiry.
	var existingNotAfter time.Time
	existing, err := p.k8s.CoreV1().Secrets(buildNS).Get(ctx, serverSecretName, metav1.GetOptions{})
	if err == nil {
		if certPEM, ok := existing.Data["tls.crt"]; ok {
			if notAfter, ok := parseCertNotAfter(certPEM); ok {
				existingNotAfter = notAfter
			}
		}
	} else if !apierrors.IsNotFound(err) {
		return time.Time{}, fmt.Errorf("reading buildkit TLS secret: %w", err)
	}

	// Re-issue if missing or expiring within the re-issue window.
	reissue := existingNotAfter.IsZero() || time.Until(existingNotAfter) < buildkitCertReissueDays*24*time.Hour

	if reissue {
		caPEM, serverCertPEM, serverKeyPEM, clientCertPEM, clientKeyPEM, notAfter, err := generateBuildkitCerts(release, buildNS)
		if err != nil {
			return time.Time{}, fmt.Errorf("generating buildkit TLS certs: %w", err)
		}

		// Server secret in build namespace.
		if err := p.replaceSecret(ctx, buildNS, serverSecretName, corev1.SecretTypeOpaque, map[string]string{
			"ca.crt":  caPEM,
			"tls.crt": serverCertPEM,
			"tls.key": serverKeyPEM,
		}); err != nil {
			return time.Time{}, fmt.Errorf("writing buildkit server TLS secret: %w", err)
		}

		// Client secret in agent namespace.
		if err := p.replaceSecret(ctx, ns, clientSecretName, corev1.SecretTypeOpaque, map[string]string{
			"ca.crt":  caPEM,
			"tls.crt": clientCertPEM,
			"tls.key": clientKeyPEM,
		}); err != nil {
			return time.Time{}, fmt.Errorf("writing buildkit client TLS secret: %w", err)
		}

		return notAfter, nil
	}

	// Existing cert is still valid — return its expiry.
	return existingNotAfter, nil
}

func parseCertNotAfter(certPEM []byte) (time.Time, bool) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return time.Time{}, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, false
	}
	return cert.NotAfter, true
}
