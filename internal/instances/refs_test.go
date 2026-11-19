package instances

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

// fakeCredKinds is a CredentialReader that only answers CredentialKind.
type fakeCredKinds map[string]string

func (f fakeCredKinds) SSHMaterial(context.Context, string) (map[string]string, error) {
	return nil, nil
}
func (f fakeCredKinds) EnvMaterial(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (f fakeCredKinds) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return "", nil
}
func (f fakeCredKinds) CredentialKind(_ context.Context, name string) (string, error) {
	return f[name], nil
}

func TestValidateReferences(t *testing.T) {
	ctx := context.Background()
	skills := NewCustomSkillManager(fake.NewSimpleClientset(), "agenthive")
	if _, err := skills.Create(ctx, "lint", "lints", "body", SkillHiveDisplay{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{
		creds:        fakeCredKinds{"key": "ssh", "tok": "env", "ghcr": "registry"},
		customSkills: skills,
	}
	cases := []struct {
		name                string
		ssh                 string
		env, reg, skillRefs []string
		wantErr             string
	}{
		{"nothing attached", "", nil, nil, nil, ""},
		{"all present", "key", []string{"tok"}, []string{"ghcr"}, []string{"lint"}, ""},
		{"missing ssh", "gone", nil, nil, nil, `SSH credential "gone" does not exist`},
		{"missing env", "", []string{"tok", "gone"}, nil, nil, `env credential "gone" does not exist`},
		{"missing registry", "", nil, []string{"gone"}, nil, `registry credential "gone" does not exist`},
		{"missing skill", "", nil, nil, []string{"gone"}, `custom skill "gone" does not exist`},
		{"wrong kind", "tok", nil, nil, nil, `SSH credential "tok" is of kind env, not ssh`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := p.validateReferences(ctx, c.ssh, c.env, c.reg, c.skillRefs)
			if c.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("got %v, want error containing %q", err, c.wantErr)
			}
		})
	}
}

func TestReferenceUsage(t *testing.T) {
	u := referenceUsage([]StoredSpec{
		{Name: "b", SSHCredentialName: "key", EnvCredentialNames: []string{"tok"}, Repos: []RepoSpec{{URL: "git@github.com:o/r.git"}}},
		{Name: "a", SSHCredentialName: "key", EnvCredentialNames: []string{"tok", "tok"}, DockerConfigCredentialNames: []string{"ghcr"}},
		{Name: "c", RepoURL: " git@github.com:o/r/ "},
	})
	want := map[string][]string{"key": {"a", "b"}, "tok": {"a", "b"}, "ghcr": {"a"}}
	if !reflect.DeepEqual(u.Credentials, want) {
		t.Fatalf("credentials usage = %v, want %v", u.Credentials, want)
	}
	if got := u.RepoURLs[RepoURLKey("git@github.com:o/r")]; !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("repo usage = %v, want [b c]", got)
	}
}

func TestSkillsOutdatedIgnoresMissingSkills(t *testing.T) {
	spec := StoredSpec{
		CustomSkills:        []string{"kept", "changed", "gone"},
		AppliedCustomSkills: map[string]string{"kept": "h1", "changed": "old", "gone": "h3"},
	}
	library := map[string]string{"kept": "h1", "changed": "new"}
	if got := computeSkillsOutdated(spec, library); !reflect.DeepEqual(got, []string{"changed"}) {
		t.Fatalf("outdated = %v, want [changed]", got)
	}
}
