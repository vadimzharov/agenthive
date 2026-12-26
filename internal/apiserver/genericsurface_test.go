package apiserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type failOnceCapabilityClient struct {
	ctrlclient.Client
	fail     bool
	failName string
}

func (c *failOnceCapabilityClient) Get(ctx context.Context, key ctrlclient.ObjectKey, obj ctrlclient.Object, opts ...ctrlclient.GetOption) error {
	failName := c.failName
	if failName == "" {
		failName = "web-share"
	}
	if c.fail && key.Name == failName {
		c.fail = false
		return errors.New("temporary capability read failure")
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

func TestWebUISignInSupportPropagatesDefinitionReadErrors(t *testing.T) {
	s := newSurfaceTestServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	definitions := fakeclient.NewClientBuilder().WithScheme(scheme).Build()
	s.provisioner.SetDefinitionClient(&failOnceCapabilityClient{Client: definitions, fail: true, failName: "opencode"}, ownershipTestNS)
	part := instances.SurfaceAuthPart{Capability: "agent", Key: "web-ui", AgentType: "opencode"}
	supported, err := s.surfaceSignInSupported(context.Background(), part)
	if supported || err == nil || !strings.Contains(err.Error(), "temporary capability read failure") {
		t.Fatalf("support check = %v, %v; want transient read error", supported, err)
	}
}

func TestSurfaceSignInSupportFailsClosedForMissingOrInvalidDefinitions(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	valid := &v1alpha1.AgentCapability{ObjectMeta: metav1.ObjectMeta{Name: "web-share", Namespace: "agenthive"}, Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "share", SignIn: &v1alpha1.SurfaceSignInSpec{Method: "basic"}}}}}}
	apimeta.SetStatusCondition(&valid.Status.Conditions, metav1.Condition{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "ok"})
	invalid := valid.DeepCopy()
	invalid.Name = "invalid-cap"
	apimeta.SetStatusCondition(&invalid.Status.Conditions, metav1.Condition{Type: "Valid", Status: metav1.ConditionFalse, Reason: "Invalid", Message: "invalid"})
	withoutSignIn := valid.DeepCopy()
	withoutSignIn.Name = "no-sign-in"
	withoutSignIn.Spec.Agent.Surfaces[0].SignIn = nil
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(valid, invalid, withoutSignIn).Build()
	s := &Server{capabilityClient: c, agentSettings: instances.NewAgentSettingsStore(fake.NewSimpleClientset(), "agenthive")}
	for _, tc := range []struct {
		id      string
		want    bool
		wantErr bool
	}{{"web-share", true, false}, {"invalid-cap", false, false}, {"no-sign-in", false, false}, {"missing", false, false}} {
		got, err := s.surfaceSignInSupported(context.Background(), instances.SurfaceAuthPart{Capability: tc.id, Key: "share"})
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("support for %s = %v, %v; want %v, error %v", tc.id, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestSurfaceSignInSupportReturnsReadErrors(t *testing.T) {
	s := newSurfaceTestServer(t)
	s.capabilityClient = &failOnceCapabilityClient{Client: s.capabilityClient, fail: true}
	part := instances.SurfaceAuthPart{Capability: "web-share", Key: "share"}
	if supported, err := s.surfaceSignInSupported(context.Background(), part); err == nil || supported {
		t.Fatalf("first support lookup = %v, %v; want an error", supported, err)
	}
	if supported, err := s.surfaceSignInSupported(context.Background(), part); err != nil || !supported {
		t.Fatalf("retry support lookup = %v, %v; want supported", supported, err)
	}
}

func TestExtractProxyTokenPath_Surfaces(t *testing.T) {
	tests := []struct {
		path      string
		wantPart  string
		wantToken string
		wantSub   string
		wantOK    bool
	}{
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/", "surfaces:web-share:share", "token123", "/", true},
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/index.html", "surfaces:web-share:share", "token123", "/index.html", true},
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/file%20with%20spaces.pdf", "surfaces:web-share:share", "token123", "/file%20with%20spaces.pdf", true},
		// File path named "terminal" must not be confused with the terminal proxy
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/terminal.html", "surfaces:web-share:share", "token123", "/terminal.html", true},
		// Capability named "terminal" must not be confused
		{"/api/instances/abc-01/surfaces/terminal/ide/t/token123/", "surfaces:terminal:ide", "token123", "/", true},
		// Bare path without token — not a tokenized path
		{"/api/instances/abc-01/surfaces/web-share/share/", "", "", "", false},
		// Terminal proxy path — still works
		{"/api/instances/abc-01/terminal/t/token123/", "terminal", "token123", "/", true},
		// Browser proxy path — still works
		{"/api/instances/abc-01/browser/t/token123/", "browser", "token123", "/", true},
		// A file path named "t" in a non-proxy route — not matched
		{"/api/instances/abc-01/surfaces/web-share/share/t/", "", "", "", false},
		// Path with encoded slash in file name
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/folder/file%2Fwith%2Fslashes.txt", "surfaces:web-share:share", "token123", "/folder/file%2Fwith%2Fslashes.txt", true},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			part, token, sub, ok := extractProxyTokenPath(tt.path)
			if ok != tt.wantOK {
				t.Errorf("ok = %v, want %v", ok, tt.wantOK)
			}
			if part != tt.wantPart {
				t.Errorf("part = %q, want %q", part, tt.wantPart)
			}
			if token != tt.wantToken {
				t.Errorf("token = %q, want %q", token, tt.wantToken)
			}
			if sub != tt.wantSub {
				t.Errorf("subpath = %q, want %q", sub, tt.wantSub)
			}
		})
	}
}

func TestProxyTokenRedirectPath_Surfaces(t *testing.T) {
	tests := []struct {
		barePath string
		token    string
		want     string
	}{
		{"/api/instances/abc-01/surfaces/web-share/share/", "tok1", "/api/instances/abc-01/surfaces/web-share/share/t/tok1/"},
		{"/api/instances/abc-01/surfaces/code-server/ide/", "tok2", "/api/instances/abc-01/surfaces/code-server/ide/t/tok2/"},
		// Terminal and browser still work
		{"/api/instances/abc-01/terminal/", "tok3", "/api/instances/abc-01/terminal/t/tok3/"},
		{"/api/instances/abc-01/browser/", "tok4", "/api/instances/abc-01/browser/t/tok4/"},
		// Random path
		{"/api/settings/domain", "tok5", ""},
	}

	for _, tt := range tests {
		t.Run(tt.barePath, func(t *testing.T) {
			got := ProxyTokenRedirectPath(tt.barePath, tt.token)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSurfaceCSPWriter_SetsHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &surfaceCSPWriter{ResponseWriter: rec}

	w.Write([]byte("hello"))
	if got := rec.Header().Get("Content-Security-Policy"); got != surfaceProxyCSPHeader {
		t.Errorf("CSP = %q, want %q", got, surfaceProxyCSPHeader)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestSurfaceCSPWriter_SetsHeaderOnRedirect(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &surfaceCSPWriter{ResponseWriter: rec}

	http.Redirect(w, &http.Request{URL: nil}, "http://example.com", http.StatusFound)
	if got := rec.Header().Get("Content-Security-Policy"); got != surfaceProxyCSPHeader {
		t.Errorf("CSP = %q, want %q", got, surfaceProxyCSPHeader)
	}
	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", rec.Code)
	}
}

func TestSurfaceCSPWriter_SetsHeaderOnError(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &surfaceCSPWriter{ResponseWriter: rec}

	writeError(w, http.StatusNotFound, errors.New("not found"))
	if got := rec.Header().Get("Content-Security-Policy"); got != surfaceProxyCSPHeader {
		t.Errorf("CSP = %q, want %q", got, surfaceProxyCSPHeader)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestIsProxySubtreePattern_IncludesSurfaces(t *testing.T) {
	if !isProxySubtreePattern("GET /api/instances/{id}/surfaces/{capability}/{key}/") {
		t.Error("expected surfaces route to be a proxy subtree pattern")
	}
	if !isProxySubtreePattern("GET /api/instances/{id}/terminal/") {
		t.Error("expected terminal route to be a proxy subtree pattern")
	}
	if !isProxySubtreePattern("GET /api/instances/{id}/browser/") {
		t.Error("expected browser route to be a proxy subtree pattern")
	}
	if isProxySubtreePattern("GET /api/instances/{id}/password") {
		t.Error("password route should not be a proxy subtree pattern")
	}
}

// --- Reviewer tests (round 1, points 1-5) ---

type rvResolver struct{}

func (rvResolver) GetStoredSpecByID(context.Context, string) (*instances.StoredSpec, error) {
	return &instances.StoredSpec{ID: "abc", Namespace: "hive-abc", Capabilities: map[string]json.RawMessage{"web-share": json.RawMessage(`{}`)}}, nil
}
func (rvResolver) GetExtensionSecrets(context.Context, string, string) (map[string]string, error) {
	return map[string]string{"surface-share-password": "pw", "surface-web-ui-password": "custom-pw"}, nil
}

type rvMainTargetResolver struct{}

func (rvMainTargetResolver) ResolveTerminalTargetByID(context.Context, string) (instances.TerminalTarget, error) {
	return instances.TerminalTarget{}, nil
}
func (rvMainTargetResolver) ResolveBrowserTargetByID(context.Context, string) (instances.BrowserTarget, error) {
	return instances.BrowserTarget{}, nil
}
func (rvMainTargetResolver) ResolveWebUITargetByID(context.Context, string) (instances.TerminalTarget, error) {
	return instances.TerminalTarget{Namespace: "hive-abc", ServiceName: "opencode-agent", AuthHeader: "Basic opencode-secret"}, nil
}

func TestMainAndExtensionWebUIKeyResolveToDistinctServices(t *testing.T) {
	main, err := surfaceproxy.Resolve(context.Background(), rvMainTargetResolver{}, "abc", surfaceproxy.WebUI)
	if err != nil {
		t.Fatal(err)
	}
	extension, err := resolveExtensionSurface(context.Background(), rvResolver{}, "abc", "web-share", "web-ui", v1alpha1.SurfaceSpec{Key: "web-ui", Username: "share-user", Proxy: true})
	if err != nil {
		t.Fatal(err)
	}
	if main.ServiceName != "opencode-agent" || main.AuthHeader != "Basic opencode-secret" {
		t.Fatalf("main web UI target = %+v", main)
	}
	if extension.ServiceName != "web-share" || extension.AuthHeader == main.AuthHeader {
		t.Fatalf("extension web UI target = %+v", extension)
	}
	if instances.SurfacePartName("agent", "web-ui") != "web-ui" || instances.SurfacePartName("web-share", "web-ui") != "surfaces:web-share:web-ui" {
		t.Fatal("main and extension parts do not have distinct identities")
	}
}

const rvPrefix = "/api/instances/abc/surfaces/web-share/share/t/TOK"

func rvFront(t *testing.T, up http.HandlerFunc) *httptest.Server {
	t.Helper()
	u := httptest.NewServer(up)
	t.Cleanup(u.Close)
	target, err := resolveExtensionSurface(context.Background(), rvResolver{}, "abc", "web-share", "share", v1alpha1.SurfaceSpec{Key: "share", Username: "user", Proxy: true})
	if err != nil {
		t.Fatal(err)
	}
	uu, _ := url.Parse(u.URL)
	p := newSurfaceProxy(uu, rvPrefix, target.AuthHeader)
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.ServeHTTP(&surfaceCSPWriter{ResponseWriter: w}, r) }))
	t.Cleanup(f.Close)
	return f
}

func TestSurfaceProxy_DoubledBasicAuth(t *testing.T) {
	var ok bool
	var hdr int
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) {
		u, p, o := r.BasicAuth()
		ok = o && u == "user" && p == "pw"
		hdr = strings.Count(r.Header.Get("Authorization"), "Basic ")
	})
	_, _ = http.Get(f.URL + rvPrefix + "/")
	if !ok {
		t.Errorf("upstream login refused, 'Basic ' occurs %d times", hdr)
	}
}

func TestSurfaceProxy_EncodedSlash(t *testing.T) {
	var got string
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) { got = r.URL.EscapedPath() })
	_, _ = http.Get(f.URL + rvPrefix + "/a%2Fb%20c.txt")
	if got != "/a%2Fb%20c.txt" {
		t.Errorf("upstream path = %q", got)
	}
}

func TestSurfaceProxy_RedirectAndChallenge(t *testing.T) {
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dir" {
			w.Header().Set("Location", "/dir/")
			w.WriteHeader(301)
			return
		}
		w.Header().Set("WWW-Authenticate", "Basic realm=x")
		w.WriteHeader(401)
	})
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, _ := c.Get(f.URL + rvPrefix + "/dir")
	if l := r.Header.Get("Location"); !strings.HasPrefix(l, rvPrefix) && !strings.HasPrefix(l, "dir") {
		t.Errorf("redirect leaves the tab: Location=%q", l)
	}
	r, _ = c.Get(f.URL + rvPrefix + "/x")
	if r.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("upstream login challenge reaches the user")
	}
}

func TestSurfaceProxy_WebSocket(t *testing.T) {
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) {
		c, b, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(b, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		b.Flush()
	})
	c, err := net.Dial("tcp", strings.TrimPrefix(f.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET %s/ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", rvPrefix)
	line, _ := bufio.NewReader(c).ReadString('\n')
	if !strings.Contains(line, "101") {
		t.Errorf("upgrade answered %q", strings.TrimSpace(line))
	}
}

func TestSurfaceProxy_TokenPaths(t *testing.T) {
	if got := ProxyTokenRedirectPath("/api/instances/abc/surfaces/terminal/ide/", "TOK"); got != "/api/instances/abc/surfaces/terminal/ide/t/TOK/" {
		t.Errorf("redirect for a capability named terminal = %q", got)
	}
}

// --- Reviewer tests (round 2, points 1 and 2) ---

func TestShouldAudit_ProxySubtrees(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/instances/a/surfaces/web-share/share/":                true,
		"/api/instances/a/surfaces/web-share/share/t/tok/":          true,
		"/api/instances/a/surfaces/web-share/share/t/tok/style.css": false,
		"/api/instances/a/terminal/t/tok/":                          true,
		"/api/instances/a/terminal/t/tok/app.js":                    false,
		"/api/instances/a/browser/t/tok/app/ui.js":                  false,
		"/api/instances/a/password":                                 true,
		// A folder named "terminal" in the share content must not be
		// confused with the terminal tab (route position match).
		"/api/instances/a/surfaces/web-share/share/t/tok/terminal/x.js": false,
	} {
		if got := shouldAudit(httptest.NewRequest("GET", p, nil), true, 200); got != want {
			t.Errorf("audit %s = %v, want %v", p, got, want)
		}
	}
}

func TestSurfaceProxy_Location(t *testing.T) {
	for in, want := range map[string]string{
		"/dir/":                  "/P/dir/",
		"/dir/?sort=name":        "/P/dir/?sort=name",
		"/a%2Fb/":                "/P/a%2Fb/",
		"sub/":                   "sub/",
		"https://evil.example/x": "",
		"//evil.example/x":       "",
	} {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", in)
			w.WriteHeader(302)
		}))
		u, _ := url.Parse(up.URL)
		rec := httptest.NewRecorder()
		newSurfaceProxy(u, "/P", "").ServeHTTP(rec, httptest.NewRequest("GET", "/P/x", nil))
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("Location %q -> %q, want %q", in, got, want)
		}
		up.Close()
	}
}

// --- Reviewer tests (round 3, point 2): handler tests through real routes ---

type surfaceTestServer struct {
	*Server
	store *instances.Store
}

func newSurfaceTestServer(t *testing.T) *surfaceTestServer {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, ownershipTestNS)
	agentSettings := instances.NewAgentSettingsStore(k8s, ownershipTestNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)

	// Seed the capability catalog (web-share, etc.)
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

	s := &Server{
		provisioner:      prov,
		capabilityClient: cc,
		agentSettings:    agentSettings,
		mux:              http.NewServeMux(),
		authenticator:    &NoneAuthenticator{},
		authMode:         AuthModeNone,
		auditLogger:      nil,
		proxyTokenKey:    []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:      map[string]browserAuthEntry{},
	}
	s.routes()
	return &surfaceTestServer{Server: s, store: store}
}

func (s *surfaceTestServer) addInstance(t *testing.T, name, id, mode string, capabilities map[string]json.RawMessage) instances.StoredSpec {
	t.Helper()
	spec := instances.StoredSpec{
		Name:         name,
		ID:           id,
		Namespace:    "hive-" + id,
		Mode:         mode,
		AgentType:    instances.AgentOpenCode,
		Owner:        "none:",
		Capabilities: capabilities,
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestInstanceSurfaceProxy_HandlerRoutes(t *testing.T) {
	s := newSurfaceTestServer(t)

	// Create an instance with web-share enabled.
	spec := s.addInstance(t, "test-agent", "bcdfghjklmnp", "persistent", map[string]json.RawMessage{
		"web-share": json.RawMessage(`{}`),
	})

	// Create a task-mode instance for task-agent tests.
	taskSpec := s.addInstance(t, "task-agent", "qrstvwxz2456", "task", map[string]json.RawMessage{
		"web-share": json.RawMessage(`{}`),
	})

	// Create an instance with web-share disabled (null capability value).
	nullSpec := s.addInstance(t, "null-agent", "0123456789ab", "persistent", map[string]json.RawMessage{
		"web-share": json.RawMessage(`null`),
	})

	barePath := "/api/instances/" + spec.ID + "/surfaces/web-share/share/"

	t.Run("bare path redirects to tokenized form", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", barePath, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound {
			t.Errorf("bare path: status = %d, want 302", rec.Code)
		}
		loc := rec.Header().Get("Location")
		if loc == "" {
			t.Error("bare path: missing Location header")
			return
		}
		// Should redirect to tokenized form.
		if !strings.Contains(loc, "/t/") {
			t.Errorf("bare path Location doesn't contain token: %q", loc)
		}
	})

	t.Run("tokenized path reaches upstream", func(t *testing.T) {
		// First get a token by following the bare path redirect.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", barePath, nil)
		s.mux.ServeHTTP(rec, req)
		loc := rec.Header().Get("Location")
		if loc == "" {
			t.Fatal("no redirect Location")
		}
		// Every check passes and only the connection fails: the Service's
		// cluster DNS name doesn't exist here. The proxying itself is tested
		// with real upstreams above.
		tokenPath := strings.TrimSuffix(loc, "/") + "/test-file.txt"
		rec2 := httptest.NewRecorder()
		req2 := httptest.NewRequest("GET", tokenPath, nil)
		s.mux.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusBadGateway || !strings.Contains(rec2.Body.String(), "couldn't reach this surface") {
			t.Errorf("tokenized path: status = %d body = %q, want 502 from the proxy", rec2.Code, rec2.Body.String())
		}
	})

	t.Run("null capability returns 404 on bare path", func(t *testing.T) {
		path := "/api/instances/" + nullSpec.ID + "/surfaces/web-share/share/"
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("null capability bare path: status = %d, want 404", rec.Code)
		}
	})

	t.Run("null capability returns 404 on tokenized path", func(t *testing.T) {
		// Mint a token for the null agent.
		token := mintTokenForSurface(s.proxyTokenKey, string(s.authMode), nullSpec.ID, "none:", "", false, "surfaces:web-share:share")
		path := "/api/instances/" + nullSpec.ID + "/surfaces/web-share/share/t/" + token + "/"
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("null capability tokenized path: status = %d, want 404", rec.Code)
		}
	})

	t.Run("unknown key returns 404", func(t *testing.T) {
		path := "/api/instances/" + spec.ID + "/surfaces/web-share/nonexistent/"
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("unknown key: status = %d, want 404", rec.Code)
		}
	})

	t.Run("no proxy:true returns 404", func(t *testing.T) {
		// Use a capability that doesn't have proxy surfaces (e.g., terminal).
		path := "/api/instances/" + spec.ID + "/surfaces/terminal/ttyserv/"
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("no proxy:true: status = %d, want 404", rec.Code)
		}
	})

	t.Run("task agent returns 404", func(t *testing.T) {
		path := "/api/instances/" + taskSpec.ID + "/surfaces/web-share/share/"
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("task agent: status = %d, want 404", rec.Code)
		}
	})

	t.Run("foreign user returns 404", func(t *testing.T) {
		s.authMode = AuthModeLocal
		s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Via: "local"}}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", barePath, nil)
		s.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("foreign user: status = %d, want 404", rec.Code)
		}
		// Reset auth.
		s.authMode = AuthModeNone
		s.authenticator = &NoneAuthenticator{}
	})
}
