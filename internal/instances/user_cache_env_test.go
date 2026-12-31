package instances

import (
	"context"
	"strings"
	"testing"
)

// fakeEnvCreds is fakeCredKinds with env credentials that have keys.
type fakeEnvCreds struct {
	fakeCredKinds
	keys map[string][]string
}

func (f fakeEnvCreds) CredentialByID(_ context.Context, id string) (CredentialMetadata, bool, error) {
	keys, ok := f.keys[id]
	return CredentialMetadata{ID: id, Name: id, Kind: "env", EnvKeys: keys}, ok, nil
}

// Agents that set GOPATH themselves worked before the definitions got the
// cache variables, so their next edit must not be rejected.
func TestUserCacheEnv(t *testing.T) {
	ctx := context.Background()
	creds := fakeEnvCreds{keys: map[string][]string{
		"envcred": {"GOPATH", "TOKEN"},
		"managed": {"GIT_CONFIG_GLOBAL"},
	}}
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex, "pi"} {
		for _, tc := range []struct {
			name       string
			env        []EnvVar
			credential []string
			wantOwn    string // the definition's GOPATH is left out
			wantErr    string
		}{
			{name: "default"},
			{name: "variable", env: []EnvVar{{Name: "GOPATH", Value: "/workspace/go"}}, wantOwn: "GOPATH"},
			{name: "credential", credential: []string{"envcred"}, wantOwn: "GOPATH"},
			{name: "managed name still rejected", credential: []string{"managed"}, wantErr: "GIT_CONFIG_GLOBAL"},
		} {
			t.Run(string(agent)+"/"+tc.name, func(t *testing.T) {
				p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
				p.creds = creds
				spec := StoredSpec{ID: "bcdfghjklmnp", Name: "dev", Namespace: "hive-bcdfghjklmnp", AgentType: agent, Mode: "persistent", WorkloadName: string(agent) + "-01", Env: tc.env, EnvCredentialIDs: tc.credential}
				err := p.validateAgentEnvNames(ctx, spec)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Fatalf("error = %v, want one naming %s", err, tc.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				values, err := p.buildAgentValues(ctx, spec)
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]bool{}
				for _, env := range values["env"].([]map[string]string) {
					got[env["name"]] = true
				}
				for name := range cacheEnvNames {
					if got[name] != (name != tc.wantOwn) {
						t.Errorf("definition sets %s = %t, want %t", name, got[name], name != tc.wantOwn)
					}
				}
			})
		}
	}
}
