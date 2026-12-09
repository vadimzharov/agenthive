package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// The definition client reads from an informer cache, so a definition that
// was just created may not be readable yet. Creating one must still return
// 201 with the stored object instead of a 500 from a read-back.
func TestCreateAgentDefinitionDoesNotReadBackFromCache(t *testing.T) {
	s := newCatalogTestServer(t)
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	const name = "lagging-custom"
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithInterceptorFuncs(interceptor.Funcs{Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Name == name {
				return apierrors.NewNotFound(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, name)
			}
			return cl.Get(ctx, key, obj, opts...)
		}}).Build()
	ctx := context.Background()
	if err := agentseeds.SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	var claude v1alpha1.AgentDefinition
	if err := c.Get(ctx, client.ObjectKey{Namespace: "agenthive", Name: "claude"}, &claude); err != nil {
		t.Fatal(err)
	}
	custom := v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: claude.Spec}
	body, err := json.Marshal(custom)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agent-definitions", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"origin":"custom"`) || !strings.Contains(rec.Body.String(), `"name":"`+name+`"`) {
		t.Fatalf("create response = %s", rec.Body)
	}
}
