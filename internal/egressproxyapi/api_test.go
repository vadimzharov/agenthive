package egressproxyapi

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
)

func TestSnapshotValidate(t *testing.T) {
	pod := func(ip, id string, part Part) Agent {
		return Agent{IP: netip.MustParseAddr(ip), AgentID: id, Part: part}
	}
	for name, tc := range map[string]struct {
		agents []Agent
		want   string
	}{
		"empty list":         {[]Agent{}, ""},
		"missing list":       {nil, "agents is missing"},
		"all parts":          {[]Agent{pod("10.0.0.1", "a", PartAgent), pod("10.0.0.2", "a", PartBuild), pod("fd00::1", "a", PartSandbox)}, ""},
		"same address twice": {[]Agent{pod("10.0.0.1", "a", PartAgent), pod("10.0.0.1", "b", PartAgent)}, "listed twice"},
		"no address":         {[]Agent{{AgentID: "a", Part: PartAgent}}, "not a pod address"},
		"loopback":           {[]Agent{pod("127.0.0.1", "a", PartAgent)}, "not a pod address"},
		"IPv4 in IPv6":       {[]Agent{pod("::ffff:10.0.0.1", "a", PartAgent)}, "not a pod address"},
		"zone":               {[]Agent{pod("fe80::1%eth0", "a", PartAgent)}, "not a pod address"},
		"no agent ID":        {[]Agent{pod("10.0.0.1", "", PartAgent)}, "agentId is missing"},
		"unknown part":       {[]Agent{pod("10.0.0.1", "a", "browser")}, "unknown part"},
	} {
		t.Run(name, func(t *testing.T) {
			err := Snapshot{Agents: tc.agents}.Validate()
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// The JSON on the wire must not change by accident: during an upgrade, an old
// proxy pod gets snapshots from a new AgentHive.
func TestSnapshotJSON(t *testing.T) {
	const wire = `{"agents":[{"ip":"10.0.0.1","agentId":"abc","part":"build"}]}`
	got, err := json.Marshal(Snapshot{Agents: []Agent{{IP: netip.MustParseAddr("10.0.0.1"), AgentID: "abc", Part: PartBuild}}})
	if err != nil || string(got) != wire {
		t.Fatalf("got %s, %v; want %s", got, err, wire)
	}
	var s Snapshot
	if err := json.Unmarshal([]byte(wire), &s); err != nil || s.Validate() != nil || s.Agents[0].AgentID != "abc" {
		t.Fatalf("decode: %+v, %v", s, err)
	}
}
