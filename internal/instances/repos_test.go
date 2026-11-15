package instances

import "testing"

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
