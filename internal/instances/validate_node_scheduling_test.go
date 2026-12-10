package instances

import (
	"strings"
	"testing"
)

func TestValidateNodeScheduling(t *testing.T) {
	seconds := int64(30)
	cases := []struct {
		name        string
		selector    map[string]string
		tolerations []Toleration
		wantErr     string
	}{
		{name: "valid qualified selector", selector: map[string]string{"example.com/pool": "gpu-1"}},
		{name: "invalid selector key", selector: map[string]string{"bad key": "x"}, wantErr: "nodeSelector key"},
		{name: "invalid selector value", selector: map[string]string{"pool": "bad value"}, wantErr: "value"},
		{name: "valid Equal toleration", tolerations: []Toleration{{Key: "dedicated", Operator: "Equal", Value: "agents", Effect: "NoSchedule"}}},
		{name: "invalid operator", tolerations: []Toleration{{Key: "x", Operator: "Other"}}, wantErr: "operator"},
		{name: "invalid effect", tolerations: []Toleration{{Key: "x", Operator: "Exists", Effect: "Bad"}}, wantErr: "effect"},
		{name: "Exists with value", tolerations: []Toleration{{Key: "x", Operator: "Exists", Value: "x"}}, wantErr: "value"},
		{name: "empty key requires Exists", tolerations: []Toleration{{Key: "", Operator: "Equal"}}, wantErr: "empty key"},
		{name: "empty key Exists valid", tolerations: []Toleration{{Operator: "Exists"}}},
		{name: "seconds requires NoExecute", tolerations: []Toleration{{Key: "x", Operator: "Exists", TolerationSeconds: &seconds}}, wantErr: "tolerationSeconds"},
		{name: "seconds with NoExecute valid", tolerations: []Toleration{{Key: "x", Operator: "Exists", Effect: "NoExecute", TolerationSeconds: &seconds}}},
		{name: "20 selectors valid", selector: map[string]string{}},
		{name: "21 selectors rejected", selector: map[string]string{}, wantErr: "maximum 20"},
		{name: "20 tolerations valid", tolerations: func() []Toleration {
			v := make([]Toleration, 20)
			for i := range v {
				v[i].Operator = "Exists"
			}
			return v
		}()},
		{name: "21 tolerations rejected", tolerations: func() []Toleration {
			v := make([]Toleration, 21)
			for i := range v {
				v[i].Operator = "Exists"
			}
			return v
		}(), wantErr: "maximum 20"},
	}
	for i := 0; i < 20; i++ {
		cases[11].selector["key"+string(rune('a'+i))] = "value"
	}
	for i := 0; i < 21; i++ {
		cases[12].selector["key"+string(rune('a'+i))] = "value"
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateNodeScheduling(tc.selector, tc.tolerations)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}
