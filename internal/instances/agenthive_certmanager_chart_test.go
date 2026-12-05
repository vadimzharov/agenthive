package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"
)

type certificateManifest struct {
	APIVersion string                           `json:"apiVersion"`
	Kind       string                           `json:"kind"`
	Metadata   struct{ Name, Namespace string } `json:"metadata"`
	Spec       struct {
		SecretName string   `json:"secretName"`
		DNSNames   []string `json:"dnsNames"`
		PrivateKey struct {
			Algorithm      string `json:"algorithm"`
			Size           int    `json:"size"`
			RotationPolicy string `json:"rotationPolicy"`
		} `json:"privateKey"`
		IssuerRef struct{ Kind, Name, Group string } `json:"issuerRef"`
	} `json:"spec"`
}

func TestAgentHiveCertManagerCertificateGuardAndManifest(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"auth": map[string]any{"mode": "none"}, "tls": map[string]any{"internal": map[string]any{"certManager": map[string]any{"issuerRef": map[string]any{"kind": "ClusterIssuer", "name": "internal-ca"}}}}}
	rv, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "control"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Render(chart, rv); err == nil || !strings.Contains(err.Error(), "requires cert-manager.io/v1/Certificate") {
		t.Fatalf("expected CRD guard error, got %v", err)
	}
	caps := *chartutil.DefaultCapabilities
	caps.APIVersions = append(caps.APIVersions, "cert-manager.io/v1/Certificate")
	rv, err = chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "control"}, &caps)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Render(chart, rv)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range out {
		if !strings.HasSuffix(name, "/internal-tls-certificate.yaml") {
			continue
		}
		var cert certificateManifest
		if err := yaml.Unmarshal([]byte(doc), &cert); err != nil {
			t.Fatal(err)
		}
		if cert.APIVersion != "cert-manager.io/v1" || cert.Kind != "Certificate" || cert.Metadata.Name != "agenthive-internal-tls" || cert.Metadata.Namespace != "control" {
			t.Fatalf("unexpected certificate identity: %#v", cert)
		}
		if cert.Spec.SecretName != "agenthive-internal-tls-cert-manager" || cert.Spec.IssuerRef.Kind != "ClusterIssuer" || cert.Spec.IssuerRef.Name != "internal-ca" || cert.Spec.IssuerRef.Group != "cert-manager.io" {
			t.Fatalf("unexpected certificate spec: %#v", cert.Spec)
		}
		if len(cert.Spec.DNSNames) != 2 || cert.Spec.DNSNames[0] != "agenthive.control.svc" || cert.Spec.DNSNames[1] != "agenthive.control.svc.cluster.local" {
			t.Fatalf("unexpected DNS names: %#v", cert.Spec.DNSNames)
		}
		if cert.Spec.PrivateKey.Algorithm != "ECDSA" || cert.Spec.PrivateKey.Size != 256 || cert.Spec.PrivateKey.RotationPolicy != "Always" {
			t.Fatalf("unexpected private key policy: %#v", cert.Spec.PrivateKey)
		}
		return
	}
	t.Fatal("Certificate manifest was not rendered")
}

func TestAgentHiveCertManagerCAFromValidationMessages(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		caFrom map[string]any
		issuer map[string]any
		want   string
	}{
		{"issuer required", map[string]any{"configMap": "bundle", "key": "ca.crt"}, nil, "caFrom requires issuerRef"},
		{"source required", map[string]any{"key": "ca.crt"}, map[string]any{"kind": "ClusterIssuer", "name": "internal-ca"}, "caFrom requires configMap or secret"},
		{"one source only", map[string]any{"configMap": "bundle", "secret": "bundle", "key": "ca.crt"}, map[string]any{"kind": "ClusterIssuer", "name": "internal-ca"}, "caFrom must specify exactly one"},
		{"key required", map[string]any{"configMap": "bundle"}, map[string]any{"kind": "ClusterIssuer", "name": "internal-ca"}, "caFrom requires key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cm := map[string]any{}
			if tc.issuer != nil {
				cm["issuerRef"] = tc.issuer
			}
			if tc.caFrom != nil {
				cm["caFrom"] = tc.caFrom
			}
			values := map[string]any{"auth": map[string]any{"mode": "none"}, "tls": map[string]any{"internal": map[string]any{"certManager": cm}}}
			caps := *chartutil.DefaultCapabilities
			caps.APIVersions = append(caps.APIVersions, "cert-manager.io/v1/Certificate")
			rv, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "control"}, &caps)
			if err != nil {
				t.Fatal(err)
			}
			_, err = engine.Render(chart, rv)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("render error = %v; want containing %q", err, tc.want)
			}
		})
	}
}
