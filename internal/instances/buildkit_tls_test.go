package instances

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestGenerateBuildkitCerts(t *testing.T) {
	caPEM, serverCertPEM, _, clientCertPEM, _, notAfter, err := generateBuildkitCerts("test-release", "hive-xxxx-build")
	if err != nil {
		t.Fatalf("generateBuildkitCerts: %v", err)
	}

	// Validity ~1 year.
	if notAfter.Before(time.Now().Add(360*24*time.Hour)) || notAfter.After(time.Now().Add(370*24*time.Hour)) {
		t.Errorf("notAfter = %v, want ~1 year from now", notAfter)
	}

	// Parse CA cert.
	caBlock, _ := pem.Decode([]byte(caPEM))
	if caBlock == nil || caBlock.Type != "CERTIFICATE" {
		t.Fatal("invalid CA PEM")
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	if !caCert.IsCA {
		t.Error("CA cert is not marked as CA")
	}

	// Parse server cert.
	serverBlock, _ := pem.Decode([]byte(serverCertPEM))
	if serverBlock == nil {
		t.Fatal("invalid server cert PEM")
	}
	serverCert, err := x509.ParseCertificate(serverBlock.Bytes)
	if err != nil {
		t.Fatalf("parse server cert: %v", err)
	}

	// Verify server cert chain: server cert signed by CA.
	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	_, err = serverCert.Verify(x509.VerifyOptions{Roots: roots})
	if err != nil {
		t.Fatalf("server cert verify: %v", err)
	}

	// Check server SANs.
	wantSANs := []string{
		"test-release-buildkitd.hive-xxxx-build.svc",
		"test-release-buildkitd.hive-xxxx-build.svc.cluster.local",
		"test-release-buildkitd",
	}
	for _, want := range wantSANs {
		found := false
		for _, dns := range serverCert.DNSNames {
			if dns == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("server cert missing SAN %q", want)
		}
	}

	// Check server cert ExtKeyUsage.
	if serverCert.ExtKeyUsage == nil || len(serverCert.ExtKeyUsage) != 1 || serverCert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("server cert ExtKeyUsage = %v, want [ServerAuth]", serverCert.ExtKeyUsage)
	}

	// Parse client cert and verify chain.
	clientBlock, _ := pem.Decode([]byte(clientCertPEM))
	if clientBlock == nil {
		t.Fatal("invalid client cert PEM")
	}
	clientCert, err := x509.ParseCertificate(clientBlock.Bytes)
	if err != nil {
		t.Fatalf("parse client cert: %v", err)
	}

	// Verify client cert was signed by the same CA (check signature).
	err = clientCert.CheckSignatureFrom(caCert)
	if err != nil {
		t.Fatalf("client cert not signed by CA: %v", err)
	}

	// Check client cert ExtKeyUsage.
	if clientCert.ExtKeyUsage == nil || len(clientCert.ExtKeyUsage) != 1 || clientCert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Errorf("client cert ExtKeyUsage = %v, want [ClientAuth]", clientCert.ExtKeyUsage)
	}

	// CA PEM must not contain a private key.
	caBlock2, _ := pem.Decode([]byte(caPEM))
	if caBlock2 == nil || caBlock2.Type != "CERTIFICATE" {
		t.Error("CA PEM is not a certificate")
	}
}

func TestNoCAKeyInSecrets(t *testing.T) {
	caPEM, serverCertPEM, _, clientCertPEM, _, _, err := generateBuildkitCerts("r", "hive-xxxx-build")
	if err != nil {
		t.Fatalf("generateBuildkitCerts: %v", err)
	}

	// Verify that ca.crt, server tls.crt, and client tls.crt are all
	// CERTIFICATE blocks (not EC PRIVATE KEY).
	for name, pemStr := range map[string]string{
		"ca.crt":         caPEM,
		"server tls.crt": serverCertPEM,
		"client tls.crt": clientCertPEM,
	} {
		block, _ := pem.Decode([]byte(pemStr))
		if block == nil || block.Type != "CERTIFICATE" {
			t.Errorf("%s is not a CERTIFICATE block: type=%v", name, block)
		}
	}
}

func TestEnsureBuildkitTLSReissueThresholds(t *testing.T) {
	ctx := context.Background()

	spec := StoredSpec{Name: "test", ID: "xxxx", Namespace: "hive-xxxx"}
	buildNS := spec.buildNamespace()
	serverSecretName := buildkitTLSSecretName(spec.releaseName())

	// --- Fresh: no existing secret → issues ---
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client}
	notAfter, err := p.ensureBuildkitTLS(ctx, spec)
	if err != nil {
		t.Fatalf("first ensureBuildkitTLS: %v", err)
	}
	if notAfter.IsZero() {
		t.Fatal("notAfter is zero")
	}

	// --- Same call again: cert is fresh → should NOT re-issue ---
	sameNotAfter, err := p.ensureBuildkitTLS(ctx, spec)
	if err != nil {
		t.Fatalf("second ensureBuildkitTLS: %v", err)
	}
	if !sameNotAfter.Equal(notAfter) {
		t.Errorf("fresh cert was re-issued: notAfter changed from %v to %v", notAfter, sameNotAfter)
	}

	// --- 20 days left → should re-issue ---
	// Create a new CA + server cert that expires in 20 days.
	caKey, caCert, _ := newEcdsaCACert()
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	expiringNotAfter := time.Now().Add(20 * 24 * time.Hour)
	template := &x509.Certificate{
		SerialNumber:          serial,
		NotBefore:             time.Now(),
		NotAfter:              expiringNotAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"hive-xxxx-buildkitd.hive-xxxx-build.svc"},
		BasicConstraintsValid: true,
		Subject:               pkix.Name{Organization: []string{"test"}},
	}
	leafDER, _ := x509.CreateCertificate(rand.Reader, template, caCert, &leafKey.PublicKey, caKey)
	expiringCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}))

	// Create a new Provisioner with a fresh client that only has the expiring cert.
	client2 := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: serverSecretName, Namespace: buildNS},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{"tls.crt": []byte(expiringCertPEM)},
	})
	p2 := &Provisioner{k8s: client2}

	newNotAfter, err := p2.ensureBuildkitTLS(ctx, spec)
	if err != nil {
		t.Fatalf("expiring ensureBuildkitTLS: %v", err)
	}
	// New cert should be ~1 year from now (re-issued, not the expiring 20-day cert).
	if newNotAfter.Before(time.Now().Add(360 * 24 * time.Hour)) {
		t.Errorf("expiring cert was NOT re-issued: notAfter = %v, want ~1 year", newNotAfter)
	}
}

// TestBuildkitCertExpiryReason verifies the "buildkit certificate expires
// soon" reason is added when the stored BuildkitCertExpires is < 30 days away.
func TestBuildkitCertExpiryReason(t *testing.T) {
	// 20 days from now — should trigger.
	expiring := metav1.NewTime(time.Now().Add(20 * 24 * time.Hour))
	// Build a spec with buildkit enabled, compute matching hashes.
	spec := StoredSpec{BuildkitEnabled: true}
	inputs := renderInputs{}
	currentHashes := HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)
	spec.BuildkitCertExpiresCR = &expiring
	spec.RenderedWithCR = &v1alpha1.RenderedWithStatus{
		ChartHash:     "abc",
		HarnessHashes: currentHashes,
	}
	ua := computeUpdateAvailable(spec, inputs, nil, "abc")
	if ua == nil {
		t.Fatal("expected update available")
	}
	found := false
	for _, r := range ua.Reasons {
		if r == "buildkit certificate expires soon" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("missing 'buildkit certificate expires soon' in reasons: %v", ua.Reasons)
	}

	// 60 days from now — should NOT trigger.
	fresh := metav1.NewTime(time.Now().Add(60 * 24 * time.Hour))
	spec.BuildkitCertExpiresCR = &fresh
	ua = computeUpdateAvailable(spec, inputs, nil, "abc")
	if ua != nil {
		t.Errorf("unexpected update available for fresh cert: %v", ua.Reasons)
	}

	// Buildkit disabled — should NOT trigger even with expiring cert.
	// Recalculate hashes without buildkit.
	spec2 := StoredSpec{BuildkitEnabled: false}
	hashes2 := HarnessHashesFromSpec(spec2, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)
	spec2.BuildkitCertExpiresCR = &expiring
	spec2.RenderedWithCR = &v1alpha1.RenderedWithStatus{
		ChartHash:     "abc",
		HarnessHashes: hashes2,
	}
	ua = computeUpdateAvailable(spec2, inputs, nil, "abc")
	if ua != nil {
		t.Errorf("unexpected update available when buildkit disabled: %v", ua.Reasons)
	}
}
