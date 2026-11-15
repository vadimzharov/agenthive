package instances

import "testing"

func TestRouteValuesApply(t *testing.T) {
	rs := RoutingSettings{
		Type:        RouteTypeHTTPRoute,
		ParentRefs:  []GatewayParentRef{{Name: "gw", Namespace: "gw-ns"}},
		Labels:      []RouteMetadataEntry{{Key: "team", Value: "a"}},
		Annotations: []RouteMetadataEntry{{Key: "example.com/x", Value: "1"}},
	}
	values := map[string]interface{}{}
	rv := newRouteValues(rs)
	rv.apply(values, "ingress", "httpRoute", "a.example.com", true)
	rv.apply(values, "codeServerIngress", "codeServerHttpRoute", "b.example.com", true)
	rv.apply(values, "browserIngress", "browserHttpRoute", "", true)

	if values["ingress"].(map[string]interface{})["enabled"] != false {
		t.Fatalf("ingress should be disabled in HTTPRoute mode: %v", values["ingress"])
	}
	hr := values["httpRoute"].(map[string]interface{})
	if hr["enabled"] != true || hr["host"] != "a.example.com" || hr["labels"].(map[string]interface{})["team"] != "a" {
		t.Fatalf("unexpected httpRoute values: %v", hr)
	}
	// Each route must get its own annotations map (Helm coalesces chart
	// defaults into it in place).
	hr["annotations"].(map[string]interface{})["leak"] = "x"
	if _, ok := values["codeServerHttpRoute"].(map[string]interface{})["annotations"].(map[string]interface{})["leak"]; ok {
		t.Fatal("annotations map shared between routes")
	}
	for _, k := range []string{"browserIngress", "browserHttpRoute"} {
		if values[k].(map[string]interface{})["enabled"] != false {
			t.Fatalf("%s should be disabled with no host", k)
		}
	}

	ing := map[string]interface{}{}
	newRouteValues(RoutingSettings{Type: RouteTypeIngress, IngressClassName: "traefik"}).apply(ing, "ingress", "httpRoute", "a.example.com", true)
	if ing["httpRoute"].(map[string]interface{})["enabled"] != false || ing["ingress"].(map[string]interface{})["className"] != "traefik" {
		t.Fatalf("unexpected ingress-mode values: %v", ing)
	}
}

func TestNormalizeRoutingSettings(t *testing.T) {
	bad := []RoutingSettings{
		{Type: "bogus"},
		{Type: RouteTypeHTTPRoute},
		{Type: RouteTypeHTTPRoute, ParentRefs: []GatewayParentRef{{Name: " "}}},
		{Type: RouteTypeIngress, Labels: []RouteMetadataEntry{{Key: "bad key", Value: "v"}}},
		{Type: RouteTypeIngress, Labels: []RouteMetadataEntry{{Key: "k", Value: "has space"}}},
		{Type: RouteTypeIngress, Annotations: []RouteMetadataEntry{{Key: "a", Value: "1"}, {Key: "a", Value: "2"}}},
	}
	for i, rs := range bad {
		if _, err := normalizeRoutingSettings(rs); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, rs)
		}
	}
	got, err := normalizeRoutingSettings(RoutingSettings{
		Type:             RouteTypeIngress,
		ParentRefs:       []GatewayParentRef{{Name: "dropped"}},
		IngressClassName: " nginx ",
		Annotations:      []RouteMetadataEntry{{Key: "", Value: ""}, {Key: "nginx.ingress.kubernetes.io/proxy-body-size", Value: "50m"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ParentRefs != nil || got.IngressClassName != "nginx" || len(got.Annotations) != 1 {
		t.Fatalf("unexpected normalized settings: %+v", got)
	}
}
