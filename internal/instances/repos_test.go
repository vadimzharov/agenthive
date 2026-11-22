package instances

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestValidateSSHRepoURL(t *testing.T) {
	ok := []string{
		"git@github.com:org/repo.git",
		"git@github.com:org/repo",
		"ssh://git@github.com/org/repo.git",
		"ssh://git@gitlab.example.com:2222/group/sub/repo",
		"ssh://host/repo",
	}
	bad := []string{
		"", "https://github.com/org/repo.git", "http://x/y", "git://x/y",
		"file:///tmp/repo", "/tmp/repo", "./repo", "github.com:org/repo",
		"ssh://", "ssh://host/", "-oProxyCommand=x@h:p", "git@h:a b",
	}
	for _, u := range ok {
		if err := ValidateSSHRepoURL(u); err != nil {
			t.Errorf("%q: unexpected error %v", u, err)
		}
	}
	for _, u := range bad {
		if err := ValidateSSHRepoURL(u); err == nil {
			t.Errorf("%q: expected rejection", u)
		}
	}
}

func TestRepoDirName(t *testing.T) {
	cases := map[string]string{
		"git@github.com:org/repo.git":           "repo",
		"git@github.com:repo":                   "repo",
		"ssh://git@h:22/a/b/api.git":            "api",
		"ssh://git@h/a/b/api/":                  "api",
		"git@github.com:org/my.dotted.repo.git": "my.dotted.repo",
	}
	for in, want := range cases {
		if got := RepoDirName(in); got != want {
			t.Errorf("RepoDirName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateClonePlan(t *testing.T) {
	one := []RepoSpec{{URL: "git@github.com:org-a/api.git"}}
	two := []RepoSpec{{URL: "git@github.com:org-a/api.git"}, {URL: "git@github.com:org-b/web.git", Ref: "dev"}}
	clash := []RepoSpec{{URL: "git@github.com:org-a/api.git"}, {URL: "git@github.com:org-b/api.git"}}
	dup := []RepoSpec{{URL: "git@github.com:org-a/api.git"}, {URL: "git@github.com:org-a/api"}}

	if err := validateClonePlan(nil, false, ""); err != nil {
		t.Errorf("no repos: %v", err)
	}
	if err := validateClonePlan(one, false, ""); err == nil {
		t.Error("missing ssh credential should be rejected")
	}
	if err := validateClonePlan(one, false, "key"); err != nil {
		t.Errorf("one: %v", err)
	}
	if err := validateClonePlan(two, false, "key"); err != nil {
		t.Errorf("two: %v", err)
	}
	if err := validateClonePlan(clash, false, "key"); err == nil {
		t.Error("dir clash should be rejected")
	}
	if err := validateClonePlan(dup, false, "key"); err == nil {
		t.Error("duplicate URL should be rejected")
	}
	if err := validateClonePlan([]RepoSpec{{URL: "https://github.com/a/b"}}, false, "key"); err == nil {
		t.Error("https should be rejected")
	}
	if err := validateClonePlan([]RepoSpec{{URL: "git@h:a/b", Ref: "--upload-pack=x"}}, false, "key"); err == nil {
		t.Error("option-like ref should be rejected")
	}

	if p := planClone(one, false); p[0].Dir != "" || p[0].Path != "/workspace" {
		t.Errorf("one root: %+v", p)
	}
	if p := planClone(one, true); p[0].Dir != "api" || p[0].Path != "/workspace/api" {
		t.Errorf("one subdir: %+v", p)
	}
	if p := planClone(two, false); p[0].Dir != "api" || p[1].Dir != "web" || p[1].Ref != "dev" {
		t.Errorf("two: %+v", p)
	}
}

func TestRepositoryDuplicateScope(t *testing.T) {
	repos := []SavedRepository{
		{ID: "alice", URL: "git@github.com:org/repo.git", Owner: "local:alice"},
		{ID: "shared", URL: "git@github.com:org/common.git", Owner: "local:bob", Shared: true},
	}
	if err := checkDuplicateRepoURL(repos, SavedRepository{URL: "git@github.com:org/repo", Owner: "local:bob"}, ""); err != nil {
		t.Fatalf("same URL for different personal owner should be allowed: %v", err)
	}
	if err := checkDuplicateRepoURL(repos, SavedRepository{URL: "git@github.com:org/repo", Owner: "local:alice"}, ""); err == nil {
		t.Fatal("same URL for same personal owner should be rejected")
	}
	if err := checkDuplicateRepoURL(repos, SavedRepository{URL: "git@github.com:org/common", Owner: "local:alice", Shared: true}, ""); err == nil {
		t.Fatal("duplicate shared URL should be rejected")
	}
	if err := checkDuplicateRepoURL(repos, SavedRepository{URL: "git@github.com:org/common", Owner: "local:alice"}, ""); err != nil {
		t.Fatalf("personal URL matching a shared URL should be allowed: %v", err)
	}
}

func TestSavedRepositoryOwnershipAndSharing(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewAgentSettingsStore(client, "ns")
	alice := WithActor(ctx, "local:alice")
	bob := WithActor(ctx, "local:bob")

	created, err := store.CreateRepository(alice, SavedRepository{URL: "git@github.com:org/repo.git"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Owner != "local:alice" {
		t.Fatalf("owner = %q, want local:alice", created.Owner)
	}
	bobsRepo, err := store.CreateRepository(bob, SavedRepository{URL: "git@github.com:org/repo"})
	if err != nil {
		t.Fatalf("different owners should be able to save the same URL: %v", err)
	}
	alicesOtherRepo, err := store.CreateRepository(alice, SavedRepository{URL: "git@github.com:org/other.git"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateRepository(alice, alicesOtherRepo.ID, SavedRepository{URL: "git@github.com:org/repo"}); err == nil {
		t.Fatal("update to a duplicate URL for the same owner should be rejected")
	}
	if _, err := store.UpdateRepository(bob, bobsRepo.ID, SavedRepository{URL: "git@github.com:org/repo"}); err != nil {
		t.Fatalf("update with same URL owned by another user should be allowed: %v", err)
	}
	if _, err := store.ShareRepository(bob, created.ID, true); err != ErrRepositoryNotOwner {
		t.Fatalf("share by non-owner error = %v, want %v", err, ErrRepositoryNotOwner)
	}
	if _, err := store.ShareRepository(alice, created.ID, true); err != nil {
		t.Fatalf("share by owner: %v", err)
	}
	otherRepo, err := store.CreateRepository(bob, SavedRepository{URL: "git@github.com:org/other.git"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ShareRepository(bob, otherRepo.ID, true); err != nil {
		t.Fatalf("share distinct URL by owner: %v", err)
	}
	if _, err := store.ShareRepository(bob, otherRepo.ID, false); err != nil {
		t.Fatalf("unshare by owner: %v", err)
	}
	visible, err := store.ListRepositoriesForOwner(bob, "local:bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 3 {
		t.Fatalf("visible repository count = %d, want 3", len(visible))
	}
}

func TestMigrateRepositoryOwnersIdempotent(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{savedRepositoriesKey: `[{"id":"legacy","url":"git@github.com:org/repo.git"},{"id":"owned","url":"git@github.com:org/owned.git","owner":"local:alice"}]`},
	})
	store := NewAgentSettingsStore(client, "ns")
	if err := store.MigrateRepositoryOwners(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateRepositoryOwners(ctx); err != nil {
		t.Fatal(err)
	}
	repos, err := store.ListRepositories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if repos[0].Owner != "none:" || repos[0].Shared || repos[1].Owner != "local:alice" {
		t.Fatalf("repositories after migration = %+v", repos)
	}
	bob := WithActor(ctx, "local:bob")
	visible, err := store.ListRepositoriesForOwner(bob, "local:bob")
	if err != nil || len(visible) != 0 {
		t.Fatalf("unshared legacy repositories should not be visible to users = %+v, err = %v", visible, err)
	}
	admin := actor.WithRole(actor.With(ctx, "local:admin"), "admin")
	if _, err := store.ShareRepository(admin, "legacy", false); err != nil {
		t.Fatalf("admin could not change sharing on migrated repository: %v", err)
	}
}

func TestCloneReposLegacy(t *testing.T) {
	s := StoredSpec{RepoURL: "https://github.com/a/b", RepoRef: "main"}
	v := cloneRepoValues(s)
	if v["enabled"] != true {
		t.Fatalf("legacy spec must keep cloneRepo.enabled: %+v", v)
	}
	if v := cloneRepoValues(StoredSpec{}); v["enabled"] != false {
		t.Fatalf("empty spec: %+v", v)
	}
}

// Issue #275: repositories move to a new owner subject in one update; a
// URL the target already has blocks the move; any admin may unshare.
func TestRekeyRepositoryOwnerAndAdminUnshare(t *testing.T) {
	store := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	alice := actor.WithRole(actor.With(context.Background(), "local:alice"), "admin")
	to := "jwt:https://idp.example.com#alice"
	a, err := store.CreateRepository(alice, SavedRepository{URL: "git@github.com:org/a.git"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.CreateRepository(alice, SavedRepository{URL: "git@github.com:org/b.git"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ShareRepository(alice, b.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRepository(actor.With(context.Background(), to), SavedRepository{URL: "git@github.com:org/a.git"}); err != nil {
		t.Fatal(err)
	}
	_, conflicts, err := store.RekeyRepositoryOwner(context.Background(), "local:alice", to, false)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("clash: conflicts=%v err=%v", conflicts, err)
	}
	repos, _ := store.ListRepositories(context.Background())
	for _, r := range repos {
		if r.ID == b.ID && r.Owner != "local:alice" {
			t.Fatalf("a clashing move still moved %s", r.URL)
		}
	}

	// Without the clash both move, and the shared one stays shared.
	if err := store.DeleteRepository(context.Background(), func() string {
		for _, r := range repos {
			if r.Owner == to {
				return r.ID
			}
		}
		return ""
	}()); err != nil {
		t.Fatal(err)
	}
	moved, conflicts, err := store.RekeyRepositoryOwner(context.Background(), "local:alice", to, false)
	if err != nil || len(moved) != 2 || len(conflicts) != 0 {
		t.Fatalf("moved=%v conflicts=%v err=%v", moved, conflicts, err)
	}
	mine, _ := store.ListRepositoriesForOwner(context.Background(), to)
	if len(mine) != 2 {
		t.Fatalf("new owner sees %d repositories, want 2", len(mine))
	}

	// Another admin can unshare b, but not share a (someone else's).
	other := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	if r, err := store.ShareRepository(other, b.ID, false); err != nil || r.Shared {
		t.Fatalf("admin unshare: %+v %v", r, err)
	}
	if _, err := store.ShareRepository(other, a.ID, true); err != ErrRepositoryNotOwner {
		t.Fatalf("admin sharing another user's repository: err=%v", err)
	}
}
