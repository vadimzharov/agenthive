package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentDefinition describes an agent CLI and its runtime contract.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=agd,categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Display",type=string,JSONPath=`.spec.displayName`
// +kubebuilder:printcolumn:name="Valid",type=string,JSONPath=`.status.conditions[?(@.type=="Valid")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type AgentDefinition struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AgentDefinitionSpec   `json:"spec"`
	Status            AgentDefinitionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AgentDefinitionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentDefinition `json:"items"`
}

type AgentDefinitionSpec struct {
	DisplayName string                      `json:"displayName"`
	HiveLabel   string                      `json:"hiveLabel,omitempty"`
	Summary     string                      `json:"summary"`
	Hint        string                      `json:"hint,omitempty"`
	Description string                      `json:"description,omitempty"`
	Icon        string                      `json:"icon,omitempty"`
	Adapter     string                      `json:"adapter,omitempty"`
	Install     AgentInstallSpec            `json:"install"`
	User        AgentUserSpec               `json:"user"`
	Paths       AgentPathsSpec              `json:"paths"`
	SaveConfig  AgentSaveConfigSpec         `json:"saveConfig,omitempty"`
	Env         []AgentEnvSpec              `json:"env,omitempty"`
	Files       []AgentFileSpec             `json:"files,omitempty"`
	LLM         *AgentLLMSpec               `json:"llm,omitempty"`
	Setup       string                      `json:"setup,omitempty"`
	Interactive *AgentInteractiveSpec       `json:"interactive,omitempty"`
	Task        *AgentTaskSpec              `json:"task,omitempty"`
	Resources   corev1.ResourceRequirements `json:"resources,omitempty"`
	Modes       []string                    `json:"modes"`
}

type AgentInstallSpec struct {
	Image          string        `json:"image,omitempty"`
	PullCredential string        `json:"pullCredential,omitempty"`
	NPM            *AgentNPMSpec `json:"npm,omitempty"`
	BaseImage      string        `json:"baseImage,omitempty"`
}
type AgentNPMSpec struct {
	Package       string `json:"package"`
	Version       string `json:"version"`
	Integrity     string `json:"integrity,omitempty"`
	IgnoreScripts bool   `json:"ignoreScripts,omitempty"`
	Bin           string `json:"bin,omitempty"`
}
type AgentUserSpec struct {
	Name string `json:"name"`
	Home string `json:"home"`
}
type AgentPathsSpec struct {
	Config      string `json:"config"`
	Data        string `json:"data"`
	Uploads     string `json:"uploads"`
	Skills      string `json:"skills,omitempty"`
	SkillsMount string `json:"skillsMount,omitempty"`
}
type AgentSaveConfigSpec struct {
	Enabled        bool     `json:"enabled,omitempty"`
	Excludes       []string `json:"excludes,omitempty"`
	CompatibleWith []string `json:"compatibleWith,omitempty"`
}
type AgentEnvSpec struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	OmitEmpty bool   `json:"omitEmpty,omitempty"`
}
type AgentFileSpec struct {
	Path        string `json:"path"`
	Mode        string `json:"mode"`
	Content     string `json:"content,omitempty"`
	FromAdapter bool   `json:"fromAdapter,omitempty"`
}
type AgentLLMSpec struct {
	KeyEnv        string         `json:"keyEnv,omitempty"`
	RequiresModel bool           `json:"requiresModel,omitempty"`
	Env           []AgentEnvSpec `json:"env,omitempty"`
}
type AgentInteractiveSpec struct {
	Terminal *AgentInteractiveSurfaceSpec `json:"terminal,omitempty"`
	Web      *AgentInteractiveWebSpec     `json:"web,omitempty"`
}
type AgentInteractiveSurfaceSpec struct {
	Command []string `json:"command"`
}
type AgentInteractiveWebSpec struct {
	Command     []string                     `json:"command"`
	Port        int32                        `json:"port"`
	PasswordEnv string                       `json:"passwordEnv,omitempty"`
	Terminal    *AgentInteractiveSurfaceSpec `json:"terminal,omitempty"`
}
type AgentTaskSpec struct {
	Command []string              `json:"command"`
	Session *AgentTaskSessionSpec `json:"session,omitempty"`
	Output  string                `json:"output,omitempty"`
}
type AgentTaskSessionSpec struct {
	Generate    string             `json:"generate,omitempty"`
	FromOutput  string             `json:"fromOutput,omitempty"`
	FromAdapter bool               `json:"fromAdapter,omitempty"`
	StartArgs   *AgentTaskArgsSpec `json:"startArgs,omitempty"`
	ResumeArgs  *AgentTaskArgsSpec `json:"resumeArgs,omitempty"`
}
type AgentTaskArgsSpec struct {
	Position string   `json:"position,omitempty"`
	Args     []string `json:"args,omitempty"`
}
type AgentDefinitionStatus struct {
	Conditions            []metav1.Condition `json:"conditions,omitempty"`
	SeededHash            string             `json:"seededHash,omitempty"`
	BuiltInGeneration     int64              `json:"builtInGeneration,omitempty"`
	Edited                bool               `json:"edited,omitempty"`
	NewerBuiltInAvailable bool               `json:"newerBuiltInAvailable,omitempty"`
	VersionPinnedByAdmin  bool               `json:"versionPinnedByAdmin,omitempty"`
}
