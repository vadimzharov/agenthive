package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSurfaceSignInHTTPFlowAuthModes(t *testing.T) {
	for _, mode := range []string{"oidc", "oidc-admin", "oidc-local", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			k8s := fake.NewSimpleClientset()
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
				{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}: "AgentInstanceList",
			})
			server := newAPIKeyE2EServer(t, k8s, dyn, apikeys.NewStore(k8s, apiKeyE2ENamespace), NewAuditLogger(ioDiscard{}))
			const host = "oidc-surface.example.com"
			owner := "proxy:alice"
			var mainCookie *http.Cookie
			switch mode {
			case "oidc", "oidc-admin", "oidc-local":
				provider := newFakeOIDCProvider(t)
				auth := provider.authenticator(t, time.Hour, nil, nil, nil)
				server.SetOIDCAuth(auth)
				identity, ok := auth.identityFromClaims(provider.claims)
				if !ok {
					t.Fatal("fake OIDC identity was not accepted")
				}
				value, err := auth.mintSession(identity)
				if err != nil {
					t.Fatal(err)
				}
				mainCookie = &http.Cookie{Name: "agenthive-session", Value: value}
				owner = identity.Subject
				if mode == "oidc-admin" {
					identity.Role = "admin"
					owner = "local:another-user"
				}
				value, err = auth.mintSession(identity)
				if err != nil {
					t.Fatal(err)
				}
				mainCookie.Value = value
				if mode == "oidc-local" {
					server.SetLocalAuth(NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", nil, auth.sessionKey, server.AuditLogger()))
					server.SetOIDCAuth(auth)
				}
			case "proxy":
				server.SetProxyAuth(fixedAuthenticator{identity: Identity{Subject: owner, Role: "user", Via: "proxy"}})
				mainCookie = &http.Cookie{Name: "proxy-session", Value: "present"}
			}
			obj := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": v1alpha1.GroupVersion.String(), "kind": "AgentInstance",
				"metadata": map[string]interface{}{"name": "agent-surface", "namespace": apiKeyE2ENamespace},
				"spec":     map[string]interface{}{"id": "agent-surface", "name": "agent-surface", "owner": owner, "namespace": "hive-agent-surface", "agentType": "opencode", "capabilities": map[string]interface{}{"terminal": map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": host, "auth": "agenthive"}}}},
			}}
			if _, err := dyn.Resource(schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}).Namespace(apiKeyE2ENamespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			server.SetSurfacePublicURL("https://hive.example.com")

			entry := httptest.NewRequest(http.MethodGet, "https://"+host+"/terminal", nil)
			entry.Host = host
			entry.Header.Set("Accept", "text/html")
			entryRec := httptest.NewRecorder()
			server.SurfaceHandler().ServeHTTP(entryRec, entry)
			var state *http.Cookie
			for _, cookie := range entryRec.Result().Cookies() {
				if cookie.Name == surfaceStateCookie {
					state = cookie
				}
			}
			if state == nil {
				t.Fatal("surface listener did not set state cookie")
			}
			query := url.Values{"host": {host}, "path": {"/terminal"}, "state": {state.Value}}
			if mode == "oidc-local" {
				unauthenticated := httptest.NewRequest(http.MethodGet, "/api/surface-auth/start?"+query.Encode(), nil)
				unauthenticatedRec := httptest.NewRecorder()
				server.Handler().ServeHTTP(unauthenticatedRec, unauthenticated)
				loginURL, err := url.Parse(unauthenticatedRec.Header().Get("Location"))
				if unauthenticatedRec.Code != http.StatusFound || err != nil || loginURL.Path != "/login" {
					t.Fatalf("unauthenticated combined-mode start = %d location path %q; want local login", unauthenticatedRec.Code, loginURL.Path)
				}
			}
			start := httptest.NewRequest(http.MethodGet, "/api/surface-auth/start?"+query.Encode(), nil)
			start.AddCookie(mainCookie)
			startRec := httptest.NewRecorder()
			server.Handler().ServeHTTP(startRec, start)
			callbackURL, err := url.Parse(startRec.Header().Get("Location"))
			if startRec.Code != http.StatusFound || err != nil || callbackURL.Path != "/.agenthive/callback" {
				t.Fatalf("surface start = %d location path %q; owner=%s", startRec.Code, callbackURL.Path, owner)
			}
			callback := httptest.NewRequest(http.MethodGet, callbackURL.RequestURI(), nil)
			callback.Host = host
			callback.AddCookie(state)
			callbackRec := httptest.NewRecorder()
			server.SurfaceHandler().ServeHTTP(callbackRec, callback)
			if callbackRec.Code != http.StatusFound || callbackRec.Header().Get("Location") != "/terminal" {
				t.Fatalf("surface callback = %d location %q", callbackRec.Code, callbackRec.Header().Get("Location"))
			}
		})
	}
}
