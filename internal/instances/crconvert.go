package instances

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/backup"
)

func cloneBoolPointer(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func taskModeHandoffRequestToCR(r *TaskHandoffRequest) *v1alpha1.TaskModeHandoffRequest {
	if r == nil {
		return nil
	}
	return &v1alpha1.TaskModeHandoffRequest{Enabled: r.Enabled, Request: r.Request}
}

func taskModeHandoffRequestFromCR(r *v1alpha1.TaskModeHandoffRequest) *TaskHandoffRequest {
	if r == nil {
		return nil
	}
	return &TaskHandoffRequest{Enabled: r.Enabled, Request: r.Request}
}

func taskModeHandoffSummaryToCR(s *TaskModeHandoffSummary) *v1alpha1.TaskHandoffSummary {
	if s == nil {
		return nil
	}
	return &v1alpha1.TaskHandoffSummary{Run: s.Run, State: string(s.State), Outcome: string(s.Outcome)}
}

func taskModeHandoffSummaryFromCR(s *v1alpha1.TaskHandoffSummary) *TaskModeHandoffSummary {
	if s == nil {
		return nil
	}
	return &TaskModeHandoffSummary{Run: s.Run, State: TaskHandoffState(s.State), Outcome: TaskHandoffOutcome(s.Outcome)}
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// specToCR converts a StoredSpec into the AgentInstance that stores it
// (issue #139). The fields AgentHive writes as observed state go to status.
// TaskOutput goes to neither: it's kept in its own ConfigMap (see
// taskOutputName), so CR reads stay small.
//
// The legacy single-repo fields (RepoURL/RepoRef) are folded into Repos,
// the same normalization Create already applies to new requests.
// Capability settings are persisted only in the capabilities map. The flat
// fields are not persisted.
func specToCR(spec StoredSpec, namespace string) *v1alpha1.AgentInstance {
	// Normalize legacy request fields into the map before writing.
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
			EgressPresets:               append([]string(nil), spec.EgressPresets...),
			EgressProxy:                 cloneBoolPointer(spec.EgressProxy),
			NoProxy:                     append([]string(nil), spec.NoProxy...),
			ParentID:                    spec.ParentID,
			WebhookID:                   spec.WebhookID,
			TaskTimeoutSeconds:          spec.TaskTimeoutSeconds,
			WebhookDeleteAfter:          spec.WebhookDeleteAfter,
			Template:                    spec.Template,
			VolumeClaimNames:            cloneStringMap(spec.VolumeClaimNames),
			Name:                        spec.Name,
			ID:                          spec.ID,
			Namespace:                   spec.Namespace,
			AgentType:                   string(spec.AgentType),
			Owner:                       spec.Owner,
			Stopped:                     spec.Stopped,
			Mode:                        spec.Mode,
			WorkloadName:                spec.WorkloadName,
			RuntimeClassName:            spec.RuntimeClassName,
			ReadOnlyRootFilesystem:      spec.ReadOnlyRootFilesystem,
			Labels:                      cloneStringMap(spec.Labels),
			NodeSelector:                cloneStringMap(spec.NodeSelector),
			Tolerations:                 tolerationsToCR(spec.Tolerations),
			ImageRepository:             spec.ImageRepository,
			ImageTag:                    spec.ImageTag,
			ToolsImageRepository:        spec.ToolsImageRepository,
			ToolsImageTag:               spec.ToolsImageTag,
			FollowedToolboxImageID:      spec.FollowedToolboxImageID,
			FollowedToolboxImageName:    spec.FollowedToolboxImageName,
			ToolsDeliveryMode:           spec.ToolsDeliveryMode,
			ToolboxDisabled:             spec.ToolboxDisabled,
			StorageConfigSize:           spec.StorageConfigSize,
			StorageDataSize:             spec.StorageDataSize,
			StorageWorkspaceSize:        spec.StorageWorkspaceSize,
			StorageHomeSize:             spec.StorageHomeSize,
			KeepHomeFolders:             spec.KeepHomeFolders,
			WorkspaceVolume:             spec.WorkspaceVolume,
			StorageClassName:            spec.StorageClassName,
			VolumeRetentionPolicy:       spec.VolumeRetentionPolicy,
			OpencodeConfigJSON:          spec.OpencodeConfigJSON,
			LLMBaseURL:                  spec.LLMBaseURL,
			LLMModels:                   spec.LLMModels,
			LLMSetDefault:               spec.LLMSetDefault,
			IngressHost:                 spec.IngressHost,
			IngressAuth:                 spec.IngressAuth,
			Capabilities:                capabilities,
			Repos:                       repos,
			CloneIntoSubdir:             spec.CloneIntoSubdir,
			RestoredConfigFrom:          spec.RestoredConfigFrom,
			RestoredConfigFromID:        spec.RestoredConfigFromID,
			ResourceRequestsCPU:         spec.ResourceRequestsCPU,
			ResourceRequestsMemory:      spec.ResourceRequestsMemory,
			ResourceLimitsMemory:        spec.ResourceLimitsMemory,
			ResourceLimitsCPU:           spec.ResourceLimitsCPU,
			SSHCredentialName:           spec.SSHCredentialName,
			SSHCredentialID:             spec.SSHCredentialID,
			EnvCredentialNames:          spec.EnvCredentialNames,
			EnvCredentialIDs:            spec.EnvCredentialIDs,
			FileCredentialNames:         spec.FileCredentialNames,
			FileCredentialIDs:           spec.FileCredentialIDs,
			Env:                         envVarsToCR(spec.Env),
			DockerConfigCredentialNames: spec.DockerConfigCredentialNames,
			CustomSkills:                spec.CustomSkills,
			TaskInstructions:            spec.TaskInstructions,
			TaskRun:                     spec.TaskRun,
			TaskHandoff:                 taskModeHandoffRequestToCR(spec.TaskHandoff),
		},
		Status: v1alpha1.AgentInstanceStatus{
			EgressProxyApplied:  spec.EgressProxyApplied,
			Phase:               spec.StatusPhase,
			Tasks:               taskRecordsToCR(spec.TaskRecords),
			Provisioning:        spec.Provisioning,
			SandboxNamespace:    spec.K8sSandboxNamespace,
			AppliedCustomSkills: spec.AppliedCustomSkills,
			Capabilities:        spec.CapabilitiesStatus,
			CreatedAt:           metaTime(spec.CreatedAt),
			UpdatedAt:           metaTime(spec.UpdatedAt),
			TaskStatus:          spec.TaskStatus,
			TaskPod:             taskPodStatusToCR(spec.TaskPod),
			LastRestart:         lastRestartToCR(spec.LastRestart),
			TaskHandoff:         taskModeHandoffSummaryToCR(spec.TaskHandoffSummary),
		},
	}
	if active := activeTask(spec.TaskRecords); active != nil {
		cr.Status.ActiveTask = &v1alpha1.AgentActiveTask{ID: active.ID, Kind: active.Kind, Status: active.Status, StartedAt: metaTimePtr(active.StartedAt), Preview: active.Preview, QueuedCount: active.QueuedCount}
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
	cr.Status.TaskEndedBy = spec.TaskEndedBy
	return cr
}

func taskPodStatusToCR(status *TaskPodStatus) *v1alpha1.TaskPodStatus {
	if status == nil {
		return nil
	}
	out := &v1alpha1.TaskPodStatus{
		CreatedAt: metav1.NewTime(status.CreatedAt), InitContainersDone: status.InitContainersDone,
		InitContainersTotal: status.InitContainersTotal, CurrentInitContainer: status.CurrentInitContainer,
		CurrentInitReason: status.CurrentInitReason,
	}
	if status.CurrentInitStartedAt != nil {
		t := metav1.NewTime(*status.CurrentInitStartedAt)
		out.CurrentInitStartedAt = &t
	}
	return out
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
		EgressPresets:               append([]string(nil), s.EgressPresets...),
		EgressProxy:                 cloneBoolPointer(s.EgressProxy),
		NoProxy:                     append([]string(nil), s.NoProxy...),
		Tags:                        tagsFromLabels(cr.Labels),
		VolumeClaimNames:            cloneStringMap(s.VolumeClaimNames),
		ParentID:                    s.ParentID,
		WebhookID:                   s.WebhookID,
		TaskTimeoutSeconds:          s.TaskTimeoutSeconds,
		WebhookDeleteAfter:          s.WebhookDeleteAfter,
		Template:                    s.Template,
		DeletionProtection:          cr.Annotations[deletionProtectionAnnotation] == "true",
		Backup:                      parseBackupState(cr.Annotations[backupAnnotation]),
		Restored:                    cr.Annotations[backup.HoldAnnotation],
		BackupFill:                  cr.Annotations[backupFillAnnotation],
		Name:                        s.Name,
		ID:                          s.ID,
		Namespace:                   s.Namespace,
		Provisioning:                st.Provisioning,
		AgentType:                   AgentType(s.AgentType),
		Owner:                       s.Owner,
		Stopped:                     s.Stopped,
		WorkloadName:                s.WorkloadName,
		RuntimeClassName:            s.RuntimeClassName,
		ReadOnlyRootFilesystem:      s.ReadOnlyRootFilesystem,
		Labels:                      cloneStringMap(s.Labels),
		NodeSelector:                cloneStringMap(s.NodeSelector),
		Tolerations:                 tolerationsFromCR(s.Tolerations),
		ImageRepository:             s.ImageRepository,
		ImageTag:                    s.ImageTag,
		ToolsImageRepository:        s.ToolsImageRepository,
		ToolsImageTag:               s.ToolsImageTag,
		FollowedToolboxImageID:      s.FollowedToolboxImageID,
		FollowedToolboxImageName:    s.FollowedToolboxImageName,
		ToolsDeliveryMode:           s.ToolsDeliveryMode,
		ToolboxDisabled:             s.ToolboxDisabled,
		StorageConfigSize:           s.StorageConfigSize,
		StorageDataSize:             s.StorageDataSize,
		StorageWorkspaceSize:        s.StorageWorkspaceSize,
		StorageHomeSize:             s.StorageHomeSize,
		KeepHomeFolders:             s.KeepHomeFolders,
		WorkspaceVolume:             s.WorkspaceVolume,
		StorageClassName:            s.StorageClassName,
		VolumeRetentionPolicy:       s.VolumeRetentionPolicy,
		OpencodeConfigJSON:          s.OpencodeConfigJSON,
		LLMBaseURL:                  s.LLMBaseURL,
		LLMModels:                   s.LLMModels,
		LLMSetDefault:               s.LLMSetDefault,
		IngressHost:                 s.IngressHost,
		IngressAuth:                 s.IngressAuth,
		K8sSandboxNamespace:         st.SandboxNamespace,
		Capabilities:                capabilities,
		CapabilitiesStatus:          st.Capabilities,
		Repos:                       repos,
		CloneIntoSubdir:             s.CloneIntoSubdir,
		RestoredConfigFrom:          s.RestoredConfigFrom,
		RestoredConfigFromID:        s.RestoredConfigFromID,
		ResourceRequestsCPU:         s.ResourceRequestsCPU,
		ResourceRequestsMemory:      s.ResourceRequestsMemory,
		ResourceLimitsMemory:        s.ResourceLimitsMemory,
		ResourceLimitsCPU:           s.ResourceLimitsCPU,
		SSHCredentialName:           s.SSHCredentialName,
		SSHCredentialID:             s.SSHCredentialID,
		EnvCredentialNames:          s.EnvCredentialNames,
		EnvCredentialIDs:            s.EnvCredentialIDs,
		FileCredentialNames:         s.FileCredentialNames,
		FileCredentialIDs:           s.FileCredentialIDs,
		Env:                         envVarsFromCR(s.Env),
		DockerConfigCredentialNames: s.DockerConfigCredentialNames,
		CustomSkills:                s.CustomSkills,
		TaskRun:                     s.TaskRun,
		AppliedCustomSkills:         st.AppliedCustomSkills,
		Mode:                        s.Mode,
		TaskInstructions:            s.TaskInstructions,
		TaskHandoff:                 taskModeHandoffRequestFromCR(s.TaskHandoff),
		TaskHandoffSummary:          taskModeHandoffSummaryFromCR(st.TaskHandoff),
		TaskStatus:                  st.TaskStatus,
		TaskRecords:                 taskRecordsFromCR(st.Tasks),
		ReconcileError:              st.ReconcileError,
		Deleting:                    cr.DeletionTimestamp != nil,
		RequestID:                   cr.Annotations[requestAnnotation],
		ObservedRequest:             st.ObservedRequest,
		EgressProxyApplied:          st.EgressProxyApplied,
		WorkloadPhase:               st.WorkloadPhase,
		StatusPhase:                 st.Phase,
		WorkloadMessage:             st.WorkloadMessage,
		LastRunAgentImageCR:         st.LastRunAgentImage,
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
	if st.TaskPod != nil {
		podStatus := &TaskPodStatus{
			CreatedAt: st.TaskPod.CreatedAt.Time, InitContainersDone: st.TaskPod.InitContainersDone,
			InitContainersTotal: st.TaskPod.InitContainersTotal, CurrentInitContainer: st.TaskPod.CurrentInitContainer,
			CurrentInitReason: st.TaskPod.CurrentInitReason,
		}
		if st.TaskPod.CurrentInitStartedAt != nil {
			t := st.TaskPod.CurrentInitStartedAt.Time
			podStatus.CurrentInitStartedAt = &t
		}
		spec.TaskPod = podStatus
	}
	if st.TaskCompletedAt != nil {
		t := st.TaskCompletedAt.Time
		spec.TaskCompletedAt = &t
	}
	spec.TaskEndedBy = st.TaskEndedBy
	spec.LastRestart = lastRestartFromCR(st.LastRestart)
	return spec
}

func lastRestartToCR(r *LastRestart) *v1alpha1.LastRestart {
	if r == nil {
		return nil
	}
	out := &v1alpha1.LastRestart{Reason: r.Reason, Message: r.Message, At: metav1.NewTime(r.At)}
	if r.ExitCode != nil {
		code := int32(*r.ExitCode)
		out.ExitCode = &code
	}
	return out
}

func lastRestartFromCR(r *v1alpha1.LastRestart) *LastRestart {
	if r == nil {
		return nil
	}
	out := &LastRestart{Reason: r.Reason, Message: r.Message, At: r.At.Time}
	if r.ExitCode != nil {
		code := int(*r.ExitCode)
		out.ExitCode = &code
	}
	return out
}

func tagsFromLabels(labels map[string]string) []string {
	var tags []string
	for label, value := range labels {
		if !strings.HasPrefix(label, "tag.agenthive.io/") {
			continue
		}
		key := strings.TrimPrefix(label, "tag.agenthive.io/")
		if value == "" {
			tags = append(tags, key)
		} else {
			tags = append(tags, key+":"+value)
		}
	}
	slices.Sort(tags)
	return tags
}

func taskRecordsToCR(records []TaskRecord) []v1alpha1.AgentTaskRecord {
	if len(records) == 0 {
		return nil
	}
	out := make([]v1alpha1.AgentTaskRecord, 0, len(records))
	for _, r := range records {
		out = append(out, v1alpha1.AgentTaskRecord{ID: r.ID, Kind: r.Kind, Status: r.Status, CreatedAt: metaTimePtr(r.CreatedAt), StartedAt: metaTimePtr(r.StartedAt), CompletedAt: metaTimePtr(r.CompletedAt), RequestedBy: r.RequestedBy, Preview: r.Preview, Workdir: r.Workdir, TimeoutSeconds: r.TimeoutSeconds, ExitCode: r.ExitCode, EndedBy: r.EndedBy, PodUID: r.PodUID, Reason: r.Reason, QueuedCount: r.QueuedCount, AutoContinue: autoContinueStatusToAPI(r.AutoContinue)})
	}
	return out
}

func taskRecordsFromCR(records []v1alpha1.AgentTaskRecord) []TaskRecord {
	if len(records) == 0 {
		return nil
	}
	out := make([]TaskRecord, 0, len(records))
	for _, r := range records {
		out = append(out, TaskRecord{ID: r.ID, Kind: r.Kind, Status: r.Status, CreatedAt: timePtr(r.CreatedAt), StartedAt: timePtr(r.StartedAt), CompletedAt: timePtr(r.CompletedAt), RequestedBy: r.RequestedBy, Preview: r.Preview, Workdir: r.Workdir, TimeoutSeconds: r.TimeoutSeconds, ExitCode: r.ExitCode, EndedBy: r.EndedBy, PodUID: r.PodUID, Reason: r.Reason, QueuedCount: r.QueuedCount, AutoContinue: autoContinueStatusFromAPI(r.AutoContinue)})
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
	if spec.ParentID != "" {
		labels["agenthive.io/parent"] = spec.ParentID
	}
	if spec.WebhookID != "" {
		labels["agenthive.io/webhook"] = spec.WebhookID
	}
	for _, tag := range spec.Tags {
		key, value, hasValue := strings.Cut(tag, ":")
		label := "tag.agenthive.io/" + key
		if hasValue {
			labels[label] = value
		} else {
			labels[label] = ""
		}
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

func tolerationsToCR(in []Toleration) []v1alpha1.TolerationSpec {
	if in == nil {
		return nil
	}
	out := make([]v1alpha1.TolerationSpec, len(in))
	for i, t := range in {
		out[i] = v1alpha1.TolerationSpec{
			Key:               t.Key,
			Operator:          t.Operator,
			Value:             t.Value,
			Effect:            t.Effect,
			TolerationSeconds: t.TolerationSeconds,
		}
	}
	return out
}

func tolerationsFromCR(in []v1alpha1.TolerationSpec) []Toleration {
	if in == nil {
		return nil
	}
	out := make([]Toleration, len(in))
	for i, t := range in {
		out[i] = Toleration{
			Key:               t.Key,
			Operator:          t.Operator,
			Value:             t.Value,
			Effect:            t.Effect,
			TolerationSeconds: t.TolerationSeconds,
		}
	}
	return out
}
