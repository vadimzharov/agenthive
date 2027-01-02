package instances

import (
	"context"
	"reflect"
	"testing"
)

func TestConfigureProxyValuesUsesAppliedStateAndFillsCLIImage(t *testing.T) {
	p := &Provisioner{cfg: ProvisionerConfig{AgentHiveNamespace: "agenthive", ClusterDomain: "corp.local", AgentHiveCLIImage: AgentHiveCLIImage{Repository: "agenthive", Tag: "sha-test", PullPolicy: "IfNotPresent"}}}
	values := map[string]interface{}{}
	if err := p.configureProxyValues(context.Background(), StoredSpec{EgressProxyApplied: true}, values); err != nil {
		t.Fatal(err)
	}
	proxy := values["egressProxy"].(map[string]interface{})
	if proxy["enabled"] != true || proxy["url"] != "http://agenthive-egress-proxy.agenthive.svc.corp.local:3128" {
		t.Fatalf("proxy values = %#v", proxy)
	}
	if got := proxy["noProxy"]; !reflect.DeepEqual(got, []string{".corp.local", ".svc", "127.0.0.1", "::1", "localhost"}) {
		t.Fatalf("noProxy = %#v", got)
	}
	access := values["agenthiveAccess"].(map[string]interface{})
	if _, hasEnabled := access["enabled"]; hasEnabled || !reflect.DeepEqual(access["cliImage"], map[string]interface{}{"repository": "agenthive", "tag": "sha-test", "pullPolicy": "IfNotPresent"}) {
		t.Fatalf("agenthiveAccess values = %#v", access)
	}
	values = map[string]interface{}{}
	if err := p.configureProxyValues(context.Background(), StoredSpec{}, values); err != nil {
		t.Fatal(err)
	}
	if values["egressProxy"].(map[string]interface{})["enabled"] != false {
		t.Fatalf("unapplied preference enabled proxy in chart values: %#v", values)
	}
}
