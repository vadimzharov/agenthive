package instances

import (
	"encoding/json"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// specToCR converts a StoredSpec into the AgentInstance that stores it
// (issue #139). The fields AgentHive writes as observed state go to status.
// TaskOutput goes to neither: it's kept in its own ConfigMap (see
// taskOutputName), so CR reads stay small.
//
// The legacy single-repo fields (RepoURL/RepoRef) are folded into Repos,
// the same normalization Create already applies to new requests.
// The capabilities map and flat fields are both written (dual-write).
func specToCR(spec StoredSpec, namespace string) *v1alpha1.AgentInstance {
	// Normalize so the map and flat fields agree before writing.
	normalizeCapabilities(&spec)

	repos := make([]v1alpha1.RepoSpec, 0, len(spec.Repos))
	for _, r := range spec.cloneRepos() {
		repos = append(repos, v1alpha1.RepoSpec{URL: r.URL, Ref: r.Ref})
	}
	if len(repos) == 0 {
		repos = nil
	}

	capabilities := storedSpecCapabilitiesToCR(spec.Capabilities)

	cr := &v1alpha1.AgentInstance{
		TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      spec.ID,
			Namespace: namespace,
			Labels:    recordLabels(spec),
		},
		Spec: v1alpha1.AgentInstanceSpec{
			Name:                        spec.Name,
			ID:                          spec.ID,
			Namespace:                   spec.Namespace,
			AgentType:                   string(spec.AgentType),
			Owner:                       spec.Owner,
			Stopped:                     spec.Stopped,
			Mode:                        spec.Mode,
			WorkloadName:                spec.WorkloadName,
			RuntimeClassName:            spec.RuntimeClassName,
			ImageRepository:             spec.ImageRepository,
			ImageTag:                    spec.ImageTag,
			ToolsImageRepository:        spec.ToolsImageRepository,
			ToolsImageTag:               spec.ToolsImageTag,
			ToolsDeliveryMode:           spec.ToolsDeliveryMode,
			ToolboxDisabled:             spec.ToolboxDisabled,
			StorageConfigSize:           spec.StorageConfigSize,
			StorageDataSize:             spec.StorageDataSize,
			StorageWorkspaceSize:        spec.StorageWorkspaceSize,
			StorageClassName:            spec.StorageClassName,
			VolumeRetentionPolicy:       spec.VolumeRetentionPolicy,
			OpencodeConfigJSON:          spec.OpencodeConfigJSON,
			LLMBaseURL:                  spec.LLMBaseURL,
			LLMModels:                   spec.LLMModels,
			LLMSetDefault:               spec.LLMSetDefault,
			IngressHost:                 spec.IngressHost,
			CodeServerEnabled:           spec.CodeServerEnabled,
			CodeServerHost:              spec.CodeServerHost,
			BrowserEnabled:              spec.BrowserEnabled,
			BrowserHost:                 spec.BrowserHost,
			BrowserHeadlessEnabled:      spec.BrowserHeadlessEnabled,
			OpencodeTerminalEnabled:     spec.OpencodeTerminalEnabled,
			OpencodeTerminalHost:        spec.OpencodeTerminalHost,
			BuildkitEnabled:             spec.BuildkitEnabled,
			RegistryEnabled:             spec.RegistryEnabled,
			K8sSandboxEnabled:           spec.K8sSandboxEnabled,
			K8sAwarenessEnabled:         spec.K8sAwarenessEnabled,
			Capabilities:                capabilities,
			Repos:                       repos,
			CloneIntoSubdir:             spec.CloneIntoSubdir,
			RestoredConfigFrom:          spec.RestoredConfigFrom,
			RestoredConfigFromID:        spec.RestoredConfigFromID,
			ResourceRequestsCPU:         spec.ResourceRequestsCPU,
			ResourceRequestsMemory:      spec.ResourceRequestsMemory,
			ResourceLimitsMemory:        spec.ResourceLimitsMemory,
			SSHCredentialName:           spec.SSHCredentialName,
			SSHCredentialID:             spec.SSHCredentialID,
			EnvCredentialNames:          spec.EnvCredentialNames,
			EnvCredentialIDs:            spec.EnvCredentialIDs,
			FileCredentialNames:         spec.FileCredentialNames,
			FileCredentialIDs:           spec.FileCredentialIDs,
			Env:                         envVarsToCR(spec.Env),
			DockerConfigCredentialNames: spec.DockerConfigCredentialNames,
			DockerConfigCredentialIDs:   spec.DockerConfigCredentialIDs,
			CustomSkills:                spec.CustomSkills,
			TaskInstructions:            spec.TaskInstructions,
			TaskRun:                     spec.TaskRun,
		},
		Status: v1alpha1.AgentInstanceStatus{
			Tasks:               taskRecordsToCR(spec.TaskRecords),
			Provisioning:        spec.Provisioning,
			SandboxNamespace:    spec.K8sSandboxNamespace,
			AppliedCustomSkills: spec.AppliedCustomSkills,
			Capabilities:        spec.CapabilitiesStatus,
			CreatedAt:           metaTime(spec.CreatedAt),
			UpdatedAt:           metaTime(spec.UpdatedAt),
			TaskStatus:          spec.TaskStatus,
		},
	}
	if active := activeTask(spec.TaskRecords); active != nil {
		cr.Status.ActiveTask = &v1alpha1.AgentActiveTask{ID: active.ID, Status: active.Status, StartedAt: metaTimePtr(active.StartedAt), Preview: active.Preview, QueuedCount: active.QueuedCount}
	}
	if spec.DeletionProtection {
		cr.Annotations = map[string]string{deletionProtectionAnnotation: "true"}
	}
	if spec.TaskStartedAt != nil {
		cr.Status.TaskStartedAt = metaTime(*spec.TaskStartedAt)
	}
	if spec.TaskCompletedAt != nil {
		cr.Status.TaskCompletedAt = metaTime(*spec.TaskCompletedAt)
	}
	return cr
}

func storedSpecCapabilitiesToCR(m map[string]json.RawMessage) map[string]apiextensionsv1.JSON {
	if m == nil {
		return nil
	}
	out := make(map[string]apiextensionsv1.JSON, len(m))
	for k, v := range m {
		out[k] = apiextensionsv1.JSON{Raw: append([]byte(nil), v...)}
	}
	return out
}

// crToSpec is specToCR's inverse. TaskOutput is filled in separately by
// the Store from the task-output ConfigMap.
func crToSpec(cr *v1alpha1.AgentInstance) StoredSpec {
	s := cr.Spec
	st := cr.Status
	var repos []RepoSpec
	for _, r := range s.Repos {
		repos = append(repos, RepoSpec{URL: r.URL, Ref: r.Ref})
	}

	capabilities := crCapabilitiesToStoredSpec(s.Capabilities)

	spec := StoredSpec{
		DeletionProtection:          cr.Annotations[deletionProtectionAnnotation] == "true",
		Name:                        s.Name,
		ID:                          s.ID,
		Namespace:                   s.Namespace,
		Provisioning:                st.Provisioning,
		AgentType:                   AgentType(s.AgentType),
		Owner:                       s.Owner,
		Stopped:                     s.Stopped,
		WorkloadName:                s.WorkloadName,
		RuntimeClassName:            s.RuntimeClassName,
		ImageRepository:             s.ImageRepository,
		ImageTag:                    s.ImageTag,
		ToolsImageRepository:        s.ToolsImageRepository,
		ToolsImageTag:               s.ToolsImageTag,
		ToolsDeliveryMode:           s.ToolsDeliveryMode,
		ToolboxDisabled:             s.ToolboxDisabled,
		StorageConfigSize:           s.StorageConfigSize,
		StorageDataSize:             s.StorageDataSize,
		StorageWorkspaceSize:        s.StorageWorkspaceSize,
		StorageClassName:            s.StorageClassName,
		VolumeRetentionPolicy:       s.VolumeRetentionPolicy,
		OpencodeConfigJSON:          s.OpencodeConfigJSON,
		LLMBaseURL:                  s.LLMBaseURL,
		LLMModels:                   s.LLMModels,
		LLMSetDefault:               s.LLMSetDefault,
		IngressHost:                 s.IngressHost,
		CodeServerEnabled:           s.CodeServerEnabled,
		CodeServerHost:              s.CodeServerHost,
		BrowserEnabled:              s.BrowserEnabled,
		BrowserHost:                 s.BrowserHost,
		BrowserHeadlessEnabled:      s.BrowserHeadlessEnabled,
		OpencodeTerminalEnabled:     s.OpencodeTerminalEnabled,
		OpencodeTerminalHost:        s.OpencodeTerminalHost,
		BuildkitEnabled:             s.BuildkitEnabled,
		RegistryEnabled:             s.RegistryEnabled,
		K8sSandboxEnabled:           s.K8sSandboxEnabled,
		K8sSandboxNamespace:         st.SandboxNamespace,
		K8sAwarenessEnabled:         s.K8sAwarenessEnabled,
		Capabilities:                capabilities,
		CapabilitiesStatus:          st.Capabilities,
		Repos:                       repos,
		CloneIntoSubdir:             s.CloneIntoSubdir,
		RestoredConfigFrom:          s.RestoredConfigFrom,
		RestoredConfigFromID:        s.RestoredConfigFromID,
		ResourceRequestsCPU:         s.ResourceRequestsCPU,
		ResourceRequestsMemory:      s.ResourceRequestsMemory,
		ResourceLimitsMemory:        s.ResourceLimitsMemory,
		SSHCredentialName:           s.SSHCredentialName,
		SSHCredentialID:             s.SSHCredentialID,
		EnvCredentialNames:          s.EnvCredentialNames,
		EnvCredentialIDs:            s.EnvCredentialIDs,
		FileCredentialNames:         s.FileCredentialNames,
		FileCredentialIDs:           s.FileCredentialIDs,
		Env:                         envVarsFromCR(s.Env),
		DockerConfigCredentialNames: s.DockerConfigCredentialNames,
		DockerConfigCredentialIDs:   s.DockerConfigCredentialIDs,
		CustomSkills:                s.CustomSkills,
		TaskRun:                     s.TaskRun,
		AppliedCustomSkills:         st.AppliedCustomSkills,
		Mode:                        s.Mode,
		TaskInstructions:            s.TaskInstructions,
		TaskStatus:                  st.TaskStatus,
		TaskRecords:                 taskRecordsFromCR(st.Tasks),
		ReconcileError:              st.ReconcileError,
		Deleting:                    cr.DeletionTimestamp != nil,
		RequestID:                   cr.Annotations[requestAnnotation],
		ObservedRequest:             st.ObservedRequest,
		WorkloadPhase:               st.WorkloadPhase,
		WorkloadMessage:             st.WorkloadMessage,
		Steps:                       st.Steps,
		StepsRequest:                st.StepsRequest,
		Conditions:                  st.Conditions,
		HostConflicts:               st.HostConflicts,
		RenderedWithCR:              st.RenderedWith,
		BuildkitCertExpiresCR:       st.BuildkitCertExpires,
		BuildkitIsolationCR:         st.BuildkitIsolation,
		ObservedTaskRun:             st.ObservedTaskRun,
	}
	// Normalize so flat fields agree with the map.
	normalizeCapabilities(&spec)
	for _, r := range st.ReplacedStuckPods {
		spec.ReplacedStuckPods = append(spec.ReplacedStuckPods, StuckPodReplacement{Pod: r.Pod, Reason: r.Reason})
	}
	// status.createdAt is the instance's creation time (records migrated
	// from ConfigMaps by v0.4.0 keep their original one there); fall back
	// to the object's own.
	if st.CreatedAt != nil {
		spec.CreatedAt = st.CreatedAt.Time
	} else {
		spec.CreatedAt = cr.CreationTimestamp.Time
	}
	if st.UpdatedAt != nil {
		spec.UpdatedAt = st.UpdatedAt.Time
	}
	spec.UpdatedBy = cr.Annotations[updatedByAnnotation]
	if st.TaskStartedAt != nil {
		t := st.TaskStartedAt.Time
		spec.TaskStartedAt = &t
	}
	if st.TaskCompletedAt != nil {
		t := st.TaskCompletedAt.Time
		spec.TaskCompletedAt = &t
	}
	return spec
}

func taskRecordsToCR(records []TaskRecord) []v1alpha1.AgentTaskRecord {
	if len(records) == 0 {
		return nil
	}
	out := make([]v1alpha1.AgentTaskRecord, 0, len(records))
	for _, r := range records {
		out = append(out, v1alpha1.AgentTaskRecord{ID: r.ID, Status: r.Status, CreatedAt: metaTimePtr(r.CreatedAt), StartedAt: metaTimePtr(r.StartedAt), CompletedAt: metaTimePtr(r.CompletedAt), RequestedBy: r.RequestedBy, Preview: r.Preview, Workdir: r.Workdir, TimeoutSeconds: r.TimeoutSeconds, ExitCode: r.ExitCode, PodUID: r.PodUID, Reason: r.Reason, QueuedCount: r.QueuedCount})
	}
	return out
}

func taskRecordsFromCR(records []v1alpha1.AgentTaskRecord) []TaskRecord {
	if len(records) == 0 {
		return nil
	}
	out := make([]TaskRecord, 0, len(records))
	for _, r := range records {
		out = append(out, TaskRecord{ID: r.ID, Status: r.Status, CreatedAt: timePtr(r.CreatedAt), StartedAt: timePtr(r.StartedAt), CompletedAt: timePtr(r.CompletedAt), RequestedBy: r.RequestedBy, Preview: r.Preview, Workdir: r.Workdir, TimeoutSeconds: r.TimeoutSeconds, ExitCode: r.ExitCode, PodUID: r.PodUID, Reason: r.Reason, QueuedCount: r.QueuedCount})
	}
	return out
}

func metaTimePtr(t *time.Time) *metav1.Time {
	if t == nil {
		return nil
	}
	return metaTime(*t)
}
func timePtr(t *metav1.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.Time
	return &v
}
func activeTask(records []TaskRecord) *TaskRecord {
	for i := range records {
		if records[i].Status == "Running" {
			return &records[i]
		}
	}
	return nil
}

func crCapabilitiesToStoredSpec(m map[string]apiextensionsv1.JSON) map[string]json.RawMessage {
	if m == nil {
		return nil
	}
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		out[k] = append([]byte(nil), v.Raw...)
	}
	return out
}

func metaTime(t time.Time) *metav1.Time {
	if t.IsZero() {
		return nil
	}
	mt := metav1.NewTime(t)
	return &mt
}

// recordLabels are the labels on an instance's CR and its satellite
// objects (name claim, task output).
func recordLabels(spec StoredSpec) map[string]string {
	labels := map[string]string{
		managedByLabel:    managedByValue,
		instanceNameLabel: spec.Name,
		instanceIDLabel:   spec.ID,
	}
	owner := effectiveOwner(spec.Owner)
	if owner != "" {
		labels[ownerLabel] = ownerKey(owner)
	}
	return labels
}

func envVarsToCR(in []EnvVar) []v1alpha1.EnvVarSpec {
	if in == nil {
		return nil
	}
	out := make([]v1alpha1.EnvVarSpec, len(in))
	for i, e := range in {
		out[i] = v1alpha1.EnvVarSpec{Name: e.Name, Value: e.Value}
	}
	return out
}
func envVarsFromCR(in []v1alpha1.EnvVarSpec) []EnvVar {
	if in == nil {
		return nil
	}
	out := make([]EnvVar, len(in))
	for i, e := range in {
		out[i] = EnvVar{Name: e.Name, Value: e.Value}
	}
	return out
}
