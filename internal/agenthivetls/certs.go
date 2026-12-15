// Package agenthivetls manages AgentHive's in-cluster HTTPS certificate.
package agenthivetls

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
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	SecretName            = "agenthive-internal-tls"
	ActiveSecretName      = "agenthive-internal-tls-active"
	CertManagerSecretName = "agenthive-internal-tls-cert-manager"
	CAConfigMapName       = "agenthive-ca"
	LeafValidity          = 365 * 24 * time.Hour
	CAValidity            = 10 * 365 * 24 * time.Hour
	ReissueBefore         = 30 * 24 * time.Hour
)

// DNSNames returns the two service DNS names accepted by the certificate.
func DNSNames(service, namespace, clusterDomain string) []string {
	return []string{service + "." + namespace + ".svc", service + "." + namespace + ".svc." + clusterDomain}
}

// Generate creates a constrained CA and its server certificate in Kubernetes TLS Secret layout.
func Generate(service, namespace, clusterDomain string, now time.Time) (*corev1.Secret, error) {
	return GenerateWithCAValidity(service, namespace, clusterDomain, now, CAValidity)
}

// GenerateWithCAValidity creates a new CA and serving certificate. The leaf
// validity remains fixed so changing CA rotation policy does not alter it.
func GenerateWithCAValidity(service, namespace, clusterDomain string, now time.Time, caValidity time.Duration) (*corev1.Secret, error) {
	if caValidity <= 0 {
		return nil, fmt.Errorf("CA validity must be positive")
	}
	dns := DNSNames(service, namespace, clusterDomain)
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	caT := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "AgentHive internal CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(caValidity), KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature, BasicConstraintsValid: true, IsCA: true, PermittedDNSDomains: dns, PermittedDNSDomainsCritical: true}
	caDER, err := x509.CreateCertificate(rand.Reader, caT, caT, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	leafT := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(LeafValidity), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: dns, BasicConstraintsValid: true}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafT, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		return nil, err
	}
	caKeyDER, err := x509.MarshalECPrivateKey(caKey)
	if err != nil {
		return nil, err
	}
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: SecretName, Namespace: namespace}, Type: corev1.SecretTypeTLS, Data: map[string][]byte{
		"tls.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
		"tls.key": pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER}),
		"ca.crt":  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		"ca.key":  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: caKeyDER}),
	}}, nil
}

// CAExpiry returns the NotAfter time of the CA certificate in a TLS Secret.
func CAExpiry(sec *corev1.Secret) (time.Time, error) {
	block, _ := pem.Decode(sec.Data["ca.crt"])
	if block == nil {
		return time.Time{}, fmt.Errorf("TLS Secret has no CA certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse CA certificate: %w", err)
	}
	return cert.NotAfter, nil
}

// EnsureSecret safely creates the Secret once; concurrent starters load the winner.
func EnsureSecret(client kubernetes.Interface, namespace, service, clusterDomain string) (*corev1.Secret, error) {
	return EnsureSecretWithCAValidity(client, namespace, service, clusterDomain, CAValidity)
}

func EnsureSecretWithCAValidity(client kubernetes.Interface, namespace, service, clusterDomain string, caValidity time.Duration) (*corev1.Secret, error) {
	ctx := context.Background()
	sec, err := client.CoreV1().Secrets(namespace).Get(ctx, SecretName, metav1.GetOptions{})
	if err == nil {
		return sec, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("get TLS secret: %w", err)
	}
	sec, err = GenerateWithCAValidity(service, namespace, clusterDomain, time.Now(), caValidity)
	if err != nil {
		return nil, err
	}
	created, err := client.CoreV1().Secrets(namespace).Create(ctx, sec, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return client.CoreV1().Secrets(namespace).Get(ctx, SecretName, metav1.GetOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("create TLS secret: %w", err)
	}
	return created, nil
}

// EnsureActiveSecret seeds the listener's committed certificate without ever
// allowing an external issuer to overwrite the built-in renewal Secret.
func EnsureActiveSecret(client kubernetes.Interface, namespace string, source *corev1.Secret) (*corev1.Secret, error) {
	ctx := context.Background()
	secrets := client.CoreV1().Secrets(namespace)
	active, err := secrets.Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if err == nil {
		return active, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	active = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: ActiveSecretName, Namespace: namespace, Labels: map[string]string{ManagedByLabel: ManagedByValue}}, Type: corev1.SecretTypeTLS, Data: map[string][]byte{"tls.crt": append([]byte(nil), source.Data["tls.crt"]...), "tls.key": append([]byte(nil), source.Data["tls.key"]...)}}
	created, err := secrets.Create(ctx, active, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return secrets.Get(ctx, ActiveSecretName, metav1.GetOptions{})
	}
	return created, err
}

func copyActive(client kubernetes.Interface, namespace string, source *corev1.Secret) error {
	ctx := context.Background()
	secrets := client.CoreV1().Secrets(namespace)
	active, err := secrets.Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	active.Data = map[string][]byte{"tls.crt": append([]byte(nil), source.Data["tls.crt"]...), "tls.key": append([]byte(nil), source.Data["tls.key"]...)}
	_, err = secrets.Update(ctx, active, metav1.UpdateOptions{})
	return err
}

func LeafNeedsRenewal(sec *corev1.Secret, now time.Time) bool {
	block, _ := pem.Decode(sec.Data["tls.crt"])
	if block == nil {
		return true
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	return err != nil || !now.Before(cert.NotAfter.Add(-ReissueBefore))
}

func RenewLeaf(sec *corev1.Secret, service, namespace, clusterDomain string, now time.Time) error {
	caBlock, _ := pem.Decode(sec.Data["ca.crt"])
	keyBlock, _ := pem.Decode(sec.Data["ca.key"])
	if caBlock == nil || keyBlock == nil {
		return fmt.Errorf("TLS Secret has no reusable CA")
	}
	ca, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		return err
	}
	caKey, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	dns := DNSNames(service, namespace, clusterDomain)
	t := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(LeafValidity), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: dns, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, t, ca, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	sec.Data["tls.crt"] = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	sec.Data["tls.key"] = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return nil
}
