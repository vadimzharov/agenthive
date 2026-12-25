package helmutil

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

// Helm's client factory changes the config it gets for every resource, so no
// two callers may share one.
func TestToRESTConfigReturnsACopy(t *testing.T) {
	shared := &rest.Config{Host: "https://cluster.example"}
	getter := &restClientGetter{cfg: shared, namespace: "one"}
	first, err := getter.ToRESTConfig()
	if err != nil {
		t.Fatal(err)
	}
	first.APIPath = "/apis"
	first.GroupVersion = &schema.GroupVersion{Group: "apps", Version: "v1"}
	second, err := getter.ToRESTConfig()
	if err != nil {
		t.Fatal(err)
	}
	if second.GroupVersion != nil || second.APIPath != "" || shared.GroupVersion != nil || shared.APIPath != "" {
		t.Fatalf("a caller's change leaked: second=%v %q shared=%v %q", second.GroupVersion, second.APIPath, shared.GroupVersion, shared.APIPath)
	}
	if second.Host != shared.Host {
		t.Fatalf("host = %q", second.Host)
	}
}
