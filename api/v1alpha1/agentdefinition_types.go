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
	// +kubebuilder:validation:MinLength=1
	DisplayName string `json:"displayName"`
	// +kubebuilder:validation:MaxLength=6
	HiveLabel string `json:"hiveLabel,omitempty"`
	// +kubebuilder:validation:MinLength=1
	Summary     string `json:"summary"`
	Hint        string `json:"hint,omitempty"`
	Description string `json:"description,omitempty"`
	// +kubebuilder:validation:MaxLength=8192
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
	// +listType=atomic
	// +kubebuilder:validation:items:Enum=persistent;task
	// +kubebuilder:validation:MinItems=1
	Modes []string `json:"modes"`
}

// +kubebuilder:validation:XValidation:rule="(has(self.image) && !has(self.npm) && !has(self.baseImage)) || (!has(self.image) && has(self.npm) && has(self.baseImage))",message="specify exactly one of image or npm, and npm requires baseImage"
type AgentInstallSpec struct {
	Image          string        `json:"image,omitempty"`
	PullCredential string        `json:"pullCredential,omitempty"`
	NPM            *AgentNPMSpec `json:"npm,omitempty"`
	BaseImage      string        `json:"baseImage,omitempty"`
	// ExtraPath adds directories after AgentHive's CLI bins and before system directories.
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=10
	// +kubebuilder:validation:items:MaxLength=256
	// +kubebuilder:validation:items:Pattern="^/[^:\\s$`]*$"
	// +kubebuilder:validation:items:XValidation:rule="!self.split('/').exists(p, p == '..')",message="path must not contain '..' segments"
	ExtraPath []string `json:"extraPath,omitempty"`
}
type AgentNPMSpec struct {
	// +kubebuilder:validation:MinLength=1
	Package string `json:"package"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`
	Version string `json:"version"`
	// +kubebuilder:validation:Pattern=`^sha512-[A-Za-z0-9+/]{86}==$`
	// +required
	Integrity     string `json:"integrity,omitempty"`
	IgnoreScripts bool   `json:"ignoreScripts,omitempty"`
	Bin           string `json:"bin,omitempty"`
}
type AgentUserSpec struct {
	Name string `json:"name"`
	Home string `json:"home"`
}
type AgentPathsSpec struct {
	Config  string `json:"config"`
	Data    string `json:"data"`
	Uploads string `json:"uploads"`
	Skills  string `json:"skills,omitempty"`
	// +kubebuilder:validation:Enum=folder;files
	// +kubebuilder:default=folder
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
	Path string `json:"path"`
	// +kubebuilder:validation:Enum=overlay;seed;replace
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
	Wake     *AgentInteractiveWakeSpec    `json:"wake,omitempty"`
}

// AgentInteractiveWakeSpec describes how an interactive session can be found,
// checked, and resumed when an answer arrives.
type AgentInteractiveWakeSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	SessionEnv string `json:"sessionEnv"`
	// +kubebuilder:validation:MinItems=1
	Check []string `json:"check"`
	// +kubebuilder:validation:MinItems=1
	Send []string `json:"send,omitempty"`
	// +kubebuilder:validation:MinItems=1
	Resume []string `json:"resume"`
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

// +kubebuilder:validation:XValidation:rule="(has(self.generate) ? 1 : 0) + (has(self.fromOutput) ? 1 : 0) + ((has(self.fromAdapter) && self.fromAdapter) ? 1 : 0) == 1",message="session must specify exactly one capture method"
type AgentTaskSessionSpec struct {
	// +kubebuilder:validation:Enum=uuid
	Generate    string             `json:"generate,omitempty"`
	FromOutput  string             `json:"fromOutput,omitempty"`
	FromAdapter bool               `json:"fromAdapter,omitempty"`
	StartArgs   *AgentTaskArgsSpec `json:"startArgs,omitempty"`
	ResumeArgs  *AgentTaskArgsSpec `json:"resumeArgs,omitempty"`
}
type AgentTaskArgsSpec struct {
	// +kubebuilder:validation:Enum=end;afterFirst
	// +kubebuilder:default=end
	Position string `json:"position,omitempty"`
	// +required
	Args []string `json:"args,omitempty"`
}
type AgentDefinitionStatus struct {
	Conditions            []metav1.Condition `json:"conditions,omitempty"`
	SeededHash            string             `json:"seededHash,omitempty"`
	BuiltInGeneration     int64              `json:"builtInGeneration,omitempty"`
	Edited                bool               `json:"edited,omitempty"`
	NewerBuiltInAvailable bool               `json:"newerBuiltInAvailable,omitempty"`
	VersionPinnedByAdmin  bool               `json:"versionPinnedByAdmin,omitempty"`
}
