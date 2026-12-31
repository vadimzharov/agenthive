package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

func TestKeepHomeFoldersChartMounts(t *testing.T) {
	values := baseValues()
	values["keepHomeFolders"] = []interface{}{".config", ".local"}
	var stateful appsv1.StatefulSet
	for _, manifest := range renderInstanceChart(t, values) {
		if strings.Contains(manifest, "kind: StatefulSet") {
			if err := yaml.Unmarshal([]byte(manifest), &stateful); err != nil {
				t.Fatal(err)
			}
		}
	}
	if stateful.Name == "" {
		t.Fatal("StatefulSet was not rendered")
	}
	var configMount, localMount, coverMount bool
	for _, mount := range stateful.Spec.Template.Spec.Containers[0].VolumeMounts {
		switch mount.MountPath {
		case "/home/opencode/.config":
			configMount = mount.Name == "data" && mount.SubPath == "home-keep/.config"
		case "/home/opencode/.local":
			localMount = mount.Name == "data" && mount.SubPath == "home-keep/.local"
		default:
			if mount.Name == "home-keep-cover" && mount.ReadOnly && strings.HasSuffix(mount.MountPath, "/home-keep") {
				coverMount = true
			}
		}
	}
	if !configMount || !localMount || !coverMount {
		t.Fatalf("retained mounts config=%t local=%t cover=%t", configMount, localMount, coverMount)
	}
	var coverVolume bool
	for _, volume := range stateful.Spec.Template.Spec.Volumes {
		if volume.Name == "home-keep-cover" && volume.EmptyDir != nil {
			coverVolume = true
		}
	}
	if !coverVolume {
		t.Fatal("home-keep-cover emptyDir was not rendered")
	}
	passwdInit := containerByName(stateful.Spec.Template.Spec, "passwd-init")
	if passwdInit == nil {
		t.Fatal("passwd-init was not rendered")
	}
	var dataMounted bool
	for _, mount := range passwdInit.VolumeMounts {
		if mount.Name == "data" && mount.MountPath == "/tmp/home-keep-data" {
			dataMounted = true
		}
	}
	if !dataMounted || !strings.Contains(passwdInit.Command[2], `mkdir -p "$DATA_ROOT/home-keep/.local/share"`) {
		t.Fatalf("passwd-init does not prepare retained data: mounts=%#v command=%s", passwdInit.VolumeMounts, passwdInit.Command[2])
	}
}

func TestKeepHomeFoldersChartAbsentWithoutListAndInTaskMode(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			values := baseValues()
			values["mode"] = mode
			if mode == "task" {
				values["keepHomeFolders"] = []interface{}{".config", ".local"}
			}
			var stateful *appsv1.StatefulSet
			var task *batchv1.Job
			for _, manifest := range renderInstanceChart(t, values) {
				if strings.Contains(manifest, "kind: StatefulSet") {
					stateful = &appsv1.StatefulSet{}
					if err := yaml.Unmarshal([]byte(manifest), stateful); err != nil {
						t.Fatal(err)
					}
				}
				if strings.Contains(manifest, "kind: Job") {
					task = &batchv1.Job{}
					if err := yaml.Unmarshal([]byte(manifest), task); err != nil {
						t.Fatal(err)
					}
				}
			}
			if mode == "persistent" && stateful != nil {
				for _, volume := range stateful.Spec.Template.Spec.Volumes {
					if volume.Name == "home-keep-cover" {
						t.Fatal("cover rendered without retained folders")
					}
				}
			}
			if mode == "task" && task != nil {
				for _, mount := range task.Spec.Template.Spec.Containers[0].VolumeMounts {
					if mount.Name == "home-keep-cover" || strings.HasPrefix(mount.SubPath, "home-keep/") {
						t.Fatalf("task job has retained mount: %#v", mount)
					}
				}
			}
		})
	}
}

func TestKeepHomeFoldersChartAllAgentTypes(t *testing.T) {
	for _, agentType := range []AgentType{AgentClaude, AgentCodex, AgentOpenCode, AgentType("pi")} {
		t.Run(string(agentType), func(t *testing.T) {
			agentValues, err := (&Provisioner{}).buildAgentValues(t.Context(), StoredSpec{AgentType: agentType, Mode: "persistent"})
			if err != nil {
				t.Fatal(err)
			}
			values := baseValues()
			values["agentType"] = string(agentType)
			values["agent"] = agentValues
			values["keepHomeFolders"] = []interface{}{".config", ".local"}
			var stateful appsv1.StatefulSet
			for _, manifest := range renderInstanceChart(t, values) {
				if strings.Contains(manifest, "kind: StatefulSet") {
					if err := yaml.Unmarshal([]byte(manifest), &stateful); err != nil {
						t.Fatal(err)
					}
				}
			}
			home := agentValues["user"].(map[string]interface{})["home"].(string)
			paths := agentValues["paths"].(map[string]interface{})
			kept := map[string]bool{}
			cover := false
			configReady, dataReady := false, false
			for _, mount := range stateful.Spec.Template.Spec.Containers[0].VolumeMounts {
				if mount.Name == "data" && mount.SubPath == "home-keep/.config" && mount.MountPath == home+"/.config" {
					kept[".config"] = true
				}
				if mount.Name == "data" && mount.SubPath == "home-keep/.local" && mount.MountPath == home+"/.local" {
					kept[".local"] = true
				}
				if mount.Name == "home-keep-cover" && mount.ReadOnly {
					cover = mount.MountPath == paths["data"].(string)+"/home-keep"
				}
				if mount.Name == "config" && mount.MountPath == paths["config"].(string) {
					configReady = true
				}
				if mount.Name == "data" && mount.MountPath == paths["data"].(string) {
					dataReady = true
				}
			}
			if !kept[".config"] || !kept[".local"] || !cover || !configReady || !dataReady {
				t.Fatalf("expected retained and configured mounts: kept=%v cover=%t config=%t data=%t", kept, cover, configReady, dataReady)
			}
			init := containerByName(stateful.Spec.Template.Spec, "passwd-init")
			if init == nil {
				t.Fatal("passwd-init missing")
			}
			for _, dir := range []string{".config", ".local/share", ".local/state", ".local/bin"} {
				if !strings.Contains(init.Command[2], `home-keep/`+dir) {
					t.Errorf("passwd-init does not prepare %s", dir)
				}
			}
		})
	}
}

func TestKeepHomeFoldersCustomDefinitionAndReadd(t *testing.T) {
	values := baseValues()
	agentValues, err := (&Provisioner{}).buildAgentValues(t.Context(), StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"})
	if err != nil {
		t.Fatal(err)
	}
	paths := agentValues["paths"].(map[string]interface{})
	paths["config"] = "/home/opencode/.config/custom/config"
	paths["data"] = "/home/opencode/.config/custom/data"
	paths["skills"] = "/home/opencode/.config/custom/skills"
	values["agent"] = agentValues
	values["keepHomeFolders"] = []interface{}{".config"}
	var mounted appsv1.StatefulSet
	for _, manifest := range renderInstanceChart(t, values) {
		if strings.Contains(manifest, "kind: StatefulSet") {
			if err := yaml.Unmarshal([]byte(manifest), &mounted); err != nil {
				t.Fatal(err)
			}
		}
	}
	var keepMount, parentInit bool
	for _, mount := range mounted.Spec.Template.Spec.Containers[0].VolumeMounts {
		keepMount = keepMount || (mount.Name == "data" && mount.MountPath == "/home/opencode/.config" && mount.SubPath == "home-keep/.config")
	}
	init := containerByName(mounted.Spec.Template.Spec, "passwd-init")
	if init != nil {
		parentInit = strings.Contains(init.Command[2], `mkdir -p "$DATA_ROOT/home-keep/.config/"'custom/config'`) && strings.Contains(init.Command[2], `mkdir -p "$DATA_ROOT/home-keep/.config/"'custom/data'`)
	}
	if !keepMount || !parentInit {
		t.Fatalf("custom managed nested paths were not prepared: keepMount=%t parentInit=%t", keepMount, parentInit)
	}

	values["keepHomeFolders"] = []interface{}{}
	var removed appsv1.StatefulSet
	for _, manifest := range renderInstanceChart(t, values) {
		if strings.Contains(manifest, "kind: StatefulSet") {
			if err := yaml.Unmarshal([]byte(manifest), &removed); err != nil {
				t.Fatal(err)
			}
		}
	}
	if mounted.Spec.Template.Spec.Volumes[0].Name == "" || removed.Spec.Template.Spec.Volumes[0].Name == "" {
		t.Fatal("missing rendered volumes")
	}
	var mountedData, removedData string
	for _, volume := range mounted.Spec.Template.Spec.Volumes {
		if volume.Name == "data" && volume.PersistentVolumeClaim != nil {
			mountedData = volume.PersistentVolumeClaim.ClaimName
		}
	}
	for _, volume := range removed.Spec.Template.Spec.Volumes {
		if volume.Name == "data" && volume.PersistentVolumeClaim != nil {
			removedData = volume.PersistentVolumeClaim.ClaimName
		}
	}
	if mountedData == "" || mountedData != removedData {
		t.Fatalf("removing folder changed data claim %q to %q", mountedData, removedData)
	}
	values["keepHomeFolders"] = []interface{}{".config"}
	var readded appsv1.StatefulSet
	for _, manifest := range renderInstanceChart(t, values) {
		if strings.Contains(manifest, "kind: StatefulSet") {
			if err := yaml.Unmarshal([]byte(manifest), &readded); err != nil {
				t.Fatal(err)
			}
		}
	}
	var restoredMount bool
	for _, mount := range readded.Spec.Template.Spec.Containers[0].VolumeMounts {
		restoredMount = restoredMount || (mount.Name == "data" && mount.SubPath == "home-keep/.config" && mount.MountPath == "/home/opencode/.config")
	}
	if !restoredMount {
		t.Fatal("re-adding the folder did not restore its data-volume mount")
	}
}

func TestPersistentAgentCLIPathDoesNotUseRetainedLocalBin(t *testing.T) {
	for _, agentType := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex, AgentType("pi")} {
		t.Run(string(agentType), func(t *testing.T) {
			agentValues, err := (&Provisioner{}).buildAgentValues(t.Context(), StoredSpec{AgentType: agentType, Mode: "persistent"})
			if err != nil {
				t.Fatal(err)
			}
			values := baseValues()
			values["agentType"] = string(agentType)
			values["agent"] = agentValues
			var stateful appsv1.StatefulSet
			for _, manifest := range renderInstanceChart(t, values) {
				if strings.Contains(manifest, "kind: StatefulSet") {
					if err := yaml.Unmarshal([]byte(manifest), &stateful); err != nil {
						t.Fatal(err)
					}
				}
			}
			agent := containerByName(stateful.Spec.Template.Spec, "agent")
			if agent == nil {
				t.Fatal("agent container was not rendered")
			}
			pathValue := ""
			for _, env := range agent.Env {
				if env.Name == "PATH" {
					pathValue = env.Value
				}
			}
			if strings.Contains(pathValue, "/.local/bin") {
				t.Fatalf("PATH unexpectedly includes retained local bin: %s", pathValue)
			}
			if cliBin, ok := agentValues["cliBin"].(string); ok && cliBin != "" && !strings.Contains(pathValue, cliBin) {
				t.Fatalf("AgentHive CLI bin %q missing from PATH %q", cliBin, pathValue)
			}
		})
	}
}
