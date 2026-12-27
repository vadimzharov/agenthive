package apiserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"golang.org/x/crypto/bcrypt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSurfaceSignInHTTPFlowAndRefusals(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}: "AgentInstanceList",
	})
	keyStore := apikeys.NewStore(k8s, apiKeyE2ENamespace)
	var auditOutput bytes.Buffer
	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&auditOutput))
	for _, agent := range []struct{ id, name, owner, host string }{
		{"agent-one-id", "agent-one", "local:alice", "one.example.com"},
		{"agent-two-id", "agent-two", "local:bob", "two.example.com"},
	} {
		capabilities := map[string]interface{}{"terminal": map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": agent.host, "auth": "agenthive"}}}
		obj := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": v1alpha1.GroupVersion.String(), "kind": "AgentInstance", "metadata": map[string]interface{}{"name": agent.id, "namespace": apiKeyE2ENamespace}, "spec": map[string]interface{}{"id": agent.id, "name": agent.name, "owner": agent.owner, "namespace": "hive-" + agent.id, "agentType": "opencode", "capabilities": capabilities}}}
		if _, err := dyn.Resource(schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}).Namespace(apiKeyE2ENamespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	key := []byte("surface-flow-test-key-must-be-32-bytes")
	local := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"alice"}, key, server.AuditLogger())
	users := apiKeyE2EUsers(t, "alice")
	bobHash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users.Data["htpasswd"] = append(users.Data["htpasswd"], []byte("\nbob:"+string(bobHash))...)
	local.parseAndStore(users)
	server.SetLocalAuth(local)
	server.SetSurfacePublicURL("https://hive.example.com")

	mainCookie := func(user string) *http.Cookie {
		hash := local.store.Load().(*userStore).users[user]
		fingerprint := fmt.Sprintf("%x", sha256.Sum256(hash))
		return &http.Cookie{Name: "agenthive-session", Value: mintSession(user, fingerprint, key)}
	}
	start := func(host string) (*httptest.ResponseRecorder, *http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, "https://"+host+"/terminal?x=1", nil)
		req.Host = host
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		server.SurfaceHandler().ServeHTTP(rec, req)
		if got := rec.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
			t.Fatalf("surface sign-in redirect CSP = %q", got)
		}
		var state *http.Cookie
		if len(rec.Result().Cookies()) > 0 {
			state = rec.Result().Cookies()[0]
			if state.SameSite != http.SameSiteLaxMode {
				t.Fatalf("surface state cookie SameSite = %v, want Lax", state.SameSite)
			}
		}
		return rec, state
	}

	denied := httptest.NewRecorder()
	deniedState, _ := signSurfaceValue(server.surfaceKey(), surfaceStateClaims{Purpose: "state", Host: "one.example.com", Value: "not-used", Expiry: time.Now().Add(time.Minute).Unix()})
	deniedQuery := url.Values{"host": {"one.example.com"}, "path": {"/"}, "state": {deniedState}}
	deniedReq := httptest.NewRequest(http.MethodGet, "https://hive.example.com/api/surface-auth/start?"+deniedQuery.Encode(), nil)
	deniedReq.Header.Set("Authorization", "Bearer api-key-must-not-authenticate")
	server.Handler().ServeHTTP(denied, deniedReq)
	if denied.Code != http.StatusFound || len(server.surfaceCodes) != 0 {
		t.Fatalf("API key start = %d, codes=%d", denied.Code, len(server.surfaceCodes))
	}

	_, stateAlice := start("one.example.com")
	if stateAlice == nil {
		t.Fatal("listener did not set state cookie")
	}
	stateClaims := surfaceStateClaims{}
	if err := verifySurfaceValue(server.surfaceKey(), stateAlice.Value, &stateClaims); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"host": {"one.example.com"}, "path": {"/a//b?x=1"}, "state": {stateAlice.Value}}
	mainReq := httptest.NewRequest(http.MethodGet, "/api/surface-auth/start?"+q.Encode(), nil)
	mainReq.AddCookie(mainCookie("alice"))
	mainRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(mainRec, mainReq)
	if mainRec.Code != http.StatusFound {
		t.Fatalf("start status = %d: %s", mainRec.Code, mainRec.Body.String())
	}
	callbackURL, err := url.Parse(mainRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	callback := httptest.NewRequest(http.MethodGet, callbackURL.RequestURI(), nil)
	callback.Host = "one.example.com"
	callback.AddCookie(stateAlice)
	callbackRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(callbackRec, callback)
	if callbackRec.Code != http.StatusFound || callbackRec.Header().Get("Location") != "/a//b?x=1" {
		t.Fatalf("callback status/location = %d %q", callbackRec.Code, callbackRec.Header().Get("Location"))
	}
	if got := callbackRec.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Fatalf("surface callback CSP = %q", got)
	}
	var surfaceCookie *http.Cookie
	for _, cookie := range callbackRec.Result().Cookies() {
		if cookie.Name == surfaceSessionCookie {
			surfaceCookie = cookie
		}
	}
	if surfaceCookie == nil {
		t.Fatal("callback did not set surface session")
	}
	if surfaceCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("surface session cookie SameSite = %v, want Lax", surfaceCookie.SameSite)
	}
	codeValue := callbackURL.Query().Get("code")
	for _, secret := range []string{stateAlice.Value, codeValue, surfaceCookie.Value} {
		if bytes.Contains(auditOutput.Bytes(), []byte(secret)) {
			t.Fatal("surface audit output contains a state, code, or cookie value")
		}
	}
	replay := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(replay, callback)
	if replay.Code != http.StatusNotFound {
		t.Fatalf("reused code status = %d", replay.Code)
	}
	if got := replay.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Fatalf("surface callback refusal CSP = %q", got)
	}

	_, aliceStateAgain := start("one.example.com")
	deniedQuery = url.Values{"host": {"one.example.com"}, "path": {"/"}, "state": {aliceStateAgain.Value}}
	deniedReq = httptest.NewRequest(http.MethodGet, "/api/surface-auth/start?"+deniedQuery.Encode(), nil)
	deniedReq.AddCookie(mainCookie("bob"))
	denied = httptest.NewRecorder()
	server.Handler().ServeHTTP(denied, deniedReq)
	if denied.Code != http.StatusNotFound || len(server.surfaceCodes) != 0 {
		t.Fatalf("foreign user's start = %d, codes=%d", denied.Code, len(server.surfaceCodes))
	}

	expiredStateValue, _ := signSurfaceValue(server.surfaceKey(), surfaceStateClaims{Purpose: "state", Host: "one.example.com", Value: "expired-state", Expiry: time.Now().Add(time.Minute).Unix()})
	expiredCode, _ := signSurfaceValue(server.surfaceKey(), surfaceCodeClaims{Purpose: "code", Host: "one.example.com", InstanceID: "agent-one-id", Part: "terminal", Subject: "local:alice", Role: "admin", Path: "/", StateHash: hashSurfaceState("expired-state"), Expiry: time.Now().Add(-time.Minute).Unix()})
	expiredCallback := httptest.NewRequest(http.MethodGet, "/.agenthive/callback?code="+url.QueryEscape(expiredCode), nil)
	expiredCallback.Host = "one.example.com"
	expiredCallback.AddCookie(&http.Cookie{Name: surfaceStateCookie, Value: expiredStateValue})
	expiredRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(expiredRec, expiredCallback)
	if expiredRec.Code != http.StatusNotFound {
		t.Fatalf("expired code status = %d", expiredRec.Code)
	}
	expiredState, _ := signSurfaceValue(server.surfaceKey(), surfaceStateClaims{Purpose: "state", Host: "one.example.com", Value: "expired-cookie-state", Expiry: time.Now().Add(-time.Minute).Unix()})
	validCode, _ := signSurfaceValue(server.surfaceKey(), surfaceCodeClaims{Purpose: "code", Host: "one.example.com", InstanceID: "agent-one-id", Part: "terminal", Subject: "local:alice", Role: "admin", Path: "/", StateHash: hashSurfaceState("expired-cookie-state"), Expiry: time.Now().Add(time.Minute).Unix()})
	server.surfaceCodes[validCode] = surfaceCodeClaims{Purpose: "code", Host: "one.example.com", InstanceID: "agent-one-id", Part: "terminal", Subject: "local:alice", Role: "admin", Path: "/", StateHash: hashSurfaceState("expired-cookie-state"), Expiry: time.Now().Add(time.Minute).Unix()}
	expiredStateReq := httptest.NewRequest(http.MethodGet, "/.agenthive/callback?code="+url.QueryEscape(validCode), nil)
	expiredStateReq.Host = "one.example.com"
	expiredStateReq.AddCookie(&http.Cookie{Name: surfaceStateCookie, Value: expiredState})
	expiredStateRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(expiredStateRec, expiredStateReq)
	if expiredStateRec.Code != http.StatusFound || expiredStateRec.Header().Get("Location") != "/" {
		t.Fatalf("expired state cookie restart = %d %q", expiredStateRec.Code, expiredStateRec.Header().Get("Location"))
	}
	for _, cookie := range expiredStateRec.Result().Cookies() {
		if cookie.Name == surfaceSessionCookie {
			t.Fatal("expired state cookie set a surface session")
		}
	}

	missingState := httptest.NewRequest(http.MethodGet, callbackURL.RequestURI(), nil)
	missingState.Host = "one.example.com"
	missingStateRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(missingStateRec, missingState)
	if missingStateRec.Code != http.StatusFound || missingStateRec.Header().Get("Location") != "/" {
		t.Fatalf("missing state cookie restart = %d %q", missingStateRec.Code, missingStateRec.Header().Get("Location"))
	}
	for _, cookie := range missingStateRec.Result().Cookies() {
		if cookie.Name == surfaceSessionCookie {
			t.Fatal("missing state cookie set a surface session")
		}
	}

	asset := httptest.NewRequest(http.MethodGet, "https://one.example.com/app.js", nil)
	asset.Host = "one.example.com"
	asset.Header.Set("Accept", "application/javascript")
	assetRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(assetRec, asset)
	if assetRec.Code != http.StatusUnauthorized {
		t.Fatalf("asset without session = %d, want 401", assetRec.Code)
	}

	wrongOrigin := httptest.NewRequest(http.MethodPost, "https://one.example.com/action", nil)
	wrongOrigin.Host = "one.example.com"
	wrongOrigin.AddCookie(surfaceCookie)
	wrongOrigin.Header.Set("Origin", "https://two.example.com")
	wrongOriginRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(wrongOriginRec, wrongOrigin)
	if wrongOriginRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong Origin status = %d", wrongOriginRec.Code)
	}
	wrongWebSocketOrigin := httptest.NewRequest(http.MethodGet, "https://one.example.com/ws", nil)
	wrongWebSocketOrigin.Host = "one.example.com"
	wrongWebSocketOrigin.AddCookie(surfaceCookie)
	wrongWebSocketOrigin.Header.Set("Connection", "Upgrade")
	wrongWebSocketOrigin.Header.Set("Upgrade", "websocket")
	wrongWebSocketOrigin.Header.Set("Origin", "https://two.example.com")
	wrongWebSocketRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(wrongWebSocketRec, wrongWebSocketOrigin)
	if wrongWebSocketRec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong WebSocket Origin status = %d", wrongWebSocketRec.Code)
	}
	wrongProtocolUpgrade := httptest.NewRequest(http.MethodGet, "https://one.example.com/upgrade", nil)
	wrongProtocolUpgrade.Host = "one.example.com"
	wrongProtocolUpgrade.AddCookie(surfaceCookie)
	wrongProtocolUpgrade.Header.Set("Connection", "Upgrade")
	wrongProtocolUpgrade.Header.Set("Upgrade", "h2c")
	wrongProtocolUpgrade.Header.Set("Origin", "https://two.example.com")
	wrongProtocolRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(wrongProtocolRec, wrongProtocolUpgrade)
	if wrongProtocolRec.Code != http.StatusUnauthorized {
		t.Fatalf("non-WebSocket upgrade Origin status = %d", wrongProtocolRec.Code)
	}

	_, stateBob := start("two.example.com")
	if stateBob == nil {
		t.Fatal("second host did not set state cookie")
	}
	bobQuery := url.Values{"host": {"two.example.com"}, "path": {"/web"}, "state": {stateBob.Value}}
	bobStartReq := httptest.NewRequest(http.MethodGet, "/api/surface-auth/start?"+bobQuery.Encode(), nil)
	bobStartReq.AddCookie(mainCookie("bob"))
	bobStartRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(bobStartRec, bobStartReq)
	if bobStartRec.Code != http.StatusFound {
		t.Fatalf("second user's start status = %d", bobStartRec.Code)
	}
	bobCallbackURL, err := url.Parse(bobStartRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	bobCallback := httptest.NewRequest(http.MethodGet, bobCallbackURL.RequestURI(), nil)
	bobCallback.Host = "two.example.com"
	bobCallback.AddCookie(stateBob)
	bobCallbackRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(bobCallbackRec, bobCallback)
	if bobCallbackRec.Code != http.StatusFound || bobCallbackRec.Header().Get("Location") != "/web" {
		t.Fatalf("second callback = %d %q", bobCallbackRec.Code, bobCallbackRec.Header().Get("Location"))
	}
	var bobSurfaceCookie *http.Cookie
	for _, cookie := range bobCallbackRec.Result().Cookies() {
		if cookie.Name == surfaceSessionCookie {
			bobSurfaceCookie = cookie
		}
	}
	if bobSurfaceCookie == nil {
		t.Fatal("second callback did not set session")
	}
	local.parseAndStore(apiKeyE2EUsers(t, "alice"))
	revokedReq := httptest.NewRequest(http.MethodGet, "https://two.example.com/", nil)
	revokedReq.Host = "two.example.com"
	revokedReq.Header.Set("Accept", "text/html")
	revokedReq.AddCookie(bobSurfaceCookie)
	revokedRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusNotFound {
		t.Fatalf("removed user session status = %d", revokedRec.Code)
	}

	foreignCallback := httptest.NewRequest(http.MethodGet, callbackURL.RequestURI(), nil)
	foreignCallback.Host = "two.example.com"
	foreignCallback.AddCookie(stateBob)
	foreignRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(foreignRec, foreignCallback)
	if foreignRec.Code != http.StatusNotFound {
		t.Fatalf("foreign code host status = %d", foreignRec.Code)
	}
	foreignStateCallback := httptest.NewRequest(http.MethodGet, callbackURL.RequestURI(), nil)
	foreignStateCallback.Host = "one.example.com"
	foreignStateCallback.AddCookie(stateBob)
	foreignStateRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(foreignStateRec, foreignStateCallback)
	if foreignStateRec.Code != http.StatusFound || foreignStateRec.Header().Get("Location") != "/" {
		t.Fatalf("replaced state cookie restart = %d %q", foreignStateRec.Code, foreignStateRec.Header().Get("Location"))
	}
	for _, cookie := range foreignStateRec.Result().Cookies() {
		if cookie.Name == surfaceSessionCookie {
			t.Fatal("replaced state cookie set a surface session")
		}
	}

	unknownReq := httptest.NewRequest(http.MethodGet, "https://unknown.example.com/api/instances", nil)
	unknownReq.Host = "unknown.example.com"
	unknownRec := httptest.NewRecorder()
	server.SurfaceHandler().ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusNotFound {
		t.Fatalf("unknown host status = %d", unknownRec.Code)
	}
	for _, event := range []string{"surface.signin.started", "surface.signin.completed", "surface.signin.refused", "surface.request.refused"} {
		if !bytes.Contains(auditOutput.Bytes(), []byte(event)) {
			t.Errorf("surface audit output lacks %s event: %s", event, auditOutput.String())
		}
	}
}
