package instances

import "testing"

func TestValidateCustomEnv(t *testing.T) {
	valid := []EnvVar{{Name: "FOO_1", Value: "$(HOME)"}}
	if err := validateCustomEnv(valid); err != nil {
		t.Fatal(err)
	}
	cases := [][]EnvVar{
		{{Name: "bad-name", Value: "x"}},
		{{Name: "AGENTHIVE_USER", Value: "x"}},
		{{Name: "FOO", Value: "1"}, {Name: "FOO", Value: "2"}},
		{{Name: "BIG", Value: string(make([]byte, 4097))}},
	}
	many := make([]EnvVar, 11)
	for i := range many {
		many[i] = EnvVar{Name: "V", Value: ""}
	}
	cases = append(cases, many)
	for i, vars := range cases {
		if err := validateCustomEnv(vars); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestEscapedEnvValues(t *testing.T) {
	got := escapedEnvValues([]EnvVar{{Name: "X", Value: "$(HOME) $(HOME)"}})
	if got[0]["value"] != "$$(HOME) $$(HOME)" {
		t.Fatalf("escaped value = %q", got[0]["value"])
	}
}
