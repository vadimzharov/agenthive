package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func newCatalogTestServer(t *testing.T) *catalogTestServer {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, "agenthive")

	agentSettings := instances.NewAgentSettingsStore(k8s, "agenthive")
	ctx := context.Background()

	// Seed agent defaults.
	for _, at := range instances.AllAgentTypes() {
		if err := agentSettings.Set(ctx, at, "default-repo", "default-tag"); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)
	s := &Server{
		provisioner:   prov,
		agentSettings: agentSettings,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()
	return &catalogTestServer{
		Server: s,
		k8s:    k8s,
		store:  store,
	}
}

type catalogTestServer struct {
	*Server
	k8s   *fake.Clientset
	store *instances.Store
}

func doCatalogRequest(s *catalogTestServer, method, path string, body interface{}) *httptest.ResponseRecorder {
	var r *http.Request
	if body != nil {
		data, _ := json.Marshal(body)
		r = httptest.NewRequest(method, path, strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	rec := httptest.NewRecorder()
	s.Server.mux.ServeHTTP(rec, r)
	return rec
}

// ---------- Catalog list ----------

func TestCatalogListReturnsAllCapabilities(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	if body == "" {
		t.Fatal("empty response body")
	}

	var entries []instances.CapabilityInfo
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatalf("decode: %v\nbody: %s", err, body[:min(500, len(body))])
	}

	if len(entries) != 9 {
		t.Fatalf("got %d entries, want 9", len(entries))
	}

	// Check order (k8s-awareness, code-server, and registry removed from hard-coded catalog, now CR-based).
	wantIDs := []string{"toolbox", "terminal", "browser", "browser-headless", "buildkit", "k8s-sandbox", "agenthive-access", "chat", "agenthive-docs"}
	for i, want := range wantIDs {
		if entries[i].ID != want {
			t.Errorf("entries[%d].id = %q, want %q", i, entries[i].ID, want)
		}
	}

	// List endpoint should NOT include description or skill content.
	for _, e := range entries {
		if e.Description != "" {
			t.Errorf("entry %q: description should be empty in list", e.ID)
		}
		if e.Skill != nil && e.Skill.Content != "" {
			t.Errorf("entry %q: skill.content should be empty in list", e.ID)
		}
	}
}

func TestCatalogListSkillUpdateStatusAdminOnly(t *testing.T) {
	for _, admin := range []bool{true, false} {
		t.Run(map[bool]string{true: "admin", false: "non-admin"}[admin], func(t *testing.T) {
			s := newCatalogTestServer(t)
			ctx := context.Background()
			if err := s.agentSettings.SetHarnessSkill(ctx, "browser", "edited browser"); err != nil {
				t.Fatal(err)
			}
			cm, err := s.k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, "agent-settings", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var bases map[string]string
			if err := json.Unmarshal([]byte(cm.Data["harness.skillBases"]), &bases); err != nil {
				t.Fatal(err)
			}
			bases["browser"] = "stale-base-hash"
			raw, _ := json.Marshal(bases)
			cm.Data["harness.skillBases"] = string(raw)
			if _, err := s.k8s.CoreV1().ConfigMaps("agenthive").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			if !admin {
				s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
				s.authMode = AuthModeLocal
			}
			rec := doCatalogRequest(s, http.MethodGet, "/api/capabilities", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var entries []instances.CapabilityInfo
			if err := json.NewDecoder(rec.Body).Decode(&entries); err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.ID != "browser" {
					continue
				}
				if entry.Skill == nil {
					t.Fatal("browser skill missing")
				}
				if entry.Skill.Edited != admin || entry.Skill.NewerBuiltInAvailable != admin {
					t.Fatalf("admin=%v status = %#v", admin, entry.Skill)
				}
				return
			}
			t.Fatal("browser capability missing")
		})
	}
}

func TestDeleteCapabilitySkillRevertsOverride(t *testing.T) {
	s := newCatalogTestServer(t)
	if err := s.agentSettings.SetHarnessSkill(context.Background(), "browser", "custom browser"); err != nil {
		t.Fatal(err)
	}
	rec := doCatalogRequest(s, http.MethodDelete, "/api/capabilities/browser/skill", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got instances.CapabilityInfo
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Skill == nil || got.Skill.Edited || got.Skill.Content != got.Skill.Default && got.Skill.Default != "" {
		t.Fatalf("skill was not reverted: %#v", got.Skill)
	}
}

func TestDeleteCapabilitySkillRequiresKnownSkill(t *testing.T) {
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/capabilities/toolbox/skill", http.StatusBadRequest},
		{"/api/capabilities/missing/skill", http.StatusNotFound},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s := newCatalogTestServer(t)
			rec := doCatalogRequest(s, http.MethodDelete, tc.path, nil)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestCatalogListTiersAndCategories(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	want := map[string]struct {
		tier     string
		category string
	}{
		"toolbox":          {"core", "Dev tools"},
		"terminal":         {"core", "Dev tools"},
		"browser":          {"core", "Dev tools"},
		"browser-headless": {"core", "Dev tools"},
		"buildkit":         {"core", "Build & ship"},
		"registry":         {"extension", "Build & ship"},
		"code-server":      {"extension", "Dev tools"},
		"k8s-awareness":    {"extension", "Kubernetes"},
		"k8s-sandbox":      {"extension", "Kubernetes"},
		"agenthive-access": {"core", "Orchestration"},
		"agenthive-docs":   {"core", "AgentHive"},
		"chat":             {"core", "Collaboration"},
	}

	for _, e := range entries {
		w, ok := want[e.ID]
		if !ok {
			t.Errorf("unexpected capability %q", e.ID)
			continue
		}
		if e.Tier != w.tier {
			t.Errorf("%s: tier = %q, want %q", e.ID, e.Tier, w.tier)
		}
		if e.Category != w.category {
			t.Errorf("%s: category = %q, want %q", e.ID, e.Category, w.category)
		}
	}
}

func TestChatCatalogAvailabilityTracksChartSetting(t *testing.T) {
	s := newCatalogTestServer(t)
	s.authMode = AuthModeLocal
	for _, tc := range []struct {
		enabled bool
		want    string
	}{{enabled: false, want: "Chat is off on this install. An administrator turns it on with chat.enabled."}, {enabled: true}} {
		s.SetChatEnabled(tc.enabled)
		rec := doCatalogRequest(s, http.MethodGet, "/api/capabilities", nil)
		var entries []instances.CapabilityInfo
		if err := json.NewDecoder(rec.Body).Decode(&entries); err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.ID != "chat" {
				continue
			}
			if tc.want == "" {
				if !entry.Available || entry.UnavailableReason != nil {
					t.Fatalf("enabled Chat catalog entry = %+v", entry)
				}
			} else if entry.Available || entry.UnavailableReason == nil || *entry.UnavailableReason != tc.want {
				t.Fatalf("disabled Chat catalog entry = %+v", entry)
			}
		}
	}
}

func TestChatCapabilityAvailabilityMatchesListAndDetail(t *testing.T) {
	s := newCatalogTestServer(t)
	for _, tc := range []struct {
		name       string
		enabled    bool
		authMode   AuthMode
		wantReason string
	}{
		{name: "chat off", enabled: false, authMode: AuthModeLocal, wantReason: "Chat is off on this install. An administrator turns it on with chat.enabled."},
		{name: "sign-in off", enabled: true, authMode: AuthModeNone, wantReason: "requires authentication (auth.mode local, proxy or oidc)"},
		{name: "both on", enabled: true, authMode: AuthModeLocal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.SetChatEnabled(tc.enabled)
			s.authMode = tc.authMode
			listRec := doCatalogRequest(s, http.MethodGet, "/api/capabilities", nil)
			if listRec.Code != http.StatusOK {
				t.Fatalf("list status = %d: %s", listRec.Code, listRec.Body.String())
			}
			var entries []instances.CapabilityInfo
			if err := json.NewDecoder(listRec.Body).Decode(&entries); err != nil {
				t.Fatal(err)
			}
			var listed instances.CapabilityInfo
			for _, entry := range entries {
				if entry.ID == "chat" {
					listed = entry
				}
			}
			detailRec := doCatalogRequest(s, http.MethodGet, "/api/capabilities/chat", nil)
			if detailRec.Code != http.StatusOK {
				t.Fatalf("detail status = %d: %s", detailRec.Code, detailRec.Body.String())
			}
			var detail instances.CapabilityInfo
			if err := json.NewDecoder(detailRec.Body).Decode(&detail); err != nil {
				t.Fatal(err)
			}
			if listed.Available != detail.Available || !reflect.DeepEqual(listed.UnavailableReason, detail.UnavailableReason) {
				t.Fatalf("list availability (%v, %v) differs from detail (%v, %v)", listed.Available, listed.UnavailableReason, detail.Available, detail.UnavailableReason)
			}
			if tc.wantReason == "" {
				if !detail.Available || detail.UnavailableReason != nil {
					t.Fatalf("available case = %+v", detail)
				}
			} else if detail.Available || detail.UnavailableReason == nil || *detail.UnavailableReason != tc.wantReason {
				t.Fatalf("unavailable case = %+v", detail)
			}
		})
	}
}

func TestCatalogListAllAvailableForAdmin(t *testing.T) {
	s := newCatalogTestServer(t)
	s.SetChatEnabled(true)
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	for _, e := range entries {
		if e.ID == "agenthive-access" || e.ID == "chat" {
			continue
		}
		if !e.Available {
			t.Errorf("%s: available = false for admin, want true", e.ID)
		}
		if e.UnavailableReason != nil {
			t.Errorf("%s: unavailableReason = %q for admin, want nil", e.ID, *e.UnavailableReason)
		}
	}
}

// ---------- Catalog detail ----------

func TestCatalogDetailIncludesDescription(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/buildkit", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}

	var entry instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entry)

	if entry.ID != "buildkit" {
		t.Fatalf("id = %q, want buildkit", entry.ID)
	}
	if entry.Description == "" {
		t.Error("description should be non-empty in detail endpoint")
	}
}

func TestCatalogDetailIncludesSkillName(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/buildkit", nil)
	var entry instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entry)

	if entry.Skill == nil {
		t.Fatal("skill should not be nil for buildkit")
	}
	if entry.Skill.Name != "buildkitd" {
		t.Errorf("skill.name = %q, want buildkitd", entry.Skill.Name)
	}
}

func TestCatalogDetailIncludesSkillContentForNonAdmin(t *testing.T) {
	s := newCatalogTestServer(t)
	if err := s.agentSettings.SetHarnessSkills(context.Background(), map[string]string{"browser": "browser skill override"}); err != nil {
		t.Fatalf("set skills: %v", err)
	}
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	rec := doCatalogRequest(s, "GET", "/api/capabilities/browser", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}
	var entry instances.CapabilityInfo
	if err := json.NewDecoder(rec.Body).Decode(&entry); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if entry.Skill == nil || entry.Skill.Content != "browser skill override" {
		t.Errorf("skill = %#v, want non-admin-visible content", entry.Skill)
	}
}

func TestCatalogSurfaceHostAdminOnlyFollowsGating(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[allow], func(t *testing.T) {
			s := newCatalogTestServer(t)
			if err := s.agentSettings.SetUserFieldGatingSettings(context.Background(), instances.UserFieldGatingSettings{AllowHostnameOverrides: allow}); err != nil {
				t.Fatalf("set gating: %v", err)
			}
			s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
			s.authMode = AuthModeLocal
			rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
			}
			var entries []instances.CapabilityInfo
			if err := json.NewDecoder(rec.Body).Decode(&entries); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			for _, e := range entries {
				for _, setting := range e.Settings {
					if setting.Type == "surface" && setting.HostAdminOnly == allow {
						t.Errorf("%s.%s hostAdminOnly = %v, want %v", e.ID, setting.Key, setting.HostAdminOnly, !allow)
					}
				}
			}
		})
	}
}

func TestCatalogDetail404(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/nonexistent", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------- Role-based availability ----------

func TestCatalogNonAdminBuildkitGated(t *testing.T) {
	s := newCatalogTestServer(t)
	s.SetChatEnabled(true)
	// Set gating: disallow buildkit for non-admins.
	if err := s.agentSettings.SetUserFieldGatingSettings(context.Background(), instances.UserFieldGatingSettings{
		AllowBuildkit:   false,
		AllowK8sSandbox: false,
	}); err != nil {
		t.Fatalf("set gating: %v", err)
	}

	// Simulate non-admin.
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}

	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	for _, e := range entries {
		switch e.ID {
		case "buildkit":
			if e.Available {
				t.Error("buildkit should not be available for non-admin when gated")
			}
			if e.UnavailableReason == nil || *e.UnavailableReason != "requires admin role" {
				t.Errorf("buildkit unavailableReason = %v, want 'requires admin role'", e.UnavailableReason)
			}
		case "k8s-sandbox":
			if e.Available {
				t.Error("k8s-sandbox should not be available for non-admin when gated")
			}
			if e.UnavailableReason == nil || *e.UnavailableReason != "requires admin role" {
				t.Errorf("k8s-sandbox unavailableReason = %v, want 'requires admin role'", e.UnavailableReason)
			}
		default:
			if !e.Available {
				t.Errorf("%s should be available for non-admin", e.ID)
			}
		}
	}
}

func TestCatalogAuthModeNoneAllAvailable(t *testing.T) {
	s := newCatalogTestServer(t)
	s.SetChatEnabled(true)
	// AuthModeNone: all callers are admin.
	// Even with gating, everything should be available.
	if err := s.agentSettings.SetUserFieldGatingSettings(context.Background(), instances.UserFieldGatingSettings{
		AllowBuildkit:   false,
		AllowK8sSandbox: false,
	}); err != nil {
		t.Fatalf("set gating: %v", err)
	}

	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	for _, e := range entries {
		if e.ID == "agenthive-access" || e.ID == "chat" {
			if e.Available || e.UnavailableReason == nil {
				t.Errorf("%s should be unavailable without auth", e.ID)
			}
			continue
		}
		if !e.Available {
			t.Errorf("%s: available = false with auth.mode=none, want true", e.ID)
		}
	}
}

// ---------- Fleet settings ----------

func TestFleetSettingsGetBuildkit(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/buildkit/fleet-settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body: %s", rec.Code, rec.Body.String())
	}

	var resp instances.FleetSettingsResponse
	json.NewDecoder(rec.Body).Decode(&resp)

	if len(resp.Schema) == 0 {
		t.Error("schema should not be empty")
	}
	if resp.Values == nil {
		t.Error("values should not be nil")
	}

	// Check that image is present with defaults.
	img, ok := resp.Values["image"].(map[string]interface{})
	if !ok {
		t.Fatalf("image not a map: %T", resp.Values["image"])
	}
	if img["repository"] != "moby/buildkit" {
		t.Errorf("image.repository = %v, want moby/buildkit", img["repository"])
	}
	if img["tag"] != "latest" {
		t.Errorf("image.tag = %v, want latest", img["tag"])
	}
}

func TestFleetSettingsPutBuildkitImage(t *testing.T) {
	s := newCatalogTestServer(t)
	// PUT buildkit image.
	body := map[string]interface{}{
		"values": map[string]interface{}{
			"image": map[string]interface{}{
				"repository": "moby/buildkit",
				"tag":        "v0.19.0",
			},
		},
	}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body: %s", rec.Code, rec.Body.String())
	}

	// GET to verify.
	rec = doCatalogRequest(s, "GET", "/api/capabilities/buildkit/fleet-settings", nil)
	var resp instances.FleetSettingsResponse
	json.NewDecoder(rec.Body).Decode(&resp)

	img, ok := resp.Values["image"].(map[string]interface{})
	if !ok {
		t.Fatalf("image not a map: %T", resp.Values["image"])
	}
	if img["tag"] != "v0.19.0" {
		t.Errorf("image.tag = %v, want v0.19.0", img["tag"])
	}
}

func TestFleetSettingsPutUnknownKey400(t *testing.T) {
	s := newCatalogTestServer(t)
	body := map[string]interface{}{
		"values": map[string]interface{}{
			"unknownKey": "value",
		},
	}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body: %s", rec.Code, rec.Body.String())
	}
}

func TestFleetSettingsResetBuildkitResourcesAndReportsOverrides(t *testing.T) {
	s := newCatalogTestServer(t)
	put := func(value interface{}) *httptest.ResponseRecorder {
		return doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", map[string]interface{}{"values": value})
	}
	if rec := put(map[string]interface{}{"resources": map[string]interface{}{"requests": map[string]interface{}{"cpu": "2", "memory": "4Gi"}}}); rec.Code != http.StatusOK {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(map[string]interface{}{"resources": map[string]interface{}{"requests": map[string]interface{}{"cpu": nil}}}); rec.Code != http.StatusOK {
		t.Fatalf("reset sub-key: %d %s", rec.Code, rec.Body.String())
	} else if !strings.Contains(rec.Body.String(), "resources.requests.memory") {
		t.Fatalf("remaining override missing: %s", rec.Body.String())
	}
	got := put(map[string]interface{}{"resources": nil})
	if got.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", got.Code, got.Body.String())
	}
	var resp instances.FleetSettingsResponse
	if err := json.Unmarshal(got.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, key := range resp.Overridden {
		if strings.HasPrefix(key, "resources.") {
			t.Fatalf("resources still overridden: %v", resp.Overridden)
		}
	}
}

func TestFleetSettingsUnknownNullKeyIsRejected(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", map[string]interface{}{"values": map[string]interface{}{"unknown": nil}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestFleetSettingsRejectsUnknownNestedKeyWithoutWrites(t *testing.T) {
	s := newCatalogTestServer(t)
	s.k8s.ClearActions()
	body := map[string]interface{}{"values": map[string]interface{}{
		"image": map[string]interface{}{"repository": "changed", "pullPolicy": "Always"},
	}}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `buildkit`) || !strings.Contains(rec.Body.String(), `image.pullPolicy`) {
		t.Fatalf("error %q should name capability and nested key", rec.Body.String())
	}
	assertNoConfigMapWrites(t, s.k8s.Actions())
}

func TestFleetSettingsRejectsWrongNestedTypeWithoutWrites(t *testing.T) {
	s := newCatalogTestServer(t)
	s.k8s.ClearActions()
	body := map[string]interface{}{"values": map[string]interface{}{
		"image": map[string]interface{}{"repository": 123},
	}}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `buildkit`) || !strings.Contains(rec.Body.String(), `image.repository`) {
		t.Fatalf("error %q should name capability and key", rec.Body.String())
	}
	assertNoConfigMapWrites(t, s.k8s.Actions())
}

func TestFleetSettingsValidRequestUsesSingleConfigMapWrite(t *testing.T) {
	s := newCatalogTestServer(t)
	s.k8s.ClearActions()
	body := map[string]interface{}{"values": map[string]interface{}{
		"image":     map[string]interface{}{"repository": "changed", "tag": "v2"},
		"resources": map[string]interface{}{"requests": map[string]interface{}{"cpu": "1"}},
		"label":     "BK2",
	}}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}
	writes := 0
	for _, action := range s.k8s.Actions() {
		if action.GetVerb() == "create" || action.GetVerb() == "update" || action.GetVerb() == "patch" {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("ConfigMap writes = %d, want one", writes)
	}
}

func TestFleetSettingsValidAndInvalidValuesDoNotWrite(t *testing.T) {
	s := newCatalogTestServer(t)
	s.k8s.ClearActions()
	body := map[string]interface{}{"values": map[string]interface{}{
		"image":     map[string]interface{}{"repository": "changed"},
		"resources": map[string]interface{}{"limits": map[string]interface{}{"unknown": "1Gi"}},
	}}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body: %s", rec.Code, rec.Body.String())
	}
	assertNoConfigMapWrites(t, s.k8s.Actions())
}

func TestFleetSettingsValidationsMatchAliasRulesWithoutWrites(t *testing.T) {
	tests := []struct {
		name       string
		capability string
		values     map[string]interface{}
	}{
		{name: "long label", capability: "buildkit", values: map[string]interface{}{"label": "TOOLONG"}},
		{name: "invalid pod security", capability: "k8s-sandbox", values: map[string]interface{}{"podSecurity": "privileged"}},
		{name: "kata without runtime class", capability: "buildkit", values: map[string]interface{}{"isolation": "kata"}},
		{name: "kata unknown runtime class", capability: "buildkit", values: map[string]interface{}{"isolation": "kata", "runtimeClassName": "missing"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newCatalogTestServer(t)
			s.k8s.ClearActions()
			rec := doCatalogRequest(s, "PUT", "/api/capabilities/"+tc.capability+"/fleet-settings", map[string]interface{}{"values": tc.values})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body: %s", rec.Code, rec.Body.String())
			}
			assertNoConfigMapWrites(t, s.k8s.Actions())
		})
	}
}

func TestFleetSettingsDeletePolicyBothDirections(t *testing.T) {
	s := newCatalogTestServer(t)
	for _, policy := range []string{"retain", "delete"} {
		rec := doCatalogRequest(s, "PUT", "/api/capabilities/k8s-sandbox/fleet-settings", map[string]interface{}{"values": map[string]interface{}{"deletePolicy": policy}})
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %q status = %d, body: %s", policy, rec.Code, rec.Body.String())
		}
		var resp instances.FleetSettingsResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode %q response: %v", policy, err)
		}
		if got := resp.Values["deletePolicy"]; got != policy {
			t.Errorf("deletePolicy = %v after PUT %q, want %q", got, policy, policy)
		}
		settings, err := s.agentSettings.GetK8sSandboxSettings(context.Background())
		if err != nil {
			t.Fatalf("get sandbox settings: %v", err)
		}
		if settings.AutoDeleteNamespace != (policy == "delete") {
			t.Errorf("autoDeleteNamespace = %v after PUT %q", settings.AutoDeleteNamespace, policy)
		}
	}
}

func assertNoConfigMapWrites(t *testing.T, actions []ktesting.Action) {
	t.Helper()
	for _, action := range actions {
		if action.GetVerb() == "create" || action.GetVerb() == "update" || action.GetVerb() == "patch" {
			t.Fatalf("unexpected ConfigMap write action %q: %v", action.GetVerb(), action)
		}
	}
}

func TestFleetSettingsPut404(t *testing.T) {
	s := newCatalogTestServer(t)
	body := map[string]interface{}{
		"values": map[string]interface{}{
			"label": "X",
		},
	}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/nonexistent/fleet-settings", body)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------- Alias equivalence ----------

func TestRemovedCapabilityAliasRoutesReturnNotFound(t *testing.T) {
	s := newCatalogTestServer(t)
	for _, route := range []string{
		"/api/settings/harness-capability-images", "/api/settings/harness-capability-resources",
		"/api/settings/harness-capability-labels", "/api/settings/harness-skills",
		"/api/settings/k8s-sandbox", "/api/settings/buildkit",
	} {
		for _, method := range []string{"GET", "PUT"} {
			rec := doCatalogRequest(s, method, route, map[string]any{})
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s status = %d, want 404", method, route, rec.Code)
			}
		}
	}
}

// ---------- HarnessToolImage comment/description alias ----------

func TestHarnessToolImageCommentAlias(t *testing.T) {
	s := newCatalogTestServer(t)

	// PUT with comment field.
	body := []instances.HarnessToolImage{
		{Name: "Default", Repository: "ghcr.io/vadimzharov/agent-tools", Tag: "v1.0.0", Comment: "my description", IsDefault: true},
	}
	rec := doCatalogRequest(s, "PUT", "/api/settings/harness-tool-images", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body: %s", rec.Code, rec.Body.String())
	}

	// GET and verify description is returned.
	rec = doCatalogRequest(s, "GET", "/api/settings/harness-tool-images", nil)
	if strings.Contains(rec.Body.String(), `"comment"`) {
		t.Fatalf("response still emits removed comment alias: %s", rec.Body.String())
	}
	var images []instances.HarnessToolImage
	json.NewDecoder(rec.Body).Decode(&images)

	if len(images) != 1 {
		t.Fatalf("got %d images, want 1", len(images))
	}
	if images[0].Description != "my description" {
		t.Errorf("description = %q, want 'my description'", images[0].Description)
	}
	if images[0].Comment != "my description" {
		t.Errorf("comment = %q, want 'my description'", images[0].Comment)
	}
}

func TestHarnessToolImageStrictDecodeAndDescriptionAliases(t *testing.T) {
	var persisted instances.HarnessToolImage
	if err := json.Unmarshal([]byte(`{"name":"legacy","repository":"repo","tag":"tag","comment":"old note","isDefault":true}`), &persisted); err != nil {
		t.Fatalf("decode persisted legacy comment: %v", err)
	}
	if persisted.Description != "old note" {
		t.Fatalf("legacy comment description = %q, want old note", persisted.Description)
	}
	tests := []struct {
		name       string
		body       string
		statusCode int
		want       string
	}{
		{name: "unknown field", body: `[{"name":"x","repository":"repo","tag":"tag","isDefault":true,"bogus":1}]`, statusCode: http.StatusBadRequest},
		{name: "wrong comment type", body: `[{"name":"x","repository":"repo","tag":"tag","isDefault":true,"comment":5}]`, statusCode: http.StatusBadRequest},
		{name: "wrong known field type", body: `[{"name":"x","repository":5,"tag":"tag","isDefault":true}]`, statusCode: http.StatusBadRequest},
		{name: "comment only", body: `[{"name":"x","repository":"repo","tag":"tag","isDefault":true,"comment":"same"}]`, statusCode: http.StatusBadRequest},
		{name: "description only", body: `[{"name":"x","repository":"repo","tag":"tag","isDefault":true,"description":"same"}]`, statusCode: http.StatusOK, want: "same"},
		{name: "comment plus description", body: `[{"name":"x","repository":"repo","tag":"tag","isDefault":true,"comment":"same","description":"same"}]`, statusCode: http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newCatalogTestServer(t)
			req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.Server.mux.ServeHTTP(rec, req)
			if rec.Code != tc.statusCode {
				t.Fatalf("status = %d, want %d, body: %s", rec.Code, tc.statusCode, rec.Body.String())
			}
			if tc.want != "" {
				var images []instances.HarnessToolImage
				if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
					t.Fatalf("decode response: %v", err)
				}
				if len(images) != 1 || images[0].Comment != tc.want || images[0].Description != tc.want {
					t.Errorf("images = %#v, want both fields %q", images, tc.want)
				}
			}
		})
	}
}

func TestHarnessToolImageDescriptionField(t *testing.T) {
	s := newCatalogTestServer(t)

	// PUT with description field.
	body := []instances.HarnessToolImage{
		{Name: "Default", Repository: "ghcr.io/vadimzharov/agent-tools", Tag: "v1.0.0", Description: "via description", IsDefault: true},
	}
	rec := doCatalogRequest(s, "PUT", "/api/settings/harness-tool-images", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body: %s", rec.Code, rec.Body.String())
	}

	// GET and verify both fields.
	rec = doCatalogRequest(s, "GET", "/api/settings/harness-tool-images", nil)
	var images []instances.HarnessToolImage
	json.NewDecoder(rec.Body).Decode(&images)

	if images[0].Description != "via description" {
		t.Errorf("description = %q, want 'via description'", images[0].Description)
	}
	if images[0].Comment != "via description" {
		t.Errorf("comment = %q, want 'via description'", images[0].Comment)
	}
}

func TestHarnessToolImageToolsAPI(t *testing.T) {
	s := newCatalogTestServer(t)
	body := []instances.HarnessToolImage{{Name: "tools-test", Repository: "example/tools", Tag: "v1", Description: "test", IsDefault: true, Tools: []string{" jq ", "jq", "curl"}}}
	rec := doCatalogRequest(s, http.MethodPut, "/api/settings/harness-tool-images", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status %d: %s", rec.Code, rec.Body.String())
	}
	var got []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for _, image := range got {
		if image.Name == "tools-test" {
			if !reflect.DeepEqual(image.Tools, []string{"jq", "curl"}) {
				t.Fatalf("tools = %v", image.Tools)
			}
			return
		}
	}
	t.Fatalf("tools-test missing from returned catalog: %#v", got)
}

func TestHarnessToolImageStableIDs(t *testing.T) {
	s := newCatalogTestServer(t)
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Server.mux.ServeHTTP(rec, req)
		return rec
	}
	first := put(`[{"name":"Default","repository":"tools","tag":"v1","isDefault":true}]`)
	if first.Code != http.StatusOK {
		t.Fatalf("initial PUT status = %d: %s", first.Code, first.Body.String())
	}
	var initial []instances.HarnessToolImage
	if err := json.NewDecoder(first.Body).Decode(&initial); err != nil || len(initial) != 1 || initial[0].ID == "" {
		t.Fatalf("initial response = %#v, decode error %v", initial, err)
	}
	// An old client omits ID; matching by name must preserve the stable ID.
	second := put(`[{"name":"Default","repository":"tools","tag":"v2","isDefault":true}]`)
	var updated []instances.HarnessToolImage
	if second.Code != http.StatusOK || json.NewDecoder(second.Body).Decode(&updated) != nil || updated[0].ID != initial[0].ID {
		t.Fatalf("old-client save status=%d images=%#v body=%s", second.Code, updated, second.Body.String())
	}
	renameAndAdd := fmt.Sprintf(`[{"id":%q,"name":"Renamed","repository":"tools","tag":"v2","isDefault":true},{"name":"Default","repository":"new-tools","tag":"v1"}]`, initial[0].ID)
	combined := put(renameAndAdd)
	var combinedImages []instances.HarnessToolImage
	if combined.Code != http.StatusOK || json.NewDecoder(combined.Body).Decode(&combinedImages) != nil || len(combinedImages) < 2 {
		t.Fatalf("rename plus add status=%d body=%s images=%#v", combined.Code, combined.Body.String(), combinedImages)
	}
	var addedID string
	for _, image := range combinedImages {
		if image.Name == "Default" {
			addedID = image.ID
		}
	}
	if addedID == "" || addedID == initial[0].ID {
		t.Fatalf("new entry reused renamed ID: %#v", combinedImages)
	}
	if got := put(`[{"id":"unknown","name":"Other","repository":"tools","tag":"v1","isDefault":true}]`); got.Code != http.StatusBadRequest {
		t.Errorf("unknown ID status = %d, want 400", got.Code)
	}
	dup := fmt.Sprintf(`[{"id":%q,"name":"Default","repository":"tools","tag":"v2","isDefault":true},{"id":%q,"name":"Other","repository":"tools","tag":"v1"}]`, initial[0].ID, initial[0].ID)
	if got := put(dup); got.Code != http.StatusBadRequest {
		t.Errorf("duplicate ID status = %d, want 400", got.Code)
	}
}

func TestHarnessToolImageRemovalBlockedForFollowers(t *testing.T) {
	s := newCatalogTestServer(t)
	image := instances.HarnessToolImage{Name: "Default", Repository: "tools", Tag: "v1", IsDefault: true}
	if _, _, err := s.agentSettings.SetHarnessToolImages(context.Background(), []instances.HarnessToolImage{image}, nil); err != nil {
		t.Fatal(err)
	}
	images, _, err := s.agentSettings.GetHarnessToolImages(context.Background())
	if err != nil {
		t.Fatalf("catalog = %#v, error %v", images, err)
	}
	var defaultID string
	for _, entry := range images {
		if entry.Name == "Default" {
			defaultID = entry.ID
		}
	}
	if defaultID == "" {
		t.Fatalf("default catalog entry missing ID: %#v", images)
	}
	if err := s.store.Reserve(context.Background(), instances.StoredSpec{Name: "follower", ID: "abc123", Namespace: "hive-abc123", FollowedToolboxImageID: defaultID}, ""); err != nil {
		t.Fatal(err)
	}
	rec := doCatalogRequest(s, http.MethodPut, "/api/settings/harness-tool-images", []instances.HarnessToolImage{})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "1 agents still follow") || !strings.Contains(rec.Body.String(), "follower") {
		t.Fatalf("remove status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// ---------- Multiple capabilities written sequentially ----------

func TestFleetSettingsTwoCapabilitiesSequential(t *testing.T) {
	s := newCatalogTestServer(t)

	// PUT buildkit image.
	body1 := map[string]interface{}{
		"values": map[string]interface{}{
			"image": map[string]interface{}{
				"repository": "new-buildkit",
				"tag":        "v1",
			},
		},
	}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/buildkit/fleet-settings", body1)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT buildkit status = %d, body: %s", rec.Code, rec.Body.String())
	}

	// PUT browser image.
	body2 := map[string]interface{}{
		"values": map[string]interface{}{
			"image": map[string]interface{}{
				"repository": "new-browser",
				"tag":        "1",
			},
		},
	}
	rec = doCatalogRequest(s, "PUT", "/api/capabilities/browser/fleet-settings", body2)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT browser status = %d, body: %s", rec.Code, rec.Body.String())
	}

	// Verify buildkit still has new value.
	rec = doCatalogRequest(s, "GET", "/api/capabilities/buildkit/fleet-settings", nil)
	var resp instances.FleetSettingsResponse
	json.NewDecoder(rec.Body).Decode(&resp)
	img, _ := resp.Values["image"].(map[string]interface{})
	if img["repository"] != "new-buildkit" {
		t.Errorf("buildkit image = %v, want new-buildkit", img["repository"])
	}

	// Verify browser has new value.
	rec = doCatalogRequest(s, "GET", "/api/capabilities/browser/fleet-settings", nil)
	json.NewDecoder(rec.Body).Decode(&resp)
	img, _ = resp.Values["image"].(map[string]interface{})
	if img["repository"] != "new-browser" {
		t.Errorf("browser image = %v, want new-browser", img["repository"])
	}
}

// ---------- Compatibility and requires ----------

func TestCatalogCompatibility(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	for _, e := range entries {
		// All capabilities should have non-empty compatibility.
		if e.Compatibility == nil {
			t.Errorf("%s: compatibility is nil", e.ID)
			continue
		}
		if len(e.Compatibility.AgentTypes) == 0 {
			t.Errorf("%s: agentTypes is empty", e.ID)
		}
		if len(e.Compatibility.Modes) == 0 {
			t.Errorf("%s: modes is empty", e.ID)
		}
	}

	// Terminal should have builtInFor.
	for _, e := range entries {
		if e.ID == "terminal" {
			if len(e.Compatibility.BuiltInFor) == 0 {
				t.Error("terminal should have builtInFor")
			}
			if len(e.Compatibility.Modes) != 2 || e.Compatibility.Modes[0] != "persistent" || e.Compatibility.Modes[1] != "task" {
				t.Errorf("terminal modes = %v, want [persistent task]", e.Compatibility.Modes)
			}
		}
	}
}

func TestCatalogRequiresToolbox(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	wantToolbox := map[string]bool{
		"toolbox":          false,
		"terminal":         false,
		"browser":          true,
		"browser-headless": true,
		"buildkit":         true,
		"registry":         true,
		"code-server":      false,
		"k8s-awareness":    false,
		"k8s-sandbox":      true,
		"agenthive-access": true,
		"agenthive-docs":   true,
	}

	for _, e := range entries {
		if e.Requires == nil {
			t.Errorf("%s: requires is nil", e.ID)
			continue
		}
		if e.Requires.Toolbox != wantToolbox[e.ID] {
			t.Errorf("%s: requires.toolbox = %v, want %v", e.ID, e.Requires.Toolbox, wantToolbox[e.ID])
		}
		wantTools := map[string][]string{"browser": {"node"}, "browser-headless": {"node"}, "buildkit": {"buildctl"}, "k8s-sandbox": {"kubectl", "helm"}, "agenthive-access": {"curl", "jq"}, "agenthive-docs": {"curl", "jq"}}[e.ID]
		if !reflect.DeepEqual(e.Requires.Tools, wantTools) {
			t.Errorf("%s: requires.tools = %v, want %v", e.ID, e.Requires.Tools, wantTools)
		}
	}
}

// ---------- Settings schema ----------

func TestCatalogSettingsNotEmpty(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	var entries []instances.CapabilityInfo
	json.NewDecoder(rec.Body).Decode(&entries)

	// All capabilities should have settings (may be empty array, not null).
	for _, e := range entries {
		if e.Settings == nil {
			t.Errorf("%s: settings is nil, want []", e.ID)
		}
		if e.FleetSettings == nil {
			t.Errorf("%s: fleetSettings is nil, want []", e.ID)
		}
	}
}

// ---------- ETag / If-Match (issue #1355) ----------

func TestHarnessToolImageETagReturnedOnGET(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("GET should return ETag header")
	}
}

func TestHarnessToolImagePUTIfMatchStale(t *testing.T) {
	s := newCatalogTestServer(t)

	// GET to obtain ETag.
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	var images []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
		t.Fatal(err)
	}
	_ = rec.Header().Get("ETag")

	// PUT with stale If-Match.
	stale := "\"stale-etag\""
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", stale)
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusPreconditionFailed {
		t.Fatalf("PUT with stale If-Match status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
}

func TestHarnessToolImagePUTNoIfMatchSucceeds(t *testing.T) {
	s := newCatalogTestServer(t)

	// GET to obtain images.
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	var images []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
		t.Fatal(err)
	}

	// PUT without If-Match — should succeed.
	images[0].Tag = "changed"
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("PUT without If-Match status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
}

func TestHarnessToolImagePUTWildcardIfMatchSucceeds(t *testing.T) {
	s := newCatalogTestServer(t)

	// GET to obtain images.
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	var images []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
		t.Fatal(err)
	}

	// PUT with wildcard If-Match — should succeed.
	images[0].Tag = "changed"
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", "*")
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("PUT with * If-Match status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
}

func TestHarnessToolImagePUTReturnsNewETag(t *testing.T) {
	s := newCatalogTestServer(t)

	// GET to obtain images and ETag.
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	var images []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
		t.Fatal(err)
	}
	oldETag := rec.Header().Get("ETag")

	// PUT with matching If-Match.
	images[0].Tag = "changed"
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", oldETag)
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	newETag := rec2.Header().Get("ETag")
	if newETag == "" {
		t.Fatal("PUT should return new ETag header")
	}
	if newETag == oldETag {
		t.Fatal("PUT should return different ETag")
	}
}

func TestHarnessToolImageConcurrentChange(t *testing.T) {
	s := newCatalogTestServer(t)

	// GET to obtain images and ETag.
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	var images []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
		t.Fatal(err)
	}
	etag := rec.Header().Get("ETag")

	// Simulate another admin changing the catalog.
	images[0].Tag = "other-admin-change"
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("first PUT status = %d", rec2.Code)
	}

	// Now the first admin tries to save with the old ETag — should get 412.
	images[0].Tag = "first-admin-change"
	data, _ = json.Marshal(images)
	req = httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", etag)
	rec3 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec3, req)
	if rec3.Code != http.StatusPreconditionFailed {
		t.Fatalf("concurrent PUT status = %d, body = %s", rec3.Code, rec3.Body.String())
	}
}

// TestHarnessToolImagePUTETagMatchesNextGET verifies that the ETag returned
// by a successful PUT equals the ETag returned by the subsequent GET,
// confirming the client can use the PUT response ETag directly.
func TestHarnessToolImagePUTETagMatchesNextGET(t *testing.T) {
	s := newCatalogTestServer(t)

	// GET to obtain images and ETag.
	rec := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	var images []instances.HarnessToolImage
	if err := json.NewDecoder(rec.Body).Decode(&images); err != nil {
		t.Fatal(err)
	}
	oldETag := rec.Header().Get("ETag")

	// PUT with matching If-Match.
	images[0].Tag = "changed"
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", oldETag)
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	putETag := rec2.Header().Get("ETag")

	// GET again — ETag must match the PUT response ETag.
	rec3 := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec3.Code != http.StatusOK {
		t.Fatalf("second GET status = %d", rec3.Code)
	}
	getETag := rec3.Header().Get("ETag")
	if putETag != getETag {
		t.Fatalf("PUT ETag %q != GET ETag %q", putETag, getETag)
	}
}

// TestHarnessToolImagePUTETagMatchesNextGET_NoTools tests the same invariant
// for an entry that has no tools field (empty tools array).
func TestHarnessToolImagePUTETagMatchesNextGET_NoTools(t *testing.T) {
	s := newCatalogTestServer(t)

	// First set a catalog with an entry that has no tools.
	images := []instances.HarnessToolImage{{Name: "Minimal", Repository: "repo/minimal", Tag: "v1", IsDefault: true}}
	payload, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(payload)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("initial PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// GET to obtain ETag.
	rec2 := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec2.Code)
	}
	var current []instances.HarnessToolImage
	if err := json.NewDecoder(rec2.Body).Decode(&current); err != nil {
		t.Fatal(err)
	}
	etag := rec2.Header().Get("ETag")

	// PUT with matching If-Match, changing the tag.
	current[0].Tag = "v2"
	data, _ := json.Marshal(current)
	req = httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", etag)
	rec3 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec3, req)
	if rec3.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec3.Code, rec3.Body.String())
	}
	putETag := rec3.Header().Get("ETag")

	// GET again — ETag must match.
	rec4 := doCatalogRequest(s, http.MethodGet, "/api/settings/harness-tool-images", nil)
	if rec4.Code != http.StatusOK {
		t.Fatalf("second GET status = %d", rec4.Code)
	}
	getETag := rec4.Header().Get("ETag")
	if putETag != getETag {
		t.Fatalf("PUT ETag %q != GET ETag %q (no-tools entry)", putETag, getETag)
	}
}

// TestHarnessToolImageConcurrentChangeViaReactor uses a reactor on the fake
// k8s client to simulate a concurrent change between the handler's initial
// read and the ConfigMap update write. The reactor on the second GET of the
// ConfigMap (inside updateConfigMapDataWithError) returns a modified catalog,
// so the If-Match check inside the update callback sees a different catalog.
func TestHarnessToolImageConcurrentChangeViaReactor(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, "agenthive")

	agentSettings := instances.NewAgentSettingsStore(k8s, "agenthive")
	ctx := context.Background()

	for _, at := range instances.AllAgentTypes() {
		if err := agentSettings.Set(ctx, at, "default-repo", "default-tag"); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)
	srv := &Server{
		provisioner:   prov,
		agentSettings: agentSettings,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	srv.routes()

	// Seed initial catalog.
	images := []instances.HarnessToolImage{{Name: "Default", Repository: "repo/default", Tag: "v1", IsDefault: true}}
	data, _ := json.Marshal(images)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d", rec.Code)
	}

	// GET to obtain ETag.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/settings/harness-tool-images", nil)
	srv.mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec2.Code)
	}
	var current []instances.HarnessToolImage
	if err := json.NewDecoder(rec2.Body).Decode(&current); err != nil {
		t.Fatal(err)
	}
	etag := rec2.Header().Get("ETag")

	// Install a reactor that, on the second GET of the ConfigMap (the one
	// inside updateConfigMapDataWithError), returns a modified catalog.
	// The first GET is the handler's read; the second is inside the update.
	getCount := 0
	k8s.PrependReactor("get", "configmaps", func(action ktesting.Action) (bool, runtime.Object, error) {
		getCount++
		if getCount == 2 {
			// Second GET (inside updateConfigMapDataWithError): return
			// a concurrent version of the catalog.
			concurrentImages := []instances.HarnessToolImage{{Name: "Default", Repository: "repo/default", Tag: "v2-concurrent", IsDefault: true}}
			concurrentData, _ := json.Marshal(concurrentImages)
			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "agenthive-settings",
					Namespace:       "agenthive",
					ResourceVersion: "999",
				},
				Data: map[string]string{
					"harness.toolImages": string(concurrentData),
				},
			}
			return true, cm, nil
		}
		return false, nil, nil
	})

	// PUT with the original ETag — the handler's early If-Match check passes
	// (same catalog at read time), but the GET inside the update callback
	// returns a different catalog, so the callback's If-Match check fails.
	current[0].Tag = "v1-changed"
	data, _ = json.Marshal(current)
	req = httptest.NewRequest(http.MethodPut, "/api/settings/harness-tool-images", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", etag)
	rec3 := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec3, req)
	if rec3.Code != http.StatusPreconditionFailed {
		t.Fatalf("concurrent PUT (via reactor) status = %d, body = %s", rec3.Code, rec3.Body.String())

	}
}

func TestCapabilityCatalogReportsConfiguredDeliveryDefault(t *testing.T) {
	s := newCatalogTestServer(t)
	cfg := instances.DefaultConfig()
	cfg.DefaultToolsDeliveryMode = "image-volume"
	s.provisioner = instances.NewProvisioner(s.k8s, nil, nil, nil, s.store, nil, s.agentSettings, nil, cfg, nil)
	for _, path := range []string{"/api/capabilities", "/api/capabilities/toolbox"} {
		rec := doCatalogRequest(s, "GET", path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
		}
		var entries []instances.CapabilityInfo
		if strings.HasSuffix(path, "/toolbox") {
			var entry instances.CapabilityInfo
			if err := json.NewDecoder(rec.Body).Decode(&entry); err != nil {
				t.Fatal(err)
			}
			entries = []instances.CapabilityInfo{entry}
		} else if err := json.NewDecoder(rec.Body).Decode(&entries); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range entries {
			if entry.ID != "toolbox" {
				continue
			}
			for _, setting := range entry.Settings {
				if setting.Key == "delivery" {
					var got string
					if err := json.Unmarshal(setting.Default, &got); err != nil || got != "image-volume" {
						t.Fatalf("%s delivery default = %s, want image-volume", path, setting.Default)
					}
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("%s omitted toolbox delivery setting", path)
		}
	}
}
