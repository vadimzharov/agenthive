package agenthivetls

import (
	"crypto/x509"
	"encoding/pem"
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
	if !leaf.NotAfter.Equal(now.Add(LeafValidity)) {
		t.Fatalf("leaf expiry %s", leaf.NotAfter)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: want[0], KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		t.Fatalf("valid service name rejected: %v", err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "other.control.svc", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
		t.Fatal("CA accepted a name outside its constraints")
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
