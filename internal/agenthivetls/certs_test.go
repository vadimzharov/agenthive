package agenthivetls

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"math/big"
	"testing"
	"time"
)

func TestGenerateUsesConstrainedCAAndExpectedSANs(t *testing.T) {
	now := time.Now()
	sec, err := Generate("agenthive", "control", "cluster.example", now)
	if err != nil {
		t.Fatal(err)
	}
	caBlock, _ := pem.Decode(sec.Data["ca.crt"])
	leafBlock, _ := pem.Decode(sec.Data["tls.crt"])
	ca, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(ca.PermittedDNSDomains) != 2 || !ca.PermittedDNSDomainsCritical {
		t.Fatalf("unexpected CA constraints: %#v", ca.PermittedDNSDomains)
	}
	want := DNSNames("agenthive", "control", "cluster.example")
	for i := range want {
		if leaf.DNSNames[i] != want[i] {
			t.Fatalf("DNSNames = %#v, want %#v", leaf.DNSNames, want)
		}
	}
	if leaf.NotAfter.Sub(now.Add(LeafValidity)) > time.Second || leaf.NotAfter.Sub(now.Add(LeafValidity)) < -time.Second {
		t.Fatalf("leaf expiry %s", leaf.NotAfter)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: want[0], KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		t.Fatalf("valid service name rejected: %v", err)
	}
	keyBlock, _ := pem.Decode(sec.Data["ca.key"])
	caKey, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	serial := big.NewInt(99)
	outside := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "outside.invalid"}, DNSNames: []string{"outside.invalid"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, outside, ca, leaf.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	outsideLeaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := outsideLeaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "outside.invalid", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
		t.Fatal("CA signed certificate outside its name constraints verified")
	}
}

func TestRenewLeafRetainsCA(t *testing.T) {
	now := time.Now()
	sec, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	ca := string(sec.Data["ca.crt"])
	old := string(sec.Data["tls.crt"])
	if err := RenewLeaf(sec, "agenthive", "control", "cluster.local", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if string(sec.Data["ca.crt"]) != ca {
		t.Fatal("CA changed during leaf renewal")
	}
	if string(sec.Data["tls.crt"]) == old {
		t.Fatal("leaf was not renewed")
	}
}

func TestEnsureSecretLoadsConcurrentCreatorWinner(t *testing.T) {
	cs := fake.NewSimpleClientset()
	winner, err := Generate("agenthive", "control", "cluster.local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cs.PrependReactor("create", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if err := cs.Tracker().Create(corev1.SchemeGroupVersion.WithResource("secrets"), winner, "control"); err != nil {
			t.Fatal(err)
		}
		return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "secrets"}, SecretName)
	})
	got, err := EnsureSecret(cs, "control", "agenthive", "cluster.local")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Data["ca.crt"]) != string(winner.Data["ca.crt"]) {
		t.Fatal("did not reload the concurrently created Secret")
	}
}
