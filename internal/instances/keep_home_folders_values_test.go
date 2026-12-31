package instances

import "testing"

// The chart tests set the chart value themselves. This one starts from the
// agent's settings, so a list that doesn't reach the chart is noticed.
func TestKeepHomeFoldersReachThePod(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex, "pi"} {
		t.Run(string(agent), func(t *testing.T) {
			values := goldenValues(t, agent, "persistent", false, false, func(spec *StoredSpec) {
				spec.KeepHomeFolders = []string{".config", ".foo"}
			})
			container := findContainer(renderedAgentPod(t, values, "persistent"), "agent")
			if container == nil {
				t.Fatal("agent container missing")
			}
			got := map[string]string{}
			for _, mount := range container.VolumeMounts {
				if mount.Name == "data" {
					got[mount.MountPath] = mount.SubPath
				}
			}
			home := "/home/" + string(agent)
			for _, folder := range []string{".config", ".foo"} {
				if got[home+"/"+folder] != "home-keep/"+folder {
					t.Errorf("%s/%s is not kept; data mounts: %v", home, folder, got)
				}
			}
		})
	}
}
