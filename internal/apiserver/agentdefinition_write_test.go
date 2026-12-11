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
	"github.com/vadimzharov/agenthive/internal/crdseed"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type definitionTestAuth struct{ role string }

func TestSeededAgentDefinitionInstallPullCredentialRoundTrip(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := agentseeds.SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var def v1alpha1.AgentDefinition
	if err := c.Get(ctx, client.ObjectKey{Namespace: "agenthive", Name: "opencode"}, &def); err != nil {
		t.Fatal(err)
	}
	def.Spec.Install.PullCredential = "pull-credential-id"
	if err := c.Update(ctx, &def); err != nil {
		t.Fatal(err)
	}
	var got v1alpha1.AgentDefinition
	if err := c.Get(ctx, client.ObjectKey{Namespace: "agenthive", Name: "opencode"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Install.PullCredential != "pull-credential-id" {
		t.Fatalf("pullCredential = %q", got.Spec.Install.PullCredential)
	}
}

func (a definitionTestAuth) Auth(*http.Request) (Identity, error) {
	return Identity{Subject: "test:" + a.role, Role: a.role}, nil
}

func TestAgentDefinitionRoutesIntegration(t *testing.T) {
	s := newCatalogTestServer(t)
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := agentseeds.SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var seeded v1alpha1.AgentDefinitionList
	if err := c.List(ctx, &seeded); err != nil {
		t.Fatal(err)
	}
	for i := range seeded.Items {
		d := &seeded.Items[i]
		apiMeta.SetStatusCondition(&d.Status.Conditions, agentseeds.ValidateDefinition(d))
		if err := c.Status().Update(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	request := func(method, path string, body any) *httptest.ResponseRecorder {
		var r *http.Request
		if body == nil {
			r = httptest.NewRequest(method, path, nil)
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			r = httptest.NewRequest(method, path, strings.NewReader(string(b)))
			r.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, r)
		return rec
	}
	writeRequests := []struct{ method, path string }{
		{http.MethodPost, "/api/agent-definitions"}, {http.MethodPut, "/api/agent-definitions/i642-custom"},
		{http.MethodDelete, "/api/agent-definitions/i642-custom"}, {http.MethodPost, "/api/agent-definitions/validate"},
		{http.MethodGet, "/api/agent-definitions/admin"}, {http.MethodPost, "/api/agent-definitions/claude/reset"},
	}
	s.authenticator = definitionTestAuth{role: "user"}
	for _, tc := range writeRequests {
		if got := request(tc.method, tc.path, map[string]any{}).Code; got != http.StatusForbidden {
			t.Errorf("non-admin %s %s = %d, want 403", tc.method, tc.path, got)
		}
	}
	s.authenticator = definitionTestAuth{role: "admin"}
	if rec := request(http.MethodGet, "/api/agent-definitions/admin", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"builtIn"`) {
		t.Fatalf("admin list status/body = %d %s", rec.Code, rec.Body.String())
	}
	adminName := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: "admin"}, Spec: v1alpha1.AgentDefinitionSpec{}}
	if rec := request(http.MethodPost, "/api/agent-definitions", adminName); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "reserved for an API route") {
		t.Fatalf("reserved definition name = %d %s", rec.Code, rec.Body.String())
	}

	claude, err := s.getDefinition(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	pinnedSpec := claude.Spec
	pinnedSpec.Install.NPM.Version = "2.1.336"
	rec := request(http.MethodPut, "/api/agent-definitions/claude", pinnedSpec)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"versionPinned":true`) || !strings.Contains(rec.Body.String(), `"edited":false`) {
		t.Fatalf("version-only update status = %d %s", rec.Code, rec.Body.String())
	}
	if rec = request(http.MethodGet, "/api/agent-definitions/claude", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"versionPinned":true`) || !strings.Contains(rec.Body.String(), `"edited":false`) {
		t.Fatalf("version-only GET status = %d %s", rec.Code, rec.Body.String())
	}
	pinnedSpec.Summary = "edited summary"
	if rec = request(http.MethodPut, "/api/agent-definitions/claude", pinnedSpec); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"edited":true`) {
		t.Fatalf("summary edit status = %d %s", rec.Code, rec.Body.String())
	}
	if rec = request(http.MethodPost, "/api/agent-definitions/claude/reset", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"versionPinned":false`) || !strings.Contains(rec.Body.String(), `"edited":false`) {
		t.Fatalf("reset status = %d %s", rec.Code, rec.Body.String())
	}
	claude, err = s.getDefinition(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	custom := claude.DeepCopy()
	custom.Name = "i642-custom"
	custom.ResourceVersion = ""
	custom.UID = ""
	custom.CreationTimestamp = metav1.Time{}
	custom.Finalizers = nil
	badRender := custom.DeepCopy()
	badRender.Name = "i642-bad-render"
	badRender.Spec.Files = append(badRender.Spec.Files, v1alpha1.AgentFileSpec{Path: "/home/claude/bad", Mode: "replace", Content: "{{ .missing.value }}"})
	if rec := request(http.MethodPost, "/api/agent-definitions/validate", badRender); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"path":"render.persistent"`) {
		t.Fatalf("bad render validation = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost, "/api/agent-definitions", badRender); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"path":"render.persistent"`) {
		t.Fatalf("bad render create = %d %s", rec.Code, rec.Body.String())
	}
	var absent v1alpha1.AgentDefinition
	if err := c.Get(ctx, client.ObjectKey{Namespace: "agenthive", Name: badRender.Name}, &absent); !apierrors.IsNotFound(err) {
		t.Fatalf("bad definition persisted: %v", err)
	}
	if rec := request(http.MethodPut, "/api/agent-definitions/claude", badRender.Spec); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"path":"render.persistent"`) {
		t.Fatalf("bad render PUT = %d %s", rec.Code, rec.Body.String())
	}
	unchanged, err := s.getDefinition(ctx, "claude")
	if err != nil || len(unchanged.Spec.Files) != len(claude.Spec.Files) {
		t.Fatalf("bad PUT changed existing definition: err=%v files=%d", err, len(unchanged.Spec.Files))
	}
	if rec := request(http.MethodPost, "/api/agent-definitions", custom); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	var created v1alpha1.AgentDefinition
	if err := c.Get(ctx, client.ObjectKey{Namespace: "agenthive", Name: "i642-custom"}, &created); err != nil {
		t.Fatal(err)
	}
	apiMeta.SetStatusCondition(&created.Status.Conditions, agentseeds.ValidateDefinition(&created))
	if err := c.Status().Update(ctx, &created); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodPost, "/api/agent-definitions", custom).Code; got != http.StatusConflict {
		t.Fatalf("duplicate create = %d", got)
	}
	if got := request(http.MethodGet, "/api/agent-definitions/i642-custom", nil).Code; got != http.StatusOK {
		t.Fatalf("get = %d", got)
	}
	if got := request(http.MethodGet, "/api/agent-definitions", nil).Code; got != http.StatusOK {
		t.Fatalf("list = %d", got)
	}

	bad := custom.Spec
	bad.Paths.Config = "relative"
	rec = request(http.MethodPut, "/api/agent-definitions/i642-custom", bad)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errors":[{"path":"spec`) || !strings.Contains(rec.Body.String(), "normalized absolute path") {
		t.Fatalf("invalid spec response = %d %s", rec.Code, rec.Body)
	}
	bad = custom.Spec
	bad.Icon = `<svg><script>alert(1)</script></svg>`
	if rec = request(http.MethodPut, "/api/agent-definitions/i642-custom", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid SVG = %d %s", rec.Code, rec.Body)
	}
	updated := custom.Spec
	updated.Summary = "i642 updated summary"
	if rec = request(http.MethodPut, "/api/agent-definitions/i642-custom", updated); rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}

	inst := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "i642-agent", Namespace: "agenthive"}, Spec: v1alpha1.AgentInstanceSpec{ID: "i642-agent", Name: "i642-agent", Namespace: "hive-i642-agent", AgentType: "i642-custom"}}
	if err := c.Create(ctx, inst); err != nil {
		t.Fatal(err)
	}
	rec = request(http.MethodDelete, "/api/agent-definitions/i642-custom", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "i642-agent") {
		t.Fatalf("in-use delete = %d %s", rec.Code, rec.Body)
	}
	var stored v1alpha1.AgentDefinition
	if err := c.Get(ctx, client.ObjectKey{Namespace: "agenthive", Name: "i642-custom"}, &stored); err != nil {
		t.Fatal(err)
	}
	if !containsFinalizer(stored.Finalizers, definitionInUseFinalizer) {
		t.Fatalf("missing in-use finalizer: %v", stored.Finalizers)
	}
	// Since #639 agents can run from a valid custom definition.
	if rec = request(http.MethodPost, "/api/instances", map[string]any{"name": "i642-custom-agent", "agentType": "i642-custom"}); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"agentType":"i642-custom"`) {
		t.Fatalf("create from custom definition = %d %s", rec.Code, rec.Body)
	}
	if err := c.Delete(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if rec = request(http.MethodDelete, "/api/agent-definitions/i642-custom", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete after ref gone = %d %s", rec.Code, rec.Body)
	}
	if got := request(http.MethodGet, "/api/agent-definitions/i642-custom", nil).Code; got != http.StatusNotFound {
		t.Fatalf("deleted definition GET = %d", got)
	}
}

func TestAdminDefinitionStatus(t *testing.T) {
	var d v1alpha1.AgentDefinition
	d.Name = "opencode"
	d.Spec.DisplayName = "OpenCode"
	h, err := agentseeds.SpecHash(d.Spec)
	if err != nil {
		t.Fatal(err)
	}
	d.Annotations = map[string]string{crdseed.SeededSpecHashAnnotation: h}
	cases := []struct {
		name       string
		edit, pin  bool
		wantEdited bool
	}{
		{"unedited", false, false, false}, {"pinned only", false, true, false},
		{"edited", true, false, true}, {"edited and pinned", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copy := *d.DeepCopy()
			if tc.edit {
				copy.Spec.Summary = "edited"
			}
			copy.Status.VersionPinnedByAdmin = tc.pin
			got := adminDefinition(&copy)
			if got.Origin != "built-in" || got.Edited != tc.wantEdited || got.VersionPinned != tc.pin {
				t.Fatalf("status = %+v", got)
			}
		})
	}
}

func TestSanitizeDefinitionSVG(t *testing.T) {
	tests := []struct {
		name, svg string
		wantErr   bool
	}{
		{"allowed shapes", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><g fill="currentColor"><path d="M0 0h10v10z"/><circle cx="5" cy="5" r="2"/></g><title>agent</title></svg>`, false},
		{"script", `<svg><script>alert(1)</script></svg>`, true},
		{"foreign object", `<svg><foreignObject/></svg>`, true},
		{"event handler", `<svg onload="alert(1)"/>`, true},
		{"style", `<svg><path style="fill:red"/></svg>`, true},
		{"href", `<svg><a href="https://example.com"/></svg>`, true},
		{"xlink", `<svg xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="#x"/></svg>`, true},
		{"external url", `<svg><path fill="url(https://example.com/a)"/></svg>`, true},
		{"doctype", `<!DOCTYPE svg><svg/>`, true},
		{"entity", `<!DOCTYPE svg [<!ENTITY x "y">]><svg><title>&x;</title></svg>`, true},
		{"unknown element", `<svg><animate/></svg>`, true},
		{"unknown attribute", `<svg data-x="y"/>`, true},
		{"malformed", `<svg><path></svg>`, true},
		{"too large", `<svg><title>` + strings.Repeat("x", 16*1024) + `</title></svg>`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sanitizeDefinitionSVG(tt.svg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("sanitize error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && (!strings.HasPrefix(got, "<svg") || strings.Contains(strings.ToLower(got), "script")) {
				t.Fatalf("unexpected sanitized SVG: %s", got)
			}
		})
	}
}
