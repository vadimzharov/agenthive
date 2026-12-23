package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

const rekeyTo = "jwt:https://idp.example.com#alice-sub"

// rekeyFixture gives local:alice one of everything -- an instance, a
// personal and a shared credential, a repository, a saved config and a
// legacy saved config with two metadata files -- and local:bob one
// instance, on an ownership test server with a saved-config store.
type rekeyFixture struct {
	*ownershipTestServer
	cfgDir   string
	personal *credentials.Credential
	shared   *credentials.Credential
	legacyID string
}

func newRekeyFixture(t *testing.T) *rekeyFixture {
	t.Helper()
	s := newOwnershipTestServer(t)
	cfgDir := t.TempDir()
	cfgs := instances.NewSavedConfigStore(cfgDir)
	s.provisioner = instances.NewProvisioner(s.k8s, nil, nil, nil, s.store, nil, nil, cfgs, instances.ProvisionerConfig{}, nil)
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}

	ctx := context.Background()
	alice := actor.WithRole(actor.With(ctx, "local:alice"), "admin")
	s.addInstance(t, "a1", "bcdfghjklmnp", "local:alice")
	s.addInstance(t, "b1", "qrstvwxz2456", "local:bob")
	personal, err := s.creds.Create(alice, credentials.CreateRequest{Name: "deploy", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "V"}})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := s.creds.Create(alice, credentials.CreateRequest{Name: "team", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.agentSettings.CreateRepository(alice, instances.SavedRepository{URL: "git@github.com:org/repo.git"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cfgs.Save(alice, "cfg1", instances.AgentOpenCode, "a1", "local:alice", strings.NewReader("tarball")); err != nil {
		t.Fatal(err)
	}
	// A config migrated from before IDs: <name>.json and <id>.json.
	legacyID := "zzzzzzzzzzzz"
	legacy, _ := json.Marshal(instances.SavedConfig{Name: "old", ID: legacyID, Owner: "local:alice", AgentType: instances.AgentOpenCode})
	for _, f := range []string{"old.json", legacyID + ".json"} {
		if err := os.WriteFile(filepath.Join(cfgDir, f), legacy, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &rekeyFixture{ownershipTestServer: s, cfgDir: cfgDir, personal: personal, shared: shared, legacyID: legacyID}
}

func (f *rekeyFixture) post(t *testing.T, body string) (int, map[string]json.RawMessage) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/owners/rekey", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	var out map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// ownedBy collects the names of everything owner owns, per kind.
func (f *rekeyFixture) ownedBy(t *testing.T, owner string) RekeyResult {
	t.Helper()
	ctx := context.Background()
	var r RekeyResult
	specs, err := f.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range specs {
		if sp.Owner == owner {
			r.Instances = append(r.Instances, sp.Name)
		}
	}
	creds, err := f.creds.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range creds {
		if c.Owner == owner {
			r.Credentials = append(r.Credentials, c.Name)
		}
	}
	repos, err := f.agentSettings.ListRepositories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, rp := range repos {
		if rp.Owner == owner {
			r.Repositories = append(r.Repositories, rp.URL)
		}
	}
	// Every metadata file, not List: both files of the legacy config
	// must move.
	entries, _ := os.ReadDir(f.cfgDir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, _ := os.ReadFile(filepath.Join(f.cfgDir, e.Name()))
		var c instances.SavedConfig
		if json.Unmarshal(raw, &c) == nil && c.Owner == owner {
			r.SavedConfigs = append(r.SavedConfigs, e.Name())
		}
	}
	return r
}

func TestRekeyOwnerMovesEverything(t *testing.T) {
	f := newRekeyFixture(t)
	before := f.ownedBy(t, "local:alice")

	code, out := f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`","dryRun":true}`)
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, out["error"])
	}
	var plan RekeyResult
	_ = json.Unmarshal(out["moved"], &plan)
	if len(plan.Instances) != 1 || len(plan.Credentials) != 2 || len(plan.Repositories) != 1 || len(plan.SavedConfigs) != 2 {
		t.Fatalf("dry-run plan = %+v", plan)
	}
	if got := f.ownedBy(t, rekeyTo); !got.empty() {
		t.Fatalf("dry run moved %+v", got)
	}

	code, out = f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`"}`)
	if code != http.StatusOK {
		t.Fatalf("rekey: %d %s", code, out["error"])
	}
	if left := f.ownedBy(t, "local:alice"); !left.empty() {
		t.Fatalf("still owned by local:alice: %+v", left)
	}
	after := f.ownedBy(t, rekeyTo)
	if len(after.Instances) != len(before.Instances) || len(after.Credentials) != len(before.Credentials) ||
		len(after.Repositories) != len(before.Repositories) || len(after.SavedConfigs) != len(before.SavedConfigs) {
		t.Fatalf("moved %+v, had %+v", after, before)
	}
	if bob := f.ownedBy(t, "local:bob"); len(bob.Instances) != 1 {
		t.Fatalf("local:bob's instance moved: %+v", bob)
	}

	// The new owner can use the moved objects by name: the personal
	// credential resolves for them, and the shared one stays shared.
	ctx := context.Background()
	if _, ok, err := f.creds.CredentialByNameForOwner(ctx, "deploy", rekeyTo); err != nil || !ok {
		t.Fatalf("personal credential not found for the new owner: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := f.creds.CredentialByNameForOwner(ctx, "deploy", "local:alice"); ok {
		t.Fatal("personal credential still resolves for local:alice")
	}
	if c, ok, _ := f.creds.CredentialByID(ctx, f.shared.ID); !ok || !c.Shared {
		t.Fatalf("shared credential lost its shared flag: %+v", c)
	}
	if _, err := f.store.Get(ctx, "a1"); err != nil {
		t.Fatalf("instance a1: %v", err)
	}
	// The record's and the name claim's owner labels move too.
	newKey := instances.OwnerKey(rekeyTo)
	if cr, err := f.store.GetCR(ctx, "bcdfghjklmnp"); err != nil || cr.Labels["agenthive.io/owner"] != newKey {
		t.Fatalf("CR owner label = %v (err %v), want %s", cr.Labels, err, newKey)
	}
	claims, _ := f.k8s.CoreV1().ConfigMaps(ownershipTestNS).List(ctx, metav1.ListOptions{LabelSelector: "agenthive.io/instance-id=bcdfghjklmnp"})
	for _, c := range claims.Items {
		if c.Labels["agenthive.io/owner"] != newKey {
			t.Fatalf("%s owner label = %q, want %s", c.Name, c.Labels["agenthive.io/owner"], newKey)
		}
	}

	// A second run finds nothing left to move.
	code, out = f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`"}`)
	var again RekeyResult
	_ = json.Unmarshal(out["moved"], &again)
	if code != http.StatusOK || !again.empty() {
		t.Fatalf("second run: %d %+v", code, again)
	}
}

func TestRekeyOwnerConflictMovesNothing(t *testing.T) {
	f := newRekeyFixture(t)
	// The target already has an instance and a personal credential with
	// the same names as local:alice's.
	f.addInstance(t, "a1", "cdfghjklmnpq", rekeyTo)
	if _, err := f.creds.Create(actor.With(context.Background(), rekeyTo), credentials.CreateRequest{Name: "deploy", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "V"}}); err != nil {
		t.Fatal(err)
	}
	before := f.ownedBy(t, "local:alice")

	code, out := f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`"}`)
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", code)
	}
	var conflicts RekeyResult
	_ = json.Unmarshal(out["conflicts"], &conflicts)
	if len(conflicts.Instances) != 1 || conflicts.Instances[0] != "a1" || len(conflicts.Credentials) != 1 || conflicts.Credentials[0] != "deploy" {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	after := f.ownedBy(t, "local:alice")
	if len(after.Instances) != len(before.Instances) || len(after.Credentials) != len(before.Credentials) ||
		len(after.Repositories) != len(before.Repositories) || len(after.SavedConfigs) != len(before.SavedConfigs) {
		t.Fatalf("a conflicting rekey moved something: before %+v, after %+v", before, after)
	}
}

func TestRekeyOwnerValidation(t *testing.T) {
	f := newRekeyFixture(t)
	for _, body := range []string{
		`{"from":"","to":"local:bob"}`,
		`{"from":"local:alice","to":"local:alice"}`,
		`{"from":"alice","to":"local:bob"}`,
		`{"from":"local:alice","to":"jwt:no-hash"}`,
	} {
		if code, _ := f.post(t, body); code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", body, code)
		}
	}
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Role: "user", Via: "local"}}
	f.authMode = AuthModeLocal
	if code, _ := f.post(t, `{"from":"local:alice","to":"local:bob"}`); code != http.StatusForbidden {
		t.Errorf("non-admin: status = %d, want 403", code)
	}
}

func TestListOwnersCountsAndSignIn(t *testing.T) {
	f := newRekeyFixture(t)
	f.authMode = AuthModeProxy
	f.proxyAuth = &JWTAuthenticator{}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/owners", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	var owners []OwnerSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &owners); err != nil {
		t.Fatal(err)
	}
	var alice *OwnerSummary
	for i := range owners {
		if owners[i].Subject == "local:alice" {
			alice = &owners[i]
		}
	}
	if alice == nil {
		t.Fatalf("local:alice missing from %+v", owners)
	}
	if alice.Instances != 1 || alice.Credentials != 2 || alice.Repositories != 1 || alice.SavedConfigs != 2 || alice.CanSignIn {
		t.Fatalf("local:alice = %+v, want 1/2/1/2 and canSignIn=false under proxy jwt", *alice)
	}
	if alice.AgentsUsed != 1 || alice.AgentLimit != nil {
		t.Fatalf("local:alice quota = used %d, limit %v; want 1 and unlimited", alice.AgentsUsed, alice.AgentLimit)
	}
	// After moving everything away, local:alice (known only from what it
	// owned) no longer appears.
	if code, out := f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`"}`); code != http.StatusOK {
		t.Fatalf("rekey: %d %s", code, out["error"])
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/owners", nil))
	if strings.Contains(rec.Body.String(), `"local:alice"`) {
		t.Fatalf("an identity that owns nothing and can't sign in is still listed: %s", rec.Body.String())
	}
	if !f.canSignIn(rekeyTo) {
		t.Fatal("a jwt subject should be able to sign in under proxy jwt")
	}
}

func TestListOwnersMarksAdmins(t *testing.T) {
	f := newRekeyFixture(t)
	f.authMode = AuthModeProxy
	f.proxyAuth = &JWTAuthenticator{}
	f.configuredAdminUsers = []string{"bob"}
	f.addInstance(t, "bob-agent", "bbgntt245678", "header:bob")
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/owners", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var owners []OwnerSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &owners); err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, o := range owners {
		roles[o.Subject] = o.Role
	}
	if got, ok := roles["header:bob"]; !ok || got != "admin" {
		t.Fatalf("header:bob role = %q (listed %v), want admin; owners %+v", got, ok, owners)
	}
	if got := roles["local:alice"]; got != "" {
		t.Fatalf("local:alice role = %q, want empty", got)
	}
}

func TestListOwnersReportsAuthNoneOwnerAsAdminAndUnlimited(t *testing.T) {
	f := newRekeyFixture(t)
	f.authMode = AuthModeNone
	f.addInstance(t, "none-owner-agent", "stuvwxz24567", "none:")
	zero := 0
	if err := f.agentSettings.SetAgentQuotaSettings(context.Background(), instances.AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/owners", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var owners []OwnerSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &owners); err != nil {
		t.Fatal(err)
	}
	for _, owner := range owners {
		if owner.Subject == "none:" {
			if owner.AgentsUsed != 1 || owner.AgentLimit != nil {
				t.Fatalf("none owner quota = used %d limit %v; want 1 and unlimited", owner.AgentsUsed, owner.AgentLimit)
			}
			return
		}
	}
	t.Fatalf("none: owner missing from response: %+v", owners)
}

func TestCanSignInCombinedLocalAndOIDCSubjects(t *testing.T) {
	s := newAuthTestServer()
	s.authMode = AuthModeOIDC
	s.localAuth = NewLocalAuthenticator(nil, "test", "users", []string{"alice"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	s.localAuth.parseAndStore(&corev1.Secret{Data: map[string][]byte{"htpasswd": []byte("alice:$2b$12$abcdefghijklmnopqrstuv1234567890123456789012345678901")}})
	s.oidcAuth = &OIDCAuthenticator{config: OIDCConfig{IssuerURL: "https://issuer.example"}}
	for _, tc := range []struct {
		subject string
		want    bool
	}{{"local:alice", true}, {"jwt:https://issuer.example#alice", true}, {"jwt:https://other.example#alice", false}} {
		if got := s.canSignIn(tc.subject); got != tc.want {
			t.Errorf("canSignIn(%q) = %v, want %v", tc.subject, got, tc.want)
		}
	}
}
