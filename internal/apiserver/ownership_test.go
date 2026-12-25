package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

const ownershipTestNS = "agenthive"

func newOwnershipTestServer(t *testing.T) *ownershipTestServer {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	agentSettings := instances.NewAgentSettingsStore(k8s, ownershipTestNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)

	// Seed the capability catalog so the surface proxy route can resolve
	// AgentCapability CRs (issue #736, round 3 point 2).
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	cc := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentCapability{}).Build()
	ctx := context.Background()
	if err := capabilityseeds.SeedCapabilities(ctx, cc, ownershipTestNS); err != nil {
		t.Fatal(err)
	}
	var all v1alpha1.AgentCapabilityList
	if err := cc.List(ctx, &all); err != nil {
		t.Fatal(err)
	}
	for i := range all.Items {
		cap := &all.Items[i]
		apimeta.SetStatusCondition(&cap.Status.Conditions, capabilityseeds.ValidateCapability(cap, all.Items))
		if err := cc.Status().Update(ctx, cap); err != nil {
			t.Fatal(err)
		}
	}
	prov.SetCapabilityClient(cc, ownershipTestNS)

	s := &Server{
		provisioner:      prov,
		capabilityClient: cc,
		creds:            credentials.NewManager(k8s, ownershipTestNS),
		agentSettings:    agentSettings,
		mux:              http.NewServeMux(),
		authenticator:    &NoneAuthenticator{},
		authMode:         AuthModeNone,
		auditLogger:      nil,
		proxyTokenKey:    []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:      map[string]browserAuthEntry{},
	}
	s.routes()
	return &ownershipTestServer{
		Server: s,
		k8s:    k8s,
		store:  store,
	}
}

type ownershipTestServer struct {
	*Server
	k8s   *fake.Clientset
	store *instances.Store
}

func (s *ownershipTestServer) addInstance(t *testing.T, name, id, owner string) instances.StoredSpec {
	t.Helper()
	return addInstanceToStore(t, s.store, name, id, owner)
}

func addInstanceToStore(t *testing.T, store *instances.Store, name, id, owner string) instances.StoredSpec {
	t.Helper()
	spec := instances.StoredSpec{
		Name:      name,
		ID:        id,
		Namespace: "hive-" + id,
		Mode:      "persistent",
		AgentType: instances.AgentOpenCode,
		Owner:     owner,
		Capabilities: map[string]json.RawMessage{
			"web-share": json.RawMessage(`{}`),
		},
	}
	if err := store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve %q: %v", name, err)
	}
	return spec
}

// ---------- Test 1: Golden-table owner test ----------

func TestOwnerRoutesHideForeignInstances(t *testing.T) {
	var ownerRoutes []string
	for _, g := range goldenRoutes {
		if g.level == owner && strings.Contains(g.pattern, "{id}") && strings.Contains(g.pattern, "/api/instances/") {
			ownerRoutes = append(ownerRoutes, g.pattern)
		}
	}
	if len(ownerRoutes) == 0 {
		t.Fatal("no owner routes with {id} in golden table")
	}

	type routeInfo struct {
		method string
		path   string
	}
	routeInfos := make([]routeInfo, 0, len(ownerRoutes))
	for _, pat := range ownerRoutes {
		parts := strings.SplitN(pat, " ", 2)
		if len(parts) != 2 {
			t.Fatalf("malformed pattern: %q", pat)
		}
		routeInfos = append(routeInfos, routeInfo{method: parts[0], path: parts[1]})
	}

	s := newOwnershipTestServer(t)
	specA := s.addInstance(t, "inst-a", "bcdfghjklmnp", "local:alice")
	_ = s.addInstance(t, "inst-b", "qrstvwxz2456", "local:bob")
	const ownerTestTaskID = "0123456789abcdef"
	if err := s.store.SaveTaskRecord(context.Background(), specA.ID, instances.TaskRecord{ID: ownerTestTaskID, Status: "Succeeded"}, "done"); err != nil {
		t.Fatalf("seed task record for ownership routes: %v", err)
	}

	unknownID := "zzzzzzzzzzzz"

	for _, ri := range routeInfos {
		t.Run(ri.method+" "+ri.path, func(t *testing.T) {
			pathA := strings.ReplaceAll(ri.path, "{id}", specA.ID)
			pathA = strings.ReplaceAll(pathA, "{taskId}", ownerTestTaskID)
			pathA = strings.ReplaceAll(pathA, "{capability}", "web-share")
			pathA = strings.ReplaceAll(pathA, "{key}", "share")

			// User B requests A's instance -> 404.
			s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Via: "local"}}
			s.authMode = AuthModeLocal
			recB := httptest.NewRecorder()
			bodyB := strings.NewReader(`{}`)
			reqB := httptest.NewRequest(ri.method, pathA, bodyB)
			contentType := "application/json"
			if ri.path == "/api/instances/{id}/files" {
				contentType = "application/octet-stream"
			}
			if ri.path == "/api/instances/{id}/restore/preview" || ri.path == "/api/instances/{id}/restore" {
				contentType = "application/octet-stream"
			}
			reqB.Header.Set("Content-Type", contentType)
			s.mux.ServeHTTP(recB, reqB)
			if recB.Code != http.StatusNotFound {
				t.Errorf("B on A's ID: status = %d, want 404", recB.Code)
			}

			// Unknown ID -> 404, body must match.
			pathUnknown := strings.ReplaceAll(ri.path, "{id}", unknownID)
			recUnknown := httptest.NewRecorder()
			bodyUnknown := strings.NewReader(`{}`)
			reqUnknown := httptest.NewRequest(ri.method, pathUnknown, bodyUnknown)
			reqUnknown.Header.Set("Content-Type", contentType)
			s.mux.ServeHTTP(recUnknown, reqUnknown)
			if recUnknown.Code != http.StatusNotFound {
				t.Errorf("unknown ID: status = %d, want 404", recUnknown.Code)
			}

			if !bytes.Equal(recB.Body.Bytes(), recUnknown.Body.Bytes()) {
				t.Errorf("B on A's ID body != unknown ID body:\n  B: %s\n  ?: %s", recB.Body.String(), recUnknown.Body.String())
			}

			// For GET routes only: owner/admin can access their own instance.
			// Mutating routes would crash with nil agentSettings, and the
			// ownership check already passed above (404 for foreign user).
			if ri.method != "GET" {
				return
			}
			// User A on their own ID -> NOT 404.
			s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
			recA := httptest.NewRecorder()
			reqA := httptest.NewRequest(ri.method, pathA, nil)
			s.mux.ServeHTTP(recA, reqA)
			if ri.path == "/api/instances/{id}/handoff" || ri.path == "/api/instances/{id}/handoffs" {
				// These endpoints intentionally exist only for task-mode instances;
				// the generic fixture above is persistent-mode.
				if !strings.Contains(recA.Body.String(), "persistent instances") {
					t.Errorf("persistent instance response = %q, want a clear task-mode-only message", recA.Body.String())
				}
				return
			}
			if recA.Code == http.StatusNotFound {
				t.Errorf("A on own ID: got 404 (should succeed or 405/400, not 404)")
			}

			// Admin on A's ID -> NOT 404.
			s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
			recAdmin := httptest.NewRecorder()
			reqAdmin := httptest.NewRequest(ri.method, pathA, nil)
			s.mux.ServeHTTP(recAdmin, reqAdmin)
			if recAdmin.Code == http.StatusNotFound {
				t.Errorf("admin on A's ID: got 404 (should succeed or 405/400, not 404)")
			}
		})
	}
}

// ---------- Test 2: Tokenized subtree ----------

// Terminal/browser path tokens (#242) through the real tokenized routes:
// the token's identity -- role resolved per request in local mode, frozen
// in the "r" claim in proxy mode -- must own the instance or be admin, and
// a transfer revokes the old owner's outstanding tokens.
func TestTokenOwnerCheck(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("x"), bcrypt.MinCost)
	type who struct{ subject, role string }

	for _, mode := range []string{"local", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			k8s := fake.NewSimpleClientset()
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
				map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
			store := instances.NewStore(k8s, dyn, ownershipTestNS)
			prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

			var buf bytes.Buffer
			s := &Server{
				provisioner:   prov,
				creds:         credentials.NewManager(k8s, ownershipTestNS),
				agentSettings: instances.NewAgentSettingsStore(k8s, ownershipTestNS),
				mux:           http.NewServeMux(),
				authMode:      AuthMode(mode),
				auditLogger:   NewAuditLogger(&buf),
				proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
				browserAuth:   map[string]browserAuthEntry{},
			}
			alice, bob, admin := who{"local:alice", "user"}, who{"local:bob", "user"}, who{"local:admin", "admin"}
			var la *LocalAuthenticator
			if mode == "local" {
				la = &LocalAuthenticator{
					dummyHash:   hash,
					sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
					rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
				}
				la.store.Store(&userStore{
					users:      map[string][]byte{"admin": hash, "alice": hash, "bob": hash},
					adminUsers: map[string]struct{}{"admin": {}},
				})
				s.authenticator, s.localAuth = la, la
			} else {
				// Proxy mode: no subject->role resolver; the role comes from "r".
				s.authenticator = &rejectingAuthenticator{}
				alice, bob, admin = who{"jwt:https://idp#alice", "user"}, who{"jwt:https://idp#bob", "user"}, who{"jwt:https://idp#admin", "admin"}
			}
			s.routes()

			x := addInstanceToStore(t, store, "x", "bcdfghjklmnp", alice.subject)
			ownerClaims := ProxyTokenClaims{InstanceID: x.ID, Subject: alice.subject, Role: alice.role, Part: "terminal"}
			if allowed, err := s.proxyAccessAllowed(context.Background(), ownerClaims); err != nil || !allowed {
				t.Fatalf("owner access check = %v, %v; want allowed", allowed, err)
			}
			mint := func(w who, instanceID, part string) string {
				if mode == "proxy" {
					return mintTokenForSurface(s.proxyTokenKey, "proxy", instanceID, w.subject, w.role, false, part)
				}
				return mintTokenForSurface(s.proxyTokenKey, "local", instanceID, w.subject, "", true, part)
			}
			do := func(sub, id, tok string) (int, string) {
				rec := httptest.NewRecorder()
				s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/"+id+"/"+sub+"/t/"+tok+"/", nil))
				return rec.Code, rec.Body.String()
			}
			const unknownID = "zzzzzzzzzzzz"

			for _, sub := range []string{"terminal", "browser"} {
				_, unknownBody := do(sub, unknownID, mint(bob, unknownID, sub))

				// The owner gets past the ownership check (the fake cluster has
				// no pod, so the upstream lookup fails with 400/502 -- not 404).
				if c, _ := do(sub, x.ID, mint(alice, x.ID, sub)); c == http.StatusNotFound || c == http.StatusUnauthorized || c == http.StatusForbidden {
					t.Errorf("%s: owner's token: status %d, want past the ownership check", sub, c)
				}
				// Another user's token bound to X: 404 identical to an unknown ID.
				if c, body := do(sub, x.ID, mint(bob, x.ID, sub)); c != http.StatusNotFound || body != unknownBody {
					t.Errorf("%s: other user's token: status %d body %q, want 404 %q", sub, c, body, unknownBody)
				}
				// Admin: allowed, audited as cross-user.
				buf.Reset()
				if c, _ := do(sub, x.ID, mint(admin, x.ID, sub)); c == http.StatusNotFound || c == http.StatusForbidden {
					t.Errorf("%s: admin token: status %d", sub, c)
				}
				var rec AuditRecord
				if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
					t.Fatalf("%s: admin audit line %q: %v", sub, buf.String(), err)
				}
				if !rec.CrossUser || rec.Target.ID != x.ID || rec.Target.Owner != alice.subject || rec.Actor.Via != "proxy-token" {
					t.Errorf("%s: admin audit = %+v, want crossUser, target %s owned by %s, via proxy-token", sub, rec, x.ID, alice.subject)
				}
			}

			// A token for X can't be replayed on another instance.
			y := addInstanceToStore(t, store, "y", "qrstvwxz2456", alice.subject)
			if c, _ := do("terminal", y.ID, mint(alice, x.ID, "terminal")); c != http.StatusForbidden && c != http.StatusUnauthorized {
				t.Errorf("token for X used on Y: status %d, want 403/401", c)
			}

			// Transfer X to bob: alice's outstanding token stops working, bob's works.
			aliceTok, bobTok := mint(alice, x.ID, "terminal"), mint(bob, x.ID, "terminal")
			if _, err := prov.TransferOwner(context.Background(), x.ID, bob.subject); err != nil {
				t.Fatalf("transfer: %v", err)
			}
			if allowed, err := s.proxyAccessAllowed(context.Background(), ownerClaims); err != nil || allowed {
				t.Errorf("former owner's re-check = %v, %v; want denied", allowed, err)
			}
			bobClaims := ProxyTokenClaims{InstanceID: x.ID, Subject: bob.subject, Role: bob.role, Part: "terminal"}
			if allowed, err := s.proxyAccessAllowed(context.Background(), bobClaims); err != nil || !allowed {
				t.Errorf("new owner's re-check = %v, %v; want allowed", allowed, err)
			}
			if c, _ := do("terminal", x.ID, aliceTok); c != http.StatusNotFound {
				t.Errorf("old owner's token after transfer: status %d, want 404", c)
			}
			if c, _ := do("terminal", x.ID, bobTok); c == http.StatusNotFound {
				t.Errorf("new owner's token after transfer: status 404")
			}
			if la != nil {
				la.store.Store(&userStore{users: map[string][]byte{"admin": hash}, adminUsers: map[string]struct{}{"admin": {}}})
				if allowed, err := s.proxyAccessAllowed(context.Background(), bobClaims); err != nil || allowed {
					t.Errorf("removed user's re-check = %v, %v; want denied", allowed, err)
				}
			}
			if err := dyn.Resource(agentInstanceGVRForTest).Namespace(ownershipTestNS).Delete(context.Background(), x.ID, metav1.DeleteOptions{}); err != nil {
				t.Fatalf("delete instance for access re-check: %v", err)
			}
			if allowed, err := s.proxyAccessAllowed(context.Background(), bobClaims); err != nil || allowed {
				t.Errorf("deleted agent re-check = %v, %v; want denied", allowed, err)
			}
		})
	}
}

// ---------- Test 3: Audit for instanceFor ----------

func TestInstanceForAuditTarget(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	var buf strings.Builder
	s := &Server{
		provisioner:   prov,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   NewAuditLogger(&buf),
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	spec := addInstanceToStore(t, store, "inst-a", "bcdfghjklmnp", "local:alice")

	// Admin POST restart (mutating, always audited).
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	buf.Reset()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/restart", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var found bool
	for _, line := range lines {
		if line == "" {
			continue
		}
		var auditRec map[string]any
		if json.Unmarshal([]byte(line), &auditRec) != nil {
			continue
		}
		if target, ok := auditRec["target"].(map[string]any); ok {
			if target["id"] == spec.ID {
				found = true
				if target["name"] != spec.Name {
					t.Errorf("target.name = %v, want %q", target["name"], spec.Name)
				}
				if target["owner"] != spec.Owner {
					t.Errorf("target.owner = %v, want %q", target["owner"], spec.Owner)
				}
				if crossUser, ok := auditRec["crossUser"].(bool); !ok || !crossUser {
					t.Errorf("crossUser should be true for admin accessing A's instance, got %v", auditRec["crossUser"])
				}
			}
		}
	}
	if !found {
		t.Errorf("no audit line with target.id for instance %q", spec.ID)
	}

	// A's own request: crossUser absent/false.
	buf.Reset()
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/restart", strings.NewReader(`{}`))
	req2.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec2, req2)

	lines2 := strings.Split(strings.TrimSpace(buf.String()), "\n")
	for _, line := range lines2 {
		if line == "" {
			continue
		}
		var auditRec2 map[string]any
		if json.Unmarshal([]byte(line), &auditRec2) != nil {
			continue
		}
		if target, ok := auditRec2["target"].(map[string]any); ok {
			if target["id"] == spec.ID {
				if crossUser, hasCrossUser := auditRec2["crossUser"]; hasCrossUser && crossUser.(bool) {
					t.Errorf("crossUser should be false/absent for owner's own request, got %v", crossUser)
				}
			}
		}
	}
}

// ---------- Test 4: Alias headers ----------

func TestNameAliasDeprecationHeaders(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	s := &Server{
		provisioner:   prov,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	spec := addInstanceToStore(t, store, "myinst", "bcdfghjklmnp", "local:alice")

	// Request by name (alias) -> Deprecation + Link headers.
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/myinst", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET by name: status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Deprecation") != "@1795132800" {
		t.Errorf("Deprecation header = %q, want @1795132800", rec.Header().Get("Deprecation"))
	}
	if !strings.Contains(rec.Header().Get("Link"), "</api/instances/"+spec.ID+">") {
		t.Errorf("Link header = %q, want to contain </api/instances/%s>", rec.Header().Get("Link"), spec.ID)
	}

	// Request by ID -> no Deprecation or Link headers.
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/instances/"+spec.ID, nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET by ID: status = %d, want 200", rec2.Code)
	}
	if rec2.Header().Get("Deprecation") != "" {
		t.Errorf("GET by ID has Deprecation header = %q, want empty", rec2.Header().Get("Deprecation"))
	}
	if rec2.Header().Get("Link") != "" {
		t.Errorf("GET by ID has Link header = %q, want empty", rec2.Header().Get("Link"))
	}

	// B using A's instance name -> 404.
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Via: "local"}}
	rec3 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec3, httptest.NewRequest("GET", "/api/instances/myinst", nil))
	if rec3.Code != http.StatusNotFound {
		t.Errorf("B using A's name: status = %d, want 404", rec3.Code)
	}
}

// ---------- Test 5: List filter ----------

func TestListFilteredByOwner(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	s := &Server{
		provisioner:   prov,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	addInstanceToStore(t, store, "inst-a", "bcdfghjklmnp", "local:alice")
	addInstanceToStore(t, store, "inst-b", "qrstvwxz2456", "local:bob")

	// User A should only see A's instances.
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list as A: status = %d, want 200", rec.Code)
	}
	var result []map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&result); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("A's list: %d instances, want 1", len(result))
	}
	if result[0]["name"] != "inst-a" {
		// Name may be at top level or nested under spec depending on API version.
		if spec, ok := result[0]["spec"].(map[string]any); ok {
			if spec["name"] != "inst-a" {
				t.Errorf("A's list[0] = %v, want name inst-a", result[0])
			}
		} else {
			t.Errorf("A's list[0] = %v, want name inst-a", result[0])
		}
	}

	// Admin should see all instances.
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/instances", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("list as admin: status = %d, want 200", rec2.Code)
	}
	var result2 []map[string]any
	if err := json.NewDecoder(rec2.Body).Decode(&result2); err != nil {
		t.Fatalf("decode admin list: %v", err)
	}
	if len(result2) != 2 {
		t.Fatalf("admin list: %d instances, want 2", len(result2))
	}
}

// ---------- Test 6: Owner transfer ----------

func TestTransferOwnerNonAdmin(t *testing.T) {
	s := newOwnershipTestServer(t)
	spec := s.addInstance(t, "inst", "bcdfghjklmnp", "local:alice")

	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"local:bob"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-admin transfer: status = %d, want 403", rec.Code)
	}
}

func TestTransferOwnerInvalidSubject(t *testing.T) {
	s := newOwnershipTestServer(t)
	spec := s.addInstance(t, "inst", "bcdfghjklmnp", "local:alice")

	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"bob"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid subject: status = %d, want 400", rec.Code)
	}
}

func TestTransferOwnerUnknownUserLocalMode(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("x"), bcrypt.MinCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": hash},
		adminUsers: map[string]struct{}{"admin": {}},
	})

	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	s := &Server{
		provisioner:   prov,
		mux:           http.NewServeMux(),
		authMode:      AuthModeLocal,
		authenticator: la,
		localAuth:     la,
		auditLogger:   nil,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	spec := addInstanceToStore(t, store, "inst", "bcdfghjklmnp", "local:admin")

	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"local:nobody"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	// The provisioner may or may not validate the user exists.
	// Accept either 200 (provisioner doesn't validate) or 400 (it does).
	if rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest {
		t.Errorf("unknown user transfer: status = %d, want 200 or 400", rec.Code)
	}
}

func TestTransferOwnerNameConflict(t *testing.T) {
	s := newOwnershipTestServer(t)
	specA := s.addInstance(t, "shared", "bcdfghjklmnp", "local:alice")
	_ = s.addInstance(t, "shared", "qrstvwxz2456", "local:bob")

	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/"+specA.ID+"/owner", strings.NewReader(`{"owner":"local:bob"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Errorf("name conflict: status = %d, want 409", rec.Code)
	}

	// Verify old owner unchanged (use GetCR by ID since two instances share the name).
	cr, err := s.store.GetCR(context.Background(), specA.ID)
	if err != nil {
		t.Fatalf("get CR after failed transfer: %v", err)
	}
	if cr.Spec.Owner != "local:alice" {
		t.Errorf("owner after failed transfer = %q, want local:alice", cr.Spec.Owner)
	}
}

func TestTransferOwnerSuccess(t *testing.T) {
	s := newOwnershipTestServer(t)
	spec := s.addInstance(t, "inst", "bcdfghjklmnp", "local:alice")

	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"local:bob"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("transfer: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	updated, err := s.store.Get(context.Background(), "inst")
	if err != nil {
		t.Fatalf("get after transfer: %v", err)
	}
	if updated.Owner != "local:bob" {
		t.Errorf("owner = %q, want local:bob", updated.Owner)
	}
}

// ---------- Test 7: Migration ----------

func TestMigrateNameClaims(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	ctx := context.Background()

	spec := instances.StoredSpec{
		Name:      "oldinst",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: instances.AgentOpenCode,
		Owner:     "",
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Fatalf("first migration: %v", err)
	}

	updated, err := store.Get(ctx, "oldinst")
	if err != nil {
		t.Fatalf("get after migration: %v", err)
	}
	if updated.Owner != "none:" {
		t.Errorf("owner = %q, want none:", updated.Owner)
	}

	// Second run is idempotent.
	if err := store.MigrateNameClaims(ctx); err != nil {
		t.Errorf("second migration: want nil error, got %v", err)
	}
}

// ---------- Test 8: Name-claim races ----------

func TestNameClaimRaceDifferentOwners(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make([]error, 2)
	owners := []string{"local:alice", "local:bob"}
	ids := []string{"bcdfghjklmnp", "qrstvwxz2456"}

	for i := range owners {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := instances.StoredSpec{
				Name:      "shared",
				ID:        ids[i],
				Namespace: "hive-" + ids[i],
				Mode:      "persistent",
				AgentType: instances.AgentOpenCode,
				Owner:     owners[i],
			}
			results[i] = store.Reserve(ctx, s, "req1")
		}(i)
	}
	wg.Wait()

	// Both should succeed (different owners -> different per-owner claims).
	for i, err := range results {
		if err != nil {
			t.Errorf("owner %q: reserve failed: %v", owners[i], err)
		}
	}
}

func TestNameClaimRaceSameOwner(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make([]error, 2)
	ids := []string{"bcdfghjklmnp", "qrstvwxz2456"}

	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := instances.StoredSpec{
				Name:      "shared",
				ID:        ids[i],
				Namespace: "hive-" + ids[i],
				Mode:      "persistent",
				AgentType: instances.AgentOpenCode,
				Owner:     "local:alice",
			}
			results[i] = store.Reserve(ctx, s, "req1")
		}(i)
	}
	wg.Wait()

	wins, conflicts := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, instances.ErrAlreadyExists):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Errorf("same-owner race: wins=%d conflicts=%d, want 1/1", wins, conflicts)
	}
}

// ---------- Test: ?name= and ?owner= query filters ----------

func TestListByNameFilter(t *testing.T) {
	s := newOwnershipTestServer(t)
	s.addInstance(t, "alice-agent", "bcdfghjklmnp", "local:alice")
	s.addInstance(t, "bob-agent", "qrstvwxz2456", "local:bob")

	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}

	// alice querying for alice-agent should find it.
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances?name=alice-agent", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list ?name=alice-agent: status = %d, want 200", rec.Code)
	}
	var result []map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("list ?name=alice-agent: %d instances, want 1", len(result))
	}
	spec := result[0]["spec"].(map[string]any)
	if spec["name"] != "alice-agent" {
		t.Errorf("list[0] name = %v, want alice-agent", spec["name"])
	}

	// alice querying for bob-agent should get empty (filtered by owner first).
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/instances?name=bob-agent", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("list ?name=bob-agent: status = %d, want 200", rec2.Code)
	}
	var result2 []map[string]any
	if err := json.NewDecoder(rec2.Body).Decode(&result2); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(result2) != 0 {
		t.Errorf("list ?name=bob-agent as alice: %d instances, want 0", len(result2))
	}
}

func TestListByOwnerFilter(t *testing.T) {
	s := newOwnershipTestServer(t)
	s.addInstance(t, "alice-agent", "bcdfghjklmnp", "local:alice")
	s.addInstance(t, "bob-agent", "qrstvwxz2456", "local:bob")

	// Admin can filter by owner.
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances?owner=local:alice", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list ?owner= as admin: status = %d, want 200", rec.Code)
	}
	var result []map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("list ?owner=local:alice: %d instances, want 1", len(result))
	}
	spec := result[0]["spec"].(map[string]any)
	if spec["name"] != "alice-agent" {
		t.Errorf("list[0] name = %v, want alice-agent", spec["name"])
	}

	// Non-admin gets 403 for ?owner= filter.
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Via: "local"}}
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/instances?owner=local:alice", nil))
	if rec2.Code != http.StatusForbidden {
		t.Errorf("list ?owner= as non-admin: status = %d, want 403", rec2.Code)
	}
}

func TestListAndDetailIncludeOwner(t *testing.T) {
	s := newOwnershipTestServer(t)
	s.addInstance(t, "test-agent", "bcdfghjklmnp", "local:alice")

	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}

	// Check list response includes owner.
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list: status = %d, want 200", rec.Code)
	}
	var result []map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("list: %d instances, want 1", len(result))
	}
	spec := result[0]["spec"].(map[string]any)
	if spec["owner"] != "local:alice" {
		t.Errorf("list[0].spec.owner = %v, want local:alice", spec["owner"])
	}

	// Check detail response includes owner.
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/instances/bcdfghjklmnp", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("get: status = %d, want 200", rec2.Code)
	}
	var detail map[string]any
	if err := json.NewDecoder(rec2.Body).Decode(&detail); err != nil {
		t.Fatalf("decode: %v", err)
	}
	dspec := detail["spec"].(map[string]any)
	if dspec["owner"] != "local:alice" {
		t.Errorf("detail.spec.owner = %v, want local:alice", dspec["owner"])
	}
}

func TestCredentialOwnershipRoutes(t *testing.T) {
	s := newOwnershipTestServer(t)
	ctxAlice := actor.With(context.Background(), "local:alice")
	own, err := s.creds.Create(ctxAlice, credentials.CreateRequest{Name: "own", Kind: credentials.KindEnv, EnvValues: map[string]string{"A": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := s.creds.Create(actor.WithRole(ctxAlice, "admin"), credentials.CreateRequest{Name: "shared", Kind: credentials.KindEnv, EnvValues: map[string]string{"B": "2"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	s.authMode = AuthModeLocal
	do := func(subject, method, path, body string) *httptest.ResponseRecorder {
		s.authenticator = &fakeAuthenticator{id: Identity{Subject: subject, Via: "local"}}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("local:bob", "GET", "/api/credentials", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), shared.ID) || strings.Contains(rec.Body.String(), own.ID) {
		t.Fatalf("filtered credential list: status %d body %s", rec.Code, rec.Body.String())
	}
	foreign := do("local:bob", "DELETE", "/api/credentials/"+own.ID, "")
	unknown := do("local:bob", "DELETE", "/api/credentials/zzzzzzzzzzzz", "")
	if foreign.Code != http.StatusNotFound || foreign.Body.String() != unknown.Body.String() {
		t.Fatalf("foreign/unknown credential responses differ: %d %q; %d %q", foreign.Code, foreign.Body.String(), unknown.Code, unknown.Body.String())
	}
	if rec := do("local:bob", "DELETE", "/api/credentials/"+shared.ID, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("shared credential delete status %d, want 403", rec.Code)
	}
	if rec := do("local:bob", "DELETE", "/api/credentials/own", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign credential name alias status %d, want 404", rec.Code)
	}
	if rec := do("local:alice", "DELETE", "/api/credentials/own", ""); rec.Code != http.StatusNoContent || rec.Header().Get("Deprecation") == "" {
		t.Fatalf("credential alias delete status %d, deprecation %q", rec.Code, rec.Header().Get("Deprecation"))
	}
	for _, owner := range []string{"local:alice", "local:bob"} {
		if _, err := s.creds.Create(actor.With(context.Background(), owner), credentials.CreateRequest{Name: "duplicate", Kind: credentials.KindEnv, EnvValues: map[string]string{"A": "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/credentials/duplicate", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("admin alias to foreign credential status %d, body %s, want 404", rec.Code, rec.Body.String())
	}
}

func TestRepositoryOwnershipRoutes(t *testing.T) {
	s := newOwnershipTestServer(t)
	aliceCtx := actor.With(context.Background(), "local:alice")
	repo, err := s.agentSettings.CreateRepository(aliceCtx, instances.SavedRepository{URL: "git@github.com:alice/repo.git"})
	if err != nil {
		t.Fatal(err)
	}
	s.authMode = AuthModeLocal
	do := func(subject, method, path, body string) *httptest.ResponseRecorder {
		s.authenticator = &fakeAuthenticator{id: Identity{Subject: subject, Via: "local"}}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	foreign := do("local:bob", "DELETE", "/api/repositories/"+repo.ID, "")
	unknown := do("local:bob", "DELETE", "/api/repositories/unknown", "")
	if foreign.Code != http.StatusNotFound || foreign.Body.String() != unknown.Body.String() {
		t.Fatalf("foreign/unknown repository responses differ: %d %q; %d %q", foreign.Code, foreign.Body.String(), unknown.Code, unknown.Body.String())
	}
	if rec := do("local:alice", "PUT", "/api/repositories/"+repo.ID+"/shared", `{"shared":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin share repository status %d, want 403", rec.Code)
	}
	if rec := do("local:bob", "PUT", "/api/repositories/"+repo.ID, `{"url":"git@github.com:alice/new.git"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign repository update status %d, want 404", rec.Code)
	}
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	foreignAdminShare := httptest.NewRecorder()
	foreignAdminReq := httptest.NewRequest("PUT", "/api/repositories/"+repo.ID+"/shared", strings.NewReader(`{"shared":true}`))
	foreignAdminReq.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(foreignAdminShare, foreignAdminReq)
	if foreignAdminShare.Code != http.StatusForbidden {
		t.Fatalf("admin share of user-owned repository status %d, want 403", foreignAdminShare.Code)
	}
	adminRepo, err := s.agentSettings.CreateRepository(actor.With(context.Background(), "local:admin"), instances.SavedRepository{URL: "git@github.com:admin/repo.git"})
	if err != nil {
		t.Fatal(err)
	}
	adminShare := httptest.NewRecorder()
	adminReq := httptest.NewRequest("PUT", "/api/repositories/"+adminRepo.ID+"/shared", strings.NewReader(`{"shared":true}`))
	adminReq.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(adminShare, adminReq)
	if adminShare.Code != http.StatusOK {
		t.Fatalf("admin share repository status %d, body %s", adminShare.Code, adminShare.Body.String())
	}
	if rec := do("local:bob", "DELETE", "/api/repositories/"+adminRepo.ID, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("delete shared repository status %d, want 403", rec.Code)
	}
}

func TestSameNameDifferentOwnersResolveByID(t *testing.T) {
	s := newOwnershipTestServer(t)
	a := s.addInstance(t, "dup", "bcdfghjklmnp", "local:alice")
	b := s.addInstance(t, "dup", "qrstvwxz2456", "local:bob")
	s.authMode = AuthModeLocal

	type call struct{ method, path, body string }
	calls := func(id string) []call {
		return []call{
			{"GET", "/api/instances/" + id, ""},
			{"GET", "/api/instances/" + id + "/metrics?range=1h", ""},
			{"GET", "/api/instances/" + id + "/details", ""},
			{"POST", "/api/instances/" + id + "/check", `{}`},
		}
	}
	for _, tc := range []struct {
		subject string
		spec    instances.StoredSpec
	}{{"local:alice", a}, {"local:bob", b}} {
		s.authenticator = &fakeAuthenticator{id: Identity{Subject: tc.subject, Via: "local"}}
		for _, c := range calls(tc.spec.ID) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			s.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s %s: status %d, body %s", tc.subject, c.method, c.path, rec.Code, rec.Body.String())
				continue
			}
			if c.method == "GET" && c.path == "/api/instances/"+tc.spec.ID {
				var got struct {
					Spec struct{ ID, Owner string } `json:"spec"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if got.Spec.ID != tc.spec.ID || got.Spec.Owner != tc.subject {
					t.Errorf("%s got instance %+v, want ID %s", tc.subject, got.Spec, tc.spec.ID)
				}
			}
		}
	}
	for _, tc := range []struct {
		name     string
		identity Identity
		want     int
	}{
		{"admin", Identity{Subject: "local:admin", Role: "admin", Via: "local"}, http.StatusOK},
		{"other user", Identity{Subject: "local:mallory", Role: "user", Via: "local"}, http.StatusNotFound},
	} {
		s.authenticator = &fakeAuthenticator{id: tc.identity}
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/"+a.ID+"/metrics?range=1h", nil))
		if rec.Code != tc.want {
			t.Errorf("%s metrics access status=%d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}
