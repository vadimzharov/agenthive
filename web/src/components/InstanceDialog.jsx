import React, { useEffect, useMemo, useRef, useState } from "react";
import { Info, TriangleAlert, ArrowDownCircle, Lock, ArrowLeft, ArrowRight, X, Plus } from "lucide-react";
import { Dialog, DialogContent, DialogFooter, DialogBody } from "./ui/dialog";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Field, Hint } from "./ui/label";
import { TagsField } from "./instance-dialog/TagsField";
import { tagsChanged } from "./instance-dialog/tags.js";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { api } from "../lib/api";
import { helperCanBeOpened, useHelperAvailability } from "./helper/useHelperAvailability.js";
import { quotaLabel } from "../lib/agentQuota.js";
import { resourcePayload } from "./instance-dialog/resourcePayload";
import { StepList } from "./InstanceStatus";
import { CapabilitiesStep } from "./instance-dialog/CapabilitiesStep";
import { SandboxPermissionSetPicker } from "./SandboxPermissionSetPicker";
import { missingToolReason, missingToolSummary } from "./instance-dialog/toolboxCompatibility.js";
import { shouldSendToolboxFollowChoice, shouldShowToolboxFollowMode, toolboxFollowModeChanged } from "./instance-dialog/toolboxFollowPayload.js";
import { HivePreview } from "./instance-dialog/HivePreview";
import { capabilitiesFromInstance, createCapabilitiesPayload, updateCapabilitiesPayload, dropBuiltInCapabilities } from "./instance-dialog/capabilityPayload";
import { omitUnchosenTemplateDelivery, toolsDeliveryDefault } from "./instance-dialog/toolboxDelivery.js";
import { pruneCapabilities } from "./instance-dialog/capabilityCompat";
import { buildEditDiffRows } from "./instance-dialog/editDiff";
import { deletionProtectionChanged, onlyDeletionProtectionChanged } from "./instance-dialog/deletionProtection";
import { customEnvPayload, validateCustomEnvRows } from "./instance-dialog/customEnv.js";
import { mergeAttachedCredentials } from "./instance-dialog/credentialPicker.js";
import { nodeSchedulingPayload, validateNodeSchedulingRows } from "./instance-dialog/nodeScheduling.js";
import { NodeSchedulingFields } from "./instance-dialog/NodeSchedulingFields.jsx";
import { CustomPodLabelsField } from "./instance-dialog/CustomPodLabelsField.jsx";
import { customPodLabelsPayload, customPodLabelsChanged, validateCustomPodLabelRows } from "./instance-dialog/customPodLabels.js";
import { CustomEnvStep } from "./instance-dialog/CustomEnvStep.jsx";
import { computeBlockingState } from "./instance-dialog/blockingState.js";
import { helperPlaceForDialog } from "./instance-dialog/helperPlace.js";
import { missingEnvCredentialKeys, requiredEnvCredentialKeys } from "./instance-dialog/requiredEnvKeys.js";
import { ToolboxImagePicker, ToolboxImageView } from "./instance-dialog/ToolboxImagePicker";
import { EnvSecretPicker, SkillPicker } from "./instance-dialog/EnvSkillPicker";
import { FileCredentialAttachments } from "./instance-dialog/FileCredentialAttachments";
import { envRows } from "./instance-dialog/envRows.js";
import { classifyCredentialRefs, credentialRefState } from "./instance-dialog/credentialRefs.js";
import { SkillView } from "./instance-dialog/SkillView";
import { HintButton } from "./instance-dialog/HintButton";
import { GatewayCredentialHint } from "./instance-dialog/GatewayCredentialHint.js";
import { DialogStepper, Pill } from "./instance-dialog/DialogStepper";
import { RepositoriesStep } from "./instance-dialog/RepositoriesStep";
import { SkillsStep, builtInSkills } from "./instance-dialog/SkillsStep";
import { loadCapabilitySkill } from "./instance-dialog/capabilitySkill.js";
import { clonePaths } from "../lib/clonePaths.js";
import { RepoPickerDialog } from "./instance-dialog/RepoPickerDialog";
import { OpencodeJsonEditor, validateOpencodeJson } from "./OpencodeJsonEditor";
import { opencodeConfigDisplayPath, opencodeIsReadOnly, stripOpencodeSeedUpdateFields } from "./instance-dialog/opencodeConfig.js";
import { cn, describeUpdate } from "../lib/utils";
import { isKubernetesQuantity, compareKubernetesQuantities } from "../lib/kubernetesQuantity.js";
import { storageCurrentText, storageShrinkError } from "./instance-dialog/storageFields.js";
import { KeepHomeFolders } from "./instance-dialog/KeepHomeFolders.jsx";
import { agentHome } from "./keptPaths.js";
import { loadAgentDefinitions, definitionFor, compatibleSavedConfigs } from "../lib/agentDefinitions.js";
import { AGENT_TYPE_ICON } from "../lib/agentTypes.js";
import { AgentPicker } from "./AgentPicker.jsx";
import { OpencodeUpgradeWarning } from "./OpencodeUpgradeWarning.jsx";
import { AgentBackupDialog } from "./AgentBackupDialog.jsx";
import { opencodeEditImageChange } from "../lib/opencodeImageChange.js";
import { BackupCreateForm } from "./BackupCreateForm.jsx";
import { eventTargetIsAgentPickerPopup, resolveSelectionForMode } from "../lib/agentPicker.js";
import { ParametersStep } from "./templates/ParametersStep";
import { templateInstanceToForm, toolboxForTemplate, withDefaultCapabilities } from "./templates/templateForm.js";
import { specToForm } from "./instance-dialog/specToForm.js";
import { hasPasswordProtectedServerURL, ingressAuthForCreate } from "../lib/surfaceAuth.js";
import { buildTemplatePayload, templateInstanceWithToolboxName } from "./templates/templatePayload.js";
import { TemplatePicker } from "./templates/TemplatePicker.jsx";
import { TemplateFill } from "./templates/TemplateFill.jsx";
import { buildTemplateDeployBody, initialTemplateParameters, missingRequiredTemplateCredentials, templateUseReason } from "./templates/templateUse.js";
import { customiseTemplate } from "./templates/templateCustomise.js";
import { SaveAsTemplateDialog } from "./templates/SaveAsTemplateDialog.jsx";
import { NetworkStep } from "./instance-dialog/NetworkStep";
import { shouldShowNetworkStep } from "./instance-dialog/networkVisibility.js";
import { defaultProxyChoice, presetNamesForProxy, proxyChoiceChangedPresets } from "./instance-dialog/egressProxyDialog.js";
import { egressProxyPayload, proxySettingsChanged } from "./instance-dialog/egressProxyPayload.js";
import { AskHelperPanel, HelperPanelBoundary } from "./helper/AskHelperPanel.jsx";
import { buildHelperPlaceValues } from "../lib/helper/context.js";

const NONE = "__none__";
// Sentinel for the LLM gateway endpoint picker's "type it myself" choice --
// same reasoning as NONE above (Radix Select rejects value=""), kept as
// a separate constant since NONE elsewhere means "no credential
// attached", a different meaning than "no endpoint selected, Base URL/
// Models below are typed by hand".
const CUSTOM_ENDPOINT = "__custom__";
// Sentinel for the Agent tools image picker's "keep this instance's
// current image" choice -- shown only when editing an instance whose
// stored repository/tag doesn't match any catalog entry (the catalog
// changed since this instance was created), so the dialog never silently
// discards its actual image just because the picker is now dropdown-only.
const CUSTOM_HARNESS_IMAGE = "__custom_harness_image__";

// What the minimal agent-runtime image can't do (issue #102) -- shown
// wherever the toolbox is turned off.
const MINIMAL_RUNTIME_WARNING =
  "The agent runs in a minimal container (no git, no compilers, no package managers, no kubectl/buildctl). It can chat and edit files in /workspace, but can't build, test or deploy.";

// Inline notice on a section whose feature needs the full toolbox, shown
// while it's off. Mirrors the backend's validateToolbox rules
// (internal/instances/toolbox.go, Capability.RequiresToolbox).
// A one-line notice in a step (mockup .callout: warn / err / info).
const CREATE_VIEWS = [["blank", "Blank"], ["template", "From template"], ["backup", "From backup file"]];

// One view switcher for the New instance dialog, in the same place in all
// three views (#1194).
function CreateViewSwitcher({ view, onChange }) {
  return <div className="inline-flex rounded-md border border-border p-0.5" role="group" aria-label="Start from">
    {CREATE_VIEWS.map(([id, label]) => <button key={id} type="button" aria-pressed={view === id} onClick={() => onChange(id)} className={`rounded px-2 py-1 text-xs ${view === id ? "bg-accent/15 text-accent" : "text-muted-foreground"}`}>{label}</button>)}
  </div>;
}

// Header row of the template and backup views; same title element and row
// height as DialogStepper's, so nothing moves when the view changes.
function CreateViewHeader({ view, onChange, headerAction }) {
  return <div className="px-5 pt-4 pr-24"><div className="flex min-h-[34px] flex-wrap items-center gap-x-3 gap-y-2"><DialogPrimitive.Title className="m-0 max-w-full break-words text-[17px] font-semibold text-foreground">New instance</DialogPrimitive.Title><CreateViewSwitcher view={view} onChange={onChange} /></div>{headerAction && <div className="absolute right-12 top-[10px] z-[70]">{headerAction}</div>}</div>;
}

function Callout({ tone = "warn", children }) {
  const tones = {
    warn: "border-amber-500/50 bg-amber-500/[0.08] text-amber-300",
    err: "border-red-500/55 bg-red-500/[0.08] text-red-300",
    info: "border-sky-500/40 bg-sky-500/[0.06] text-sky-300",
  };
  return (
    <div className={cn("mb-3.5 mt-2 flex items-start gap-2 rounded-lg border px-2.5 py-2 text-xs", tones[tone])}>
      {tone === "info" ? <ArrowDownCircle className="mt-px h-3.5 w-3.5 shrink-0" /> : <TriangleAlert className="mt-px h-3.5 w-3.5 shrink-0" />}
      <div className="min-w-0">{children}</div>
    </div>
  );
}

function NeedsToolbox({ what }) {
  return (
    <p className="flex items-start gap-1.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-2 text-xs text-amber-700 dark:text-amber-300 my-2">
      <TriangleAlert className="h-3.5 w-3.5 mt-px shrink-0" />
      <span>
        {what} needs the full toolbox, which is off for this instance. Turn it on under{" "}
        <strong>Agent</strong> to use this.
      </span>
    </p>
  );
}

// [request field, hostTouched key, defaultHosts surface name] for the
// agent's own public hostname. On Create, a field the user never edited is
// omitted from the request so the server assigns hive-<id>-<suffix>.
// <domain> (issue #110); see HostField. The third value is the surface
// name sent to CreateRequest.defaultHosts when "Generate default" is
// toggled on. Capability surface hosts (code-server, browser, terminal)
// are now managed through the capabilities map, not flat form fields.
const HOST_FIELDS = [
  ["ingressHost", "ingress", "ingress"],
];
const NO_HOSTS_TOUCHED = { ingress: false };

// HostField is one public-hostname input. Editing an existing instance it
// is a plain text field. Creating one, an untouched field shows the
// default the server will assign (the instance ID doesn't exist yet, so
// it's previewed as "<id>"); once edited, the typed value is used as-is --
// empty meaning "no public hostname" -- until "Use default" resets it.
// When exposeByDefault is false (the default), the field also shows a
// "Generate default" toggle that signals the server to auto-generate a
// hostname even though the field is omitted.
function HostField({ label, value, onChange, touched, onReset, editing, domain, suffix, note, exposeByDefault, exposed, onExpose }) {
  const preview = domain ? `hive-<id>-${suffix}.${domain}` : "";
  let hint;
  if (editing) {
    hint = "Clear the field to remove the public URL.";
  } else if (!touched) {
    if (exposeByDefault) {
      hint = preview
        ? `Default: ${preview}. The ID is assigned on creation. Type to override.`
        : "No default domain is set in Settings. Enter a hostname, or leave this empty.";
    } else {
      hint = exposed
        ? `Will be ${preview} (the ID is assigned on create).`
        : preview
          ? `No public hostname. Tick \"Generate default hostname\" for ${preview}, or type one.`
          : "No public hostname. Set a domain in Settings to generate a default hostname, or type one.";
    }
  } else {
    hint = value ? "Custom hostname." : "No public hostname.";
  }
  if (!editing && note) hint = `${hint} ${note}`;
  return (
    <Field label={label} hint={hint}>
      <div className="flex items-center gap-2">
        <Input placeholder={editing || touched ? "" : preview} value={value} onChange={(e) => onChange(e.target.value)} />
        {!editing && touched && (
          <Button type="button" variant="ghost" size="sm" onClick={onReset}>
            Use default
          </Button>
        )}
      </div>
      {!editing && !exposeByDefault && !touched && domain && (
        <label className="flex items-center gap-2 text-xs text-muted-foreground mt-1">
          <input type="checkbox" checked={exposed} onChange={(e) => onExpose(e.target.checked)} />
          Generate default hostname
        </label>
      )}
    </Field>
  );
}

// Agent and mode tiles (mockup 01-agent.png): a name and one sub-line.
const MODE_TILES = [
  { value: "persistent", label: "Persistent", sub: "Runs until deleted" },
  { value: "task", label: "Task", sub: "Runs once, then exits" },
];
const NATIVE_SELECT = "w-full rounded-[7px] border border-border bg-background px-2.5 py-1.5 text-[13px] disabled:opacity-60";

function ChoiceTiles({ options, value, onChange, disabled, className }) {
  return (
    <div className={cn("grid gap-2", className)} style={{ gridTemplateColumns: `repeat(${options.length}, minmax(0, 1fr))` }}>
      {options.map((opt) => {
        const selected = opt.value === value;
        return (
          <button
            key={opt.value}
            type="button"
            aria-pressed={selected}
            disabled={disabled && !selected}
            onClick={() => !disabled && onChange(opt.value)}
            className={cn(
              "rounded-lg border px-3 py-2.5 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50 disabled:opacity-50",
              selected ? "border-accent bg-accent/10" : "border-border hover:bg-muted/40",
              disabled && "cursor-default"
            )}
          >
            <span className="mb-1 flex items-center gap-2 text-[13px] font-semibold text-foreground">
              {typeof opt.icon === "string" ? <img alt="" className="h-6 w-6" src={`data:image/svg+xml;base64,${btoa(unescape(encodeURIComponent(opt.icon)))}`} /> : opt.icon ? React.createElement(opt.icon, { "aria-hidden": true, className: "h-5 w-5" }) : opt.monogram && <span aria-hidden="true" className="grid h-6 w-6 place-items-center rounded bg-muted text-[10px]">{opt.monogram}</span>}
              {opt.label}
            </span>
            <span className="block text-[11.5px] text-muted-foreground">{opt.sub}</span>
            {opt.hint && <span className="mt-1 block text-[11px] text-muted-foreground">{opt.hint}</span>}
          </button>
        );
      })}
    </div>
  );
}

// A setting's label: name, hint, then "optional" or a lock (edit mode).
function FieldLabel({ children, tip, optional, locked, extra, agentType, agentDefinition }) {
  return (
    <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-foreground">
      {children}
      {tip && <HintButton tip={tip} agentType={agentType} agentDefinition={agentDefinition} />}
      {extra}
      {optional && <span className="font-normal text-muted-foreground">optional</span>}
      {locked && <span className="flex items-center gap-1 font-normal text-muted-foreground"><Lock className="h-[11px] w-[11px]" /> set at creation</span>}
    </div>
  );
}

const TOOLS_DELIVERY_MODE_OPTIONS = [
  { value: "copy", label: "Copy", description: "Works on any cluster" },
  { value: "image-volume", label: "Image volume", description: "Requires cluster support" },
];

const EMPTY_FORM = {
  tags: [],
  deletionProtection: false,
  name: "",
  agentType: "opencode",
  runtimeClassName: NONE,
  readOnlyRootFilesystem: false,
  mode: "persistent",
  taskInstructions: "",
  restoreConfigFrom: NONE,
  imageRepository: "",
  imageTag: "",
  toolsImageRepository: "",
  toolsImageTag: "",
  storageConfigSize: "",
  storageDataSize: "",
  storageWorkspaceSize: "",
  storageHomeSize: "",
  keepHomeFolders: [],
  workspaceVolume: "",
  resourceRequestsCpu: "",
  resourceRequestsMemory: "",
  resourceLimitsCpu: "",
  resourceLimitsMemory: "",
  volumeRetentionPolicy: "",
  // [{ key, url, ref, savedId? }] -- see instance-dialog/RepositoriesStep.jsx (issue #22).
  repos: [],
  cloneIntoSubdir: false,
  ingressHost: "",
  ingressAuth: "",
  serverPassword: "",
  llmBaseUrl: "",
  llmModels: "",
  llmSetDefault: false,
  opencodeConfigJson: "",
  sshCredentialId: NONE,
  sshCredentialName: NONE,
  envCredentialIds: [],
  envCredentialNames: [],
  fileCredentialIds: [],
  fileCredentialNames: [],
  customEnv: [],
  customPodLabelRows: [],
  nodeSelectorRows: [],
  tolerations: [],
  customSkills: [],
  egressPresets: [],
  egressProxy: false,
  noProxy: [],
  buildEgressPresets: [],
  childEgressPresets: [],
};

export function InstanceDialog({ open, onOpenChange, instance, onSaved, onCreate, onApplyingInBackground, user, authMode, templateMode, initialTemplate, onNavigate, instances }) {
  const editingId = instance && !templateMode ? instance.spec.id : null;
  const editingName = instance && !templateMode ? instance.spec.name : null;
  const [form, setForm] = useState(EMPTY_FORM);
  const [quota, setQuota] = useState(null);
  useEffect(() => {
    if (!open || editingName || templateMode) return;
    let live = true;
    api.getQuota().then((value) => { if (live) setQuota(value); }).catch(() => { if (live) setQuota(null); });
    return () => { live = false; };
  }, [open, editingName, templateMode]);
  const initialFormRef = useRef(EMPTY_FORM);
  const [creds, setCreds] = useState([]);
  // null until loaded: "missing" is only known once the library list is in.
  const [credsLoaded, setCredsLoaded] = useState(false);
  const [skillsLoaded, setSkillsLoaded] = useState(false);
  const [llmEndpoints, setLlmEndpoints] = useState([]);
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const [storageDefaults, setStorageDefaults] = useState({ storageConfigSize: "", storageDataSize: "", storageWorkspaceSize: "", storageHomeSize: "", temporaryWorkspaceSize: "" });
  const [liveVolumes, setLiveVolumes] = useState(null);
  const [harnessToolImages, setHarnessToolImages] = useState([]);
  // Saved Claude/Codex configs (see SavedConfigsPage.jsx / issue #3) --
  // only ever offered on Create (restoreConfigFrom has no Update
  // counterpart, same as repoUrl), and only the ones matching the
  // selected agent type make sense to restore.
  const [savedConfigs, setSavedConfigs] = useState([]);
  const [savedRepos, setSavedRepos] = useState([]);
  const [customSkills, setCustomSkills] = useState([]);
  // Which catalog entry (by name) is currently selected in the Agent
  // tools image dropdown -- CUSTOM_HARNESS_IMAGE when editing an instance
  // whose stored repository/tag matches no catalog entry, "" when the
  // catalog is empty. Unlike selectedEndpoint, this directly drives what
  // gets submitted (via handleHarnessImageSelect keeping
  // form.toolsImageRepository/Tag in sync), since there's no separate
  // free-text fallback to type into anymore.
  const [selectedHarnessImage, setSelectedHarnessImage] = useState("");
  const [toolboxPinned, setToolboxPinned] = useState(false);
  // Picker/view state for toolbox image, skills, env secrets
  const [toolboxPickerOpen, setToolboxPickerOpen] = useState(false);
  const [toolboxViewOpen, setToolboxViewOpen] = useState(false);
  const [envPickerOpen, setEnvPickerOpen] = useState(false);
  const [skillPickerOpen, setSkillPickerOpen] = useState(false);
  const [viewSkill, setViewSkill] = useState(null);
  // Built-in skills fetched by View, per capability id (#352).
  const capabilitySkillCache = useRef(new Map());
  const [repoPickerOpen, setRepoPickerOpen] = useState(false);
  // Which saved endpoint (if any) last auto-filled llmBaseUrl/
  // llmModels -- purely a UI convenience, never sent to the API:
  // those two form fields remain the actual source of truth, editable
  // afterward same as the Image fields' own auto-fill. Resets to
  // CUSTOM_ENDPOINT (not tracked against any particular saved endpoint)
  // whenever the dialog opens, even when editing an instance that was
  // originally created from one -- there's no stored link back to which
  // endpoint supplied those values, by design (see LLMEndpoint's doc
  // comment in agent_settings.go).
  const [selectedEndpoint, setSelectedEndpoint] = useState(CUSTOM_ENDPOINT);
  const llmSetDefaultTouched = useRef(false);
  // Custom gateway chosen with nothing typed yet (else "none" would show).
  const [llmCustomOpen, setLlmCustomOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [error, setError] = useState("");
  const [templateDetails, setTemplateDetails] = useState({ name: "", description: "", shared: false });
  const [parameterModes, setParameterModes] = useState({});
  const [parameterRepoRows, setParameterRepoRows] = useState([]);
  const [templateCredentialNeeds, setTemplateCredentialNeeds] = useState([]);
  const [templateGatewayOpen, setTemplateGatewayOpen] = useState(false);
  const [gatedFields, setGatedFields] = useState([]);
  const [createView, setCreateView] = useState("blank");
  const [backupCredentials, setBackupCredentials] = useState([]);
  const [availableTemplates, setAvailableTemplates] = useState([]);
  const [selectedTemplate, setSelectedTemplate] = useState(null);
  const [templateValues, setTemplateValues] = useState({});
  const [showTemplateRequiredErrors, setShowTemplateRequiredErrors] = useState(false);
  const [saveAsOpen, setSaveAsOpen] = useState(false);
  const [upgradeBackupOpen, setUpgradeBackupOpen] = useState(false);
  const [customisingTemplate, setCustomisingTemplate] = useState("");
  const [createdTemplate, setCreatedTemplate] = useState(null);
  const [hostWarnings, setHostWarnings] = useState([]);
  const [submitting, setSubmitting] = useState(false);
  // An edit is accepted (202) and the controller is applying it (issue
  // #147). The dialog waits for that, as Save always has, so a failure
  // shows here with the form intact; waitAbort lets the admin stop
  // waiting -- the change still gets applied.
  const [applying, setApplying] = useState(false);
  // The apply's steps as the controller reports them (issue #141).
  const [progress, setProgress] = useState(null);
  // Fleet-wide buildkit isolation setting — used to show the privileged
  // warning in the dialog even when the instance hasn't been saved yet.
  const [buildkitIsolationSetting, setBuildkitIsolationSetting] = useState("");
  const [catalog, setCatalog] = useState([]);
  // Egress presets and network policy settings for the Network step (#885).
  const [egressPresets, setEgressPresets] = useState([]);
  const [agentEgress, setAgentEgress] = useState("open");
  const [egressProxyMode, setEgressProxyMode] = useState("off");
  const [egressProxyAvailable, setEgressProxyAvailable] = useState(false);
  const [egressProxyModelCheck, setEgressProxyModelCheck] = useState(null);
  const [buildkitFleetSettings, setBuildkitFleetSettings] = useState(null);
  const [agentDefinitions, setAgentDefinitions] = useState([]);
  const [resourceDefaults, setResourceDefaults] = useState([]);
  const [capabilities, setCapabilities] = useState({});
  const [capabilitiesBaseline, setCapabilitiesBaseline] = useState({});
  const [deliveryTouched, setDeliveryTouched] = useState(false);
  const [allowNodeScheduling, setAllowNodeScheduling] = useState(false);
  const [allowCustomPodLabels, setAllowCustomPodLabels] = useState(false);
  const waitAbort = useRef(null);
  // Tracks whether the user has visited/touched the Network step.
  // Default presets are only pre-filled on create when the user hasn't
  // touched the step yet.
  const networkStepTouched = useRef(false);
  const networkPresetsTouched = useRef(false);
  const modelCheckSequence = useRef(0);
  useEffect(() => {
    if (!open) waitAbort.current?.abort();
    if (open) {
      setAllowNodeScheduling(false);
      setAllowCustomPodLabels(false);
      loadAgentDefinitions().then(setAgentDefinitions).catch(() => setAgentDefinitions([]));
      api.getNodeSchedulingSettings().then((settings) => setAllowNodeScheduling(settings.allowNodeScheduling === true)).catch(() => setAllowNodeScheduling(false));
      api.getCustomPodLabelsSettings().then((settings) => setAllowCustomPodLabels(settings.allowCustomPodLabels === true)).catch(() => setAllowCustomPodLabels(false));
    }
  }, [open]);
  // The opencode.json seed stored when this agent was created.
  const [originalOpencodeJson, setOriginalOpencodeJson] = useState("");
  // Fleet-wide default domain (Settings panel) -- only used to preview
  // the server-assigned default hostnames (hive-<id>-<suffix>.<domain>,
  // issue #110). The instance ID doesn't exist until Create, so the
  // server fills in every host field the user left untouched; hostTouched
  // tracks which ones they edited (an edited-to-empty field means "no
  // public hostname").
  const [domain, setDomain] = useState("");
  const [surfaceAuthDefault, setSurfaceAuthDefault] = useState("password");
  const [surfaceAuthAvailable, setSurfaceAuthAvailable] = useState(false);
  const [surfaceAuthReason, setSurfaceAuthReason] = useState("Sign-in availability could not be checked.");
  const [exposeByDefault, setExposeByDefault] = useState(false);
  const [hostTouched, setHostTouched] = useState(NO_HOSTS_TOUCHED);
  // Which surfaces the user wants a generated default hostname for
  // (only used on create when exposeByDefault is false).
  const [hostExposed, setHostExposed] = useState({ ingress: false, codeServer: false, browser: false, terminal: false });
  const [activeStep, setActiveStep] = useState(0);
  const [helperOpen, setHelperOpen] = useState(false);
  const { availability: helperAvailability, refresh: refreshHelperAvailability } = useHelperAvailability();
  const [helperConversationKey, setHelperConversationKey] = useState("dialog-closed");
  const helperButtonRef = useRef(null);
  useEffect(() => { if (createView === "backup") setHelperOpen(false); }, [createView]);
  const [nameTouched, setNameTouched] = useState(false);
  const [visitedSteps, setVisitedSteps] = useState(() => new Set(["agent"]));
  // User-field-gating settings (issue #228) -- fetched on open so the
  // dialog can hide/disable controls for non-admin users.
  const [gatingSettings, setGatingSettings] = useState(null);
  const [modeAgentNotice, setModeAgentNotice] = useState("");
  const isAdmin = authMode === "none" || user?.role === "admin";
  // Gating: compute derived values for the UI controls. When
  // gatingSettings hasn't loaded yet (null), defer to isAdmin so the
  // dialog renders immediately without a flash.
  const allowHostnames = isAdmin || (gatingSettings && gatingSettings.allowHostnameOverrides);
  const allowBuildkit = isAdmin || (gatingSettings && gatingSettings.allowBuildkit);
  const allowSandbox = isAdmin || (gatingSettings && gatingSettings.allowK8sSandbox);
  const templateBlockedReason = templateUseReason(selectedTemplate, { user, gatingSettings, toolboxImages: harnessToolImages });

  useEffect(() => {
    if (open && !instance && !templateMode) api.listTemplates().then(setAvailableTemplates).catch(() => setAvailableTemplates([]));
  }, [open, !!instance, !!templateMode]);
  useEffect(() => {
    if (!open) return;
    setHelperOpen(false);
    setHelperConversationKey(`dialog-${Date.now()}-${Math.random().toString(36).slice(2)}`);
    void refreshHelperAvailability();
  }, [open]);
  useEffect(() => {
    if (!open) return;
    // Each open starts fresh: the template picked last time isn't kept.
    setSelectedTemplate(initialTemplate || null);
    setCreateView(initialTemplate ? "template" : "blank");
    setTemplateValues({});
    setDeliveryTouched(false);
    setShowTemplateRequiredErrors(false);
    setCustomisingTemplate("");
  }, [open, initialTemplate]);
  // Backup view: load credentials when the dialog opens
  useEffect(() => {
    if (!open) return;
    setBackupCredentials([]);
    api.listCredentials({ attachable: true }).then(setBackupCredentials).catch(() => setBackupCredentials([]));
  }, [open]);
  // Runtime class: filter to allowed values for non-admins.
  const allowedRuntimeClasses = useMemo(() => {
    if (isAdmin || !gatingSettings) return runtimeClasses;
    const allowed = new Set(gatingSettings.allowedRuntimeClasses || []);
    if (gatingSettings.defaultRuntimeClass) {
      allowed.add(gatingSettings.defaultRuntimeClass);
    }
    // Empty allowlist + empty default = only cluster default (NONE).
    if (allowed.size === 0) return [];
    return runtimeClasses.filter((rc) => allowed.has(rc.name));
  }, [isAdmin, gatingSettings, runtimeClasses]);

  const sshCreds = useMemo(() => creds.filter((c) => c.kind === "ssh"), [creds]);
  const activeDefinition = definitionFor(agentDefinitions, form.agentType);
  const deliveryDefault = instance && !templateMode
    ? instance.toolsDeliveryMode || "copy"
    : toolsDeliveryDefault(catalog);
  
  const envCreds = useMemo(() => creds.filter((c) => c.kind === "env"), [creds]);
  const requiredEnvKeys = requiredEnvCredentialKeys(capabilities, catalog);
  const missingRequiredEnvKeys = missingEnvCredentialKeys(requiredEnvKeys, form.envCredentialIds, envCreds);
  const registryCreds = useMemo(() => creds.filter((c) => c.kind === "registry"), [creds]);
  const fileCreds = useMemo(() => creds.filter((c) => c.kind === "file"), [creds]);
  const missingFrom = (names, list) => names.filter((name) => !list.some((item) => item.name === name));
  // Attached names with no matching library item of the right kind.
  const credentialRefs = instance?.credentialRefs || [];
  const sshState = form.sshCredentialId !== NONE ? credentialRefState(credentialRefs, "ssh", form.sshCredentialId, sshCreds.some((c) => c.id === form.sshCredentialId)) : "available";
  const missingSsh = credsLoaded && form.sshCredentialId !== NONE && sshState === "deleted";
  const unsharedSsh = credsLoaded && form.sshCredentialId !== NONE && sshState === "notShared";
  const envStates = credsLoaded ? classifyCredentialRefs(credentialRefs, "env", form.envCredentialIds, envCreds.map((c) => c.id)) : [];
  const missingEnv = envStates.filter((item) => item.state === "deleted").map((item) => item.id);
  const unsharedEnv = envStates.filter((item) => item.state === "notShared").map((item) => item.id);
  const registryCredentialIds = capabilities.buildkit?.registryCredentialIds || [];
  const registryStates = credsLoaded ? classifyCredentialRefs(credentialRefs, "registry", registryCredentialIds, registryCreds.map((c) => c.id)) : [];
  const missingRegistry = registryStates.filter((item) => item.state === "deleted").map((item) => item.id);
  const unsharedRegistry = registryStates.filter((item) => item.state === "notShared").map((item) => item.id);
  const fileStates = credsLoaded ? classifyCredentialRefs(credentialRefs, "file", form.fileCredentialIds, fileCreds.map((c) => c.id)) : [];
  const missingFile = fileStates.filter((item) => item.state === "deleted").map((item) => item.id);
  const unsharedFile = fileStates.filter((item) => item.state === "notShared").map((item) => item.id);
  const missingSkills = skillsLoaded ? missingFrom(form.customSkills, customSkills) : [];
  const missingRefs = [
    missingSsh && `SSH key "${form.sshCredentialName}" (Secrets)`,
    ...missingEnv.map((id) => `env credential "${form.envCredentialNames[form.envCredentialIds.indexOf(id)] || id}" (Secrets)`),
    ...missingRegistry.map((id) => `registry credential "${credentialRefs.find((ref) => ref.kind === "registry" && ref.id === id)?.name || id}" (Docker build)`),
    ...missingFile.map((id) => `file credential "${credentialRefs.find((ref) => ref.kind === "file" && ref.id === id)?.name || id}" (Files)`),
    ...missingSkills.map((n) => `custom skill "${n}" (Custom skills)`),
  ].filter(Boolean);
  const unsharedRefs = [
    unsharedSsh && `SSH key "${form.sshCredentialName}"`,
    ...unsharedEnv.map((id) => `env credential "${credentialRefs.find((ref) => ref.kind === "env" && ref.id === id)?.name || form.envCredentialNames[form.envCredentialIds.indexOf(id)] || id}"`),
    ...unsharedRegistry.map((id) => `registry credential "${credentialRefs.find((ref) => ref.kind === "registry" && ref.id === id)?.name || id}"`),
    ...unsharedFile.map((id) => `file credential "${credentialRefs.find((ref) => ref.kind === "file" && ref.id === id)?.name || id}"`),
  ].filter(Boolean);
  useEffect(() => {
    if (!open) return;
    setError("");
    setHostWarnings([]);
    setGatedFields([]);
    setSelectedEndpoint(CUSTOM_ENDPOINT);
    llmSetDefaultTouched.current = false;
    networkStepTouched.current = false;
    setHostTouched(NO_HOSTS_TOUCHED);
    setHostExposed({ ingress: false });
    setActiveStep(templateMode?.initialStep ? STEPS.findIndex((step) => step.id === templateMode.initialStep) : instance && !templateMode ? 5 : 0);
    setNameTouched(false);
    setVisitedSteps(new Set(["agent"]));
    setCredsLoaded(false);
    setSkillsLoaded(false);
    setLiveVolumes(null);
    if (instance?.spec?.id && (instance.spec.mode || "persistent") === "persistent") {
      api.getInstanceDetails(instance.spec.id).then((details) => setLiveVolumes(details?.volumes || [])).catch(() => setLiveVolumes([]));
    }
    api
      .listCredentials({ attachable: true })
      .then((c) => {
        const pickerCredentials = mergeAttachedCredentials(c, instance?.credentialRefs);
        setCreds(pickerCredentials);
        setCredsLoaded(true);
        if (instance) {
          const s = instance.spec;
          const resolveOne = (id, name, kind) => {
            if (!id && !name) return { id: NONE, name: NONE };
            const credential = pickerCredentials.find((cred) => cred.kind === kind && (cred.id === id || cred.name === name));
            return { id: credential?.id || id || name, name: credential?.name || name || id };
          };
          const resolveMany = (ids, names, kind) => {
            const refs = ids?.length ? ids : names || [];
            const credentials = refs.map((ref) => pickerCredentials.find((cred) => cred.kind === kind && (cred.id === ref || cred.name === ref)));
            return {
              ids: credentials.map((credential, index) => credential?.id || refs[index]),
              names: credentials.map((credential, index) => credential?.name || (names || [])[index] || refs[index]),
            };
          };
          const env = resolveMany(s.envCredentialIds, s.envCredentialNames, "env");
          setForm((f) => ({
            ...f,
            sshCredentialId: resolveOne(s.sshCredentialId, s.sshCredentialName, "ssh").id,
            sshCredentialName: resolveOne(s.sshCredentialId, s.sshCredentialName, "ssh").name,
            envCredentialIds: env.ids,
            envCredentialNames: env.names,
            fileCredentialIds: resolveMany(s.fileCredentialIds, s.fileCredentialNames, "file").ids,
            fileCredentialNames: resolveMany(s.fileCredentialIds, s.fileCredentialNames, "file").names,
          }));
        }
      })
      .catch((err) => setError(`Failed to load saved credentials: ${err.message}`));
    api.listRuntimeClasses().then(setRuntimeClasses).catch(() => setRuntimeClasses([]));
    api.getStorageDefaults().then(setStorageDefaults).catch(() => {});
    api.getAgentResourceDefaults().then(setResourceDefaults).catch(() => setResourceDefaults([]));
    api.listSavedConfigs().then(setSavedConfigs).catch(() => setSavedConfigs([]));
    api.listRepositories().then((r) => setSavedRepos(r || [])).catch(() => setSavedRepos([]));
    api
      .listCustomSkills()
      .then((sk) => {
        setCustomSkills(sk);
        setSkillsLoaded(true);
      })
      .catch(() => setCustomSkills([]));
    api
      .getLLMEndpoints()
      .then(setLlmEndpoints)
      .catch((err) => setError(`Failed to load saved LLM gateway endpoints: ${err.message}`));
    api
      .getDomainSettings()
      .then((s) => {
        setDomain(s.domain || "");
        setExposeByDefault(!!s.exposeByDefault);
        setSurfaceAuthDefault(s.surfaceAuthDefault || "password");
        setSurfaceAuthAvailable(s.surfaceAuthAvailable === true);
        setSurfaceAuthReason(s.surfaceAuthReason || "");
      })
      .catch(() => {
        setDomain("");
        setExposeByDefault(false);
        setSurfaceAuthDefault("password");
        setSurfaceAuthAvailable(false);
        setSurfaceAuthReason("Sign-in availability could not be checked.");
      });
    api
      .getUserFieldGatingSettings()
      .then(setGatingSettings)
      .catch(() => setGatingSettings({}));
    api
      .getBuildkitIsolation()
      .then((s) => setBuildkitIsolationSetting(s.isolation || ""))
      .catch(() => setBuildkitIsolationSetting(""));
    api
      .getHarnessToolImages()
      .then((imgs) => {
        setHarnessToolImages(imgs);
        if (instance) {
          const s = instance.spec;
          const match = imgs.find((img) => img.repository === s.toolsImageRepository && img.tag === s.toolsImageTag);
          const followedMatch = imgs.find((img) => img.id && img.id === s.followedToolboxImageId);
          const namedMatch = templateMode ? toolboxForTemplate(s, imgs) : (followedMatch || imgs.find((img) => img.name === s.capabilities?.toolbox?.image));
          setToolboxPinned(!s.followedToolboxImageId);
          setSelectedHarnessImage(
            namedMatch?.name || (match ? match.name : s.toolsImageRepository || s.toolsImageTag ? CUSTOM_HARNESS_IMAGE : "")
          );
        } else {
          setToolboxPinned(false);
          const def = imgs.find((img) => img.isDefault);
          setSelectedHarnessImage(def ? def.name : "");
          if (def) setForm((f) => ({ ...f, toolsImageRepository: def.repository, toolsImageTag: def.tag }));
        }
      })
      .catch((err) => setError(`Failed to load agent tools images: ${err.message}`));
    api
      .getCapabilities()
      .then((catalog) => {
        setCatalog(catalog || []);
        if (instance) {
          const baseline = capabilitiesFromInstance(templateMode ? { ...instance, spec: withDefaultCapabilities(instance.spec) } : instance);
          setCapabilitiesBaseline(baseline);
          setCapabilities(baseline);
        } else {
          setCapabilitiesBaseline({});
          // Pre-add terminal for persistent mode (all agents)
          setCapabilities({ toolbox: { delivery: toolsDeliveryDefault(catalog) }, terminal: {} });
        }
      })
      .catch(() => setCatalog([]));
    // Egress presets catalog and network policy mode for the Network step.
    api.listEgressPresets().then((presets) => setEgressPresets(presets || [])).catch(() => setEgressPresets([]));
    // Agent egress mode and the build egress defaults (#885). The
    // network-policy and fleet-settings routes are admin-only, so every
    // user reads the user-readable summary instead.
    api.getAgentEgressSettings()
      .then((s) => {
        setAgentEgress(s.agentEgress || "open");
        const hasProxyFields = Object.hasOwn(s, "egressProxyMode") || Object.hasOwn(s, "egressProxyInstalled");
        setEgressProxyMode(s.egressProxyMode || "off");
        setEgressProxyAvailable(hasProxyFields);
        if (!instance && !templateMode && hasProxyFields) {
          setForm((f) => ({ ...f, egressProxy: defaultProxyChoice(s.egressProxyMode) }));
        }
        setBuildkitFleetSettings({ values: { defaultBuildEgressPresets: s.defaultBuildEgressPresets || [], ownersMayChangeBuildEgress: s.ownersMayChangeBuildEgress === true } });
      })
      .catch(() => {
        setAgentEgress("open");
        setEgressProxyMode("off");
        setEgressProxyAvailable(false);
        setBuildkitFleetSettings(null);
      });

    if (instance) {
      const s = instance.spec;
      const initialForm = templateMode ? templateInstanceToForm(s, EMPTY_FORM) : specToForm(s, EMPTY_FORM, NONE);
      if (templateMode) {
        initialForm.name = "";
        initialForm.ingressHost = "";
        setTemplateDetails({ name: templateMode.template?.name || "", description: templateMode.template?.description || "", shared: templateMode.template?.shared === true });
        setParameterModes(Object.fromEntries((templateMode.template?.parameters || []).filter((p) => ["taskInstructions", "repos", "tags"].includes(p.field)).map((p) => [p.field, { mode: p.required ? "required" : "optional", allowed: p.allowed || [], allowedMode: p.allowed?.length ? "list" : "any" }])));
        const credentialsParam = templateMode.template?.parameters?.find((p) => p.field === "credentials");
        setTemplateCredentialNeeds((credentialsParam?.needs || []).map((need) => ({ ...need, key: need.id, anyKeys: (need.anyKeys || []).join(", "), envVar: need.envVar || "", help: need.help || "" })));
        setTemplateGatewayOpen((templateMode.template?.parameters || []).some((p) => p.field === "llmGateway"));
        const repoParameter = templateMode.template?.parameters?.find((p) => p.field === "repos");
        setParameterRepoRows((repoParameter?.allowed?.length ? repoParameter.allowed : s.repos || []).map((repo, index) => ({ key: `parameter-${index}`, url: repo.url || "", ref: repo.branch || repo.ref || "" })));
      } else {
        setTemplateDetails({ name: "", description: "", shared: false });
        setParameterModes({});
        setParameterRepoRows([]);
        setTemplateCredentialNeeds([]);
        setTemplateGatewayOpen(false);
      }
      setForm(initialForm);
      initialFormRef.current = initialForm;
      setOriginalOpencodeJson(s.opencodeConfigJson || "");
    } else {
      setForm(EMPTY_FORM);
      setParameterRepoRows([]);
      setTemplateDetails({ name: "", description: "", shared: false });
      setParameterModes({});
      setTemplateCredentialNeeds([]);
      setTemplateGatewayOpen(false);
      initialFormRef.current = EMPTY_FORM;
      setOriginalOpencodeJson("");
      autoFillImage("opencode");
    }
    // Keyed on the values, not the wrapper objects: callers pass
    // `instance={{ spec }}` and `templateMode={{ ... }}` as literals, so
    // depending on them reset the form (and the step) on every parent
    // render (#918).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, instance?.spec, templateMode?.template]);

  // Pre-fill Default egress presets on create once the catalog loads
  // (#885, reviewer point 2). Only when the user hasn't touched the
  // Network step yet.
  useEffect(() => {
    if (instance || egressPresets.length === 0 || networkStepTouched.current) return;
    const defaults = presetNamesForProxy(egressPresets, form.egressProxy);
    if (defaults.length > 0) {
      setForm((f) => ({ ...f, egressPresets: defaults }));
    }
    // Also pre-fill build egress from fleet settings.
    if (buildkitFleetSettings?.values?.defaultBuildEgressPresets) {
      setForm((f) => ({ ...f, buildEgressPresets: buildkitFleetSettings.values.defaultBuildEgressPresets }));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [egressPresets, buildkitFleetSettings, !!instance, form.egressProxy]);

  useEffect(() => {
    const sequence = ++modelCheckSequence.current;
    setEgressProxyModelCheck(null);
    const url = form.llmBaseUrl.trim();
    if (!egressProxyAvailable || !form.egressProxy || !url) return undefined;
    const timer = setTimeout(() => {
      api.checkEgressProxy({ url, egressPresets: form.egressPresets, noProxy: form.noProxy })
        .then((result) => { if (modelCheckSequence.current === sequence) setEgressProxyModelCheck(result); })
        .catch(() => { if (modelCheckSequence.current === sequence) setEgressProxyModelCheck(null); });
    }, 400);
    return () => clearTimeout(timer);
  }, [egressProxyAvailable, form.egressProxy, form.llmBaseUrl, form.egressPresets, form.noProxy]);

  // The image the dialog filled in from the definition/defaults. Sent on
  // create only if the user changed it: an unchanged default isn't an
  // override, so the agent keeps following its definition (#640).
  const autoFilledImage = useRef({ repository: "", tag: "" });

  async function autoFillImage(agentType) {
    const definitionImage = definitionFor(agentDefinitions, agentType)?.install?.image || "";
    if (definitionImage) {
      const digest = definitionImage.includes("@");
      const separator = definitionImage.lastIndexOf(":");
      const hasTag = !digest && separator > definitionImage.lastIndexOf("/");
      const filled = {
        repository: hasTag ? definitionImage.slice(0, separator) : definitionImage,
        tag: hasTag ? definitionImage.slice(separator + 1) : "",
      };
      autoFilledImage.current = filled;
      setForm((f) => ({ ...f, imageRepository: filled.repository, imageTag: filled.tag }));
    }
    try {
      const defaults = await api.getAgentDefaults();
      const match = defaults.find((d) => d.agentType === agentType);
      if (match) {
        autoFilledImage.current = { repository: match.repository, tag: match.tag };
        setForm((f) => ({ ...f, imageRepository: match.repository, imageTag: match.tag }));
      }
    } catch {
      // non-fatal convenience fill-in, same as the vanilla UI
    }
  }

  // Internal: apply an agent type change without clearing the mode notice.
  // Called by handleModeChange so the notice survives the re-selection.
  function applyAgentType(value) {
    setForm((f) => ({
      ...f,
      agentType: value,
      restoreConfigFrom: NONE,
    }));
    setCapabilities((prev) => pruneCapabilities(prev, catalog, value, form.mode));
    if (!editingName) {
      if (definitionFor(agentDefinitions, value)?.install?.npm) {
        setForm((f) => ({ ...f, imageRepository: "", imageTag: "" }));
      } else {
        autoFillImage(value);
      }
    }
  }

  // User-facing: called when the user clicks a tile. Resets the mode
  // notice because the user is actively choosing a different agent.
  function handleAgentTypeChange(value) {
    setModeAgentNotice("");
    applyAgentType(value);
  }

  function handleModeChange(value) {
    setForm((f) => ({ ...f, mode: value, restoreConfigFrom: NONE }));
    const resolved = resolveSelectionForMode(agentDefinitions, form.agentType, value);
    if (resolved.cleared) {
      const oldDef = agentDefinitions?.find((d) => d.agentType === form.agentType);
      const oldName = oldDef?.displayName || form.agentType;
      if (resolved.agentType) {
        const newDef = agentDefinitions?.find((d) => d.agentType === resolved.agentType);
        const newName = newDef?.displayName || resolved.agentType;
        setModeAgentNotice(`${oldName} doesn't run in ${value} mode, so the agent was changed to ${newName}.`);
        applyAgentType(resolved.agentType);
      } else {
        setModeAgentNotice(`${oldName} doesn't run in ${value} mode, so pick an agent.`);
        applyAgentType("");
      }
    }
    setCapabilities((prev) => pruneCapabilities(prev, catalog, resolved.agentType, value));
  }

  // The LLM gateway select (mockup 01-agent): none, a saved endpoint, or custom.
  function handleLlmChoice(value) {
    if (value === "none") {
      setSelectedEndpoint(CUSTOM_ENDPOINT);
      setLlmCustomOpen(false);
      setForm((f) => ({ ...f, llmBaseUrl: "", llmModels: "" }));
      return;
    }
    if (value === CUSTOM_ENDPOINT) {
      setSelectedEndpoint(CUSTOM_ENDPOINT);
      setLlmCustomOpen(true);
      return;
    }
    handleEndpointSelect(value);
  }

  function handleEndpointSelect(value) {
    setSelectedEndpoint(value);
    if (value === CUSTOM_ENDPOINT) return;
    const match = llmEndpoints.find((e) => e.name === value);
    if (!match) return;
    setForm((f) => ({
      ...f,
      llmBaseUrl: match.baseUrl,
      llmModels: (match.models || []).join("\n"),
      ...(!editingName && !llmSetDefaultTouched.current ? { llmSetDefault: true } : {}),
    }));
  }

  function handleHarnessImageSelect(value) {
    setSelectedHarnessImage(value);
    setToolboxPinned(false);
    if (value === CUSTOM_HARNESS_IMAGE) return;
    const match = harnessToolImages.find((img) => img.name === value);
    if (!match) return;
    setForm((f) => ({ ...f, toolsImageRepository: match.repository, toolsImageTag: match.tag }));
  }

  function toggleEnvCred(credential, checked) {
    setForm((f) => {
      if (checked) {
        return {
          ...f,
          envCredentialIds: [...f.envCredentialIds, credential.id],
          envCredentialNames: [...f.envCredentialNames, credential.name],
        };
      }
      const index = f.envCredentialIds.indexOf(credential.id);
      return {
        ...f,
        envCredentialIds: f.envCredentialIds.filter((id) => id !== credential.id),
        envCredentialNames: f.envCredentialNames.filter((_, i) => i !== index),
      };
    });
  }

  function hostFieldProps(field, key) {
    return {
      value: form[field],
      onChange: (v) => {
        setHostTouched((t) => ({ ...t, [key]: true }));
        setHostExposed((h) => ({ ...h, [key]: false }));
        setHostWarnings([]);
        setForm((f) => ({ ...f, [field]: v }));
      },
      touched: hostTouched[key],
      onReset: () => {
        setHostTouched((t) => ({ ...t, [key]: false }));
        setForm((f) => ({ ...f, [field]: "" }));
      },
      editing: !!editingName,
      domain,
      exposeByDefault,
      exposed: hostExposed[key],
      onExpose: (enabled) => setHostExposed((h) => ({ ...h, [key]: enabled })),
    };
  }

  function formatConflictWarnings(warnings) {
    return warnings.map((c) => {
      if (c.type === "DuplicateHost") return `Duplicate host: ${c.host} is used by ${c.field} and ${c.conflictsWith?.name || "another field"}`;
      let msg = `Host conflict: ${c.host} (${c.field}) conflicts with ${c.conflictsWith?.kind} ${c.conflictsWith?.namespace}/${c.conflictsWith?.name}`;
      if (c.conflictsWith?.instance) msg += ` (agent "${c.conflictsWith.instance}")`;
      return msg;
    });
  }

  function buildTemplateInstancePayload() {
    const payload = buildPayload(true);
    payload.capabilities = omitUnchosenTemplateDelivery(payload.capabilities, {
      defaultMode: deliveryDefault,
      baseline: capabilitiesBaseline,
      touched: deliveryTouched,
    });
    const selected = harnessToolImages.find((image) => image.name === selectedHarnessImage);
    return templateInstanceWithToolboxName(payload, selected);
  }

  const effectiveIngressAuth = editingId
    ? form.ingressAuth
    : ingressAuthForCreate(form.ingressAuth, surfaceAuthDefault, surfaceAuthAvailable);

  function buildPayload(forCreate) {
    // Terminal-only definitions expose ingress through their terminal surface.
    const terminalOnly = activeDefinition?.interactive?.web !== true;
    const imageUnchanged = forCreate && form.imageRepository === autoFilledImage.current.repository && form.imageTag === autoFilledImage.current.tag;
    const payload = {
      tags: form.tags,
      deletionProtection: form.deletionProtection,
      runtimeClassName: form.runtimeClassName === NONE ? "" : form.runtimeClassName,
      readOnlyRootFilesystem: form.readOnlyRootFilesystem,
      imageRepository: imageUnchanged ? "" : form.imageRepository,
      imageTag: imageUnchanged ? "" : form.imageTag,
      toolsImageRepository: form.toolsImageRepository,
      toolsImageTag: form.toolsImageTag,
      storageConfigSize: form.storageConfigSize,
      storageDataSize: form.storageDataSize,
      storageWorkspaceSize: form.storageWorkspaceSize,
      storageHomeSize: form.storageHomeSize,
      keepHomeFolders: form.mode !== "task" ? form.keepHomeFolders : undefined,
      workspaceVolume: form.mode === "task" ? form.workspaceVolume : "",
      ...resourcePayload(form),
      volumeRetentionPolicy: form.volumeRetentionPolicy,
      serverPassword: form.serverPassword,
      opencodeConfigJson: form.opencodeConfigJson,
      llmBaseUrl: form.llmBaseUrl,
      llmModels: form.llmModels.split("\n").map((l) => l.trim()).filter(Boolean),
      sshCredentialId: form.sshCredentialId === NONE ? "" : form.sshCredentialId,
      sshCredentialName: form.sshCredentialName === NONE ? "" : form.sshCredentialName,
      envCredentialIds: form.envCredentialIds,
      envCredentialNames: form.envCredentialNames.map((name, index) => name === form.envCredentialIds[index] ? "" : name),
      fileCredentialIds: form.fileCredentialIds,
      fileCredentialNames: form.fileCredentialNames,
      ...customEnvPayload(form.customEnv, initialFormRef.current.customEnv || [], forCreate),
      ...nodeSchedulingPayload(allowNodeScheduling, form.nodeSelectorRows, form.tolerations),
      ...customPodLabelsPayload(allowCustomPodLabels, form.customPodLabelRows),
      customSkills: form.customSkills,
    };
    if (!terminalOnly) {
      payload.ingressHost = form.ingressHost;
    }
    if (activeDefinition?.adapter === "opencode") {
      if (effectiveIngressAuth) payload.ingressAuth = effectiveIngressAuth;
    }
    if (forCreate) {
      payload.capabilities = createCapabilitiesPayload(dropBuiltInCapabilities(capabilities, catalog, form.agentType), form.mode);
    } else {
      payload.capabilities = updateCapabilitiesPayload(capabilitiesBaseline, dropBuiltInCapabilities(capabilities, catalog, form.agentType), form.agentType);
    }
    const chosenToolboxImage = harnessToolImages.find((image) => image.name === selectedHarnessImage);
    if (capabilities.toolbox && chosenToolboxImage && shouldSendToolboxFollowChoice({ forCreate, pinned: toolboxPinned, selectedImageId: chosenToolboxImage.id, followedImageId: instance?.spec?.followedToolboxImageId, templateMode: !!templateMode })) {
      payload.capabilities = { ...(payload.capabilities || {}), toolbox: { ...(payload.capabilities?.toolbox || {}), image: chosenToolboxImage.name } };
      payload.toolsImageRepository = "";
      payload.toolsImageTag = "";
    } else if (!templateMode && !forCreate && toolboxPinned) {
      payload.pinToolsImage = true;
    }
    const egressProxyFields = egressProxyPayload({
      mode: egressProxyMode,
      restricted: agentEgress === "restricted",
      proxyOn: form.egressProxy,
      noProxy: form.noProxy,
      presets: form.egressPresets,
      original: { ...instance?.spec, egressPresets: instance?.spec?.egressPresets || [] },
      forCreate,
    });
    Object.assign(payload, egressProxyFields);
    // Build and child preset settings are relevant in Restricted mode and
    // for an agent using the proxy (direct exceptions and child scope).
    if (agentEgress === "restricted" || (egressProxyAvailable && form.egressProxy)) {
      if (forCreate) {
        const caps = payload.capabilities || {};
        if (form.buildEgressPresets.length > 0) {
          caps.buildkit = { ...(caps.buildkit || {}), buildEgressPresets: form.buildEgressPresets };
        }
        if (form.childEgressPresets.length > 0) {
          caps["agenthive-access"] = { ...(caps["agenthive-access"] || {}), childEgressPresets: form.childEgressPresets };
        }
        payload.capabilities = caps;
      } else {
        // Edit: only send capability changes when the values actually changed.
        const origBuildEgress = instance?.spec?.capabilities?.buildkit?.buildEgressPresets || [];
        const origChildEgress = instance?.spec?.capabilities?.["agenthive-access"]?.childEgressPresets || [];
        const caps = payload.capabilities || {};
        if (JSON.stringify(form.buildEgressPresets) !== JSON.stringify(origBuildEgress)) {
          caps.buildkit = { ...(caps.buildkit || {}), buildEgressPresets: form.buildEgressPresets };
        }
        if (JSON.stringify(form.childEgressPresets) !== JSON.stringify(origChildEgress)) {
          caps["agenthive-access"] = { ...(caps["agenthive-access"] || {}), childEgressPresets: form.childEgressPresets };
        }
        payload.capabilities = caps;
      }
    }
    if (forCreate) {
      payload.name = form.name;
      payload.agentType = form.agentType;
      for (const [field, key] of HOST_FIELDS) {
        if (!hostTouched[key]) delete payload[field];
      }
      if (form.mode !== "task" && !exposeByDefault) {
        const defaults = [];
        for (const [_, key, surface] of HOST_FIELDS) {
          if (hostExposed[key]) defaults.push(surface);
        }
        if (defaults.length > 0) payload.defaultHosts = defaults;
      }
      payload.restoreConfigFromId = form.restoreConfigFrom === NONE ? "" : form.restoreConfigFrom;
      payload.repos = form.repos.map((r) => ({ url: r.url.trim(), ref: (r.ref || "").trim() }));
      payload.cloneIntoSubdir = form.repos.length === 1 && form.cloneIntoSubdir;
      payload.llmSetDefault = llmChoice !== "none" && form.llmSetDefault;
      payload.mode = form.mode;
      if (form.mode === "task") {
        payload.taskInstructions = form.taskInstructions;
        payload.ingressHost = "";
      }
    } else {
      // Update: send host fields as pointers (nil=keep, ""=remove).
      for (const [field, key] of HOST_FIELDS) {
        if (!hostTouched[key]) delete payload[field];
      }
      payload.opencodeConfigJson =
        form.opencodeConfigJson !== originalOpencodeJson ? form.opencodeConfigJson : undefined;
      // storageHomeSize: only send when changed; cleared sends "".
      if (form.storageHomeSize === (instance?.spec?.storageHomeSize || "")) {
        delete payload.storageHomeSize;
      }
      // keepHomeFolders: only send when changed; emptied list sends [].
      if (JSON.stringify(form.keepHomeFolders) !== JSON.stringify(instance?.spec?.keepHomeFolders || [])) {
        payload.keepHomeFolders = form.keepHomeFolders;
      } else {
        delete payload.keepHomeFolders;
      }
    }
    return stripOpencodeSeedUpdateFields(payload, forCreate, activeDefinition?.adapter);
  }

  function handlePrecheckError(err) {
    if (err.status === 403 && err.fields) {
      setGatedFields(err.fields);
      setError(err.message || "Not allowed for your role");
    } else {
      setGatedFields([]);
      setError(err.message);
    }
  }

  function customiseCurrentTemplate() {
    if (!selectedTemplate) return;
    const formData = templateInstanceToForm(selectedTemplate.instance, EMPTY_FORM);
    const { overrides, registryCredentialIds } = customiseTemplate(selectedTemplate, templateValues, creds, llmEndpoints);
    setForm((current) => ({ ...current, ...formData, ...overrides, name: current.name }));
    const templateCapabilities = capabilitiesFromInstance({ spec: withDefaultCapabilities(selectedTemplate.instance) });
    const toolboxImage = toolboxForTemplate(selectedTemplate.instance, harnessToolImages);
    if (toolboxImage) {
      if (templateCapabilities.toolbox) delete templateCapabilities.toolbox.image;
      setSelectedHarnessImage(toolboxImage.name);
      setForm((current) => ({ ...current, toolsImageRepository: toolboxImage.repository, toolsImageTag: toolboxImage.tag }));
    }
    if (selectedTemplate.instance?.capabilities?.buildkit || registryCredentialIds.length) {
      templateCapabilities.buildkit = { ...(templateCapabilities.buildkit || {}), registryCredentialIds };
    }
    setCapabilities(templateCapabilities);
    setCustomisingTemplate(selectedTemplate.name);
    setError("");
    setShowTemplateRequiredErrors(false);
    setCreateView("blank");
    setActiveStep(0);
  }

  async function handleSubmit(ev) {
    ev.preventDefault();
    setError("");

    if (createView === "template") {
      if (!selectedTemplate) { setError("Pick a template first."); return; }
      if (templateBlockedReason) { setError(templateBlockedReason); return; }
      const missingCredentials = missingRequiredTemplateCredentials(selectedTemplate, templateValues, creds);
      if (missingCredentials.length) { setShowTemplateRequiredErrors(true); setError("Choose the credentials marked as required"); return; }
      const body = buildTemplateDeployBody(selectedTemplate, form.name, templateValues);
      setSubmitting(true);
      try {
        await api.checkCreateInstance(body);
        onCreate(body);
        onOpenChange(false);
      } catch (err) { setError(err.status === 403 && err.fields?.length ? `This template uses ${err.fields.join(", ")}, which you can't use.` : err.message); }
      finally { setSubmitting(false); }
      return;
    }

    if (blocked) {
      if (firstStep !== null) setActiveStep(firstStep);
      return;
    }

    const nodeSchedulingError = allowNodeScheduling ? validateNodeSchedulingRows(form.nodeSelectorRows, form.tolerations) : "";
    if (nodeSchedulingError) {
      setActiveStep(0);
      setError(nodeSchedulingError);
      return;
    }

    const customPodLabelError = allowCustomPodLabels ? validateCustomPodLabelRows(form.customPodLabelRows) : "";
    if (customPodLabelError) {
      setActiveStep(0);
      setError(customPodLabelError);
      return;
    }

    if (opencodeJsonError) {
      setActiveStep(0);
      setError("opencode.json is not valid JSON -- fix it before saving.");
      return;
    }

    // A missing name doesn't disable Create; clicking it shows why.
    if (!dialogName.trim()) {
      setNameTouched(true);
      setError("Name is required");
      return;
    }

    if (templateMode) {
      setSubmitting(true);
      try {
        const instancePayload = buildTemplateInstancePayload();
        const template = buildTemplatePayload({
          ...templateDetails,
          instance: instancePayload,
          modes: parameterModes,
          repoRows: parameterRepoRows.map(({ url, ref }) => ({ url, branch: ref })),
          credentialNeeds: templateCredentialNeeds,
          gatewayOpen: templateGatewayOpen,
        });
        await templateMode.onSaved(template);
      } catch (err) {
        setError(err.message);
      } finally {
        setSubmitting(false);
      }
      return;
    }

    const isCreate = !editingName;
    const confirmed = hostWarnings.length > 0; // the user clicked "Create anyway" / "Save anyway"

    if (!isCreate && onlyDeletionProtectionChanged(form, initialFormRef.current, instance.spec)) {
      setSubmitting(true);
      try {
        const updated = await api.setDeletionProtection(editingId, form.deletionProtection);
        onSaved(updated);
      } catch (err) {
        setError(err.message);
        setSubmitting(false);
      }
      return;
    }

    // The precheck is awaited so errors surface before the dialog closes
    // (AGENTS.md: "A dialog shouldn't close before a fast, knowable failure
    // comes back"). Errors always stop the save; hostname warnings stop it
    // unless the user already confirmed them.
    setSubmitting(true);
    try {
      const res = isCreate
        ? await api.checkCreateInstance(buildPayload(true))
        : await api.checkUpdateInstance(editingId, buildPayload(false));
      const warnings = res?.warnings || [];
      if (warnings.length > 0 && !confirmed) {
        setHostWarnings(formatConflictWarnings(warnings));
        setSubmitting(false);
        return;
      }
    } catch (err) {
      handlePrecheckError(err);
      setSubmitting(false);
      return;
    }
    setHostWarnings([]);

    if (isCreate) {
      setSubmitting(false);
      onCreate(buildPayload(true));
      return;
    }

    // Save (Edit): `submitting` stays on until the apply finishes.
    let accepted = null;
    try {
      accepted = await api.updateInstance(editingId, buildPayload(false));
      setApplying(true);
      const ctrl = new AbortController();
      waitAbort.current = ctrl;
      setProgress(null);
      const updated = await api.waitForRequest(editingId, accepted.requestId, {
        signal: ctrl.signal,
        onProgress: (inst) => setProgress(inst.stepsRequestId === accepted.requestId ? inst.steps : null),
      });
      onSaved(updated);
    } catch (err) {
      if (err.name === "AbortError") return;
      setError(
        accepted
          ? `Saved, but applying it failed -- AgentHive keeps retrying; fix it here and save again: ${err.message}`
          : err.message
      );
    } finally {
      waitAbort.current = null;
      setApplying(false);
      setSubmitting(false);
    }
  }

  const showOpencodeOnly = activeDefinition?.adapter === "opencode";
  const llmChoice = selectedEndpoint !== CUSTOM_ENDPOINT
    ? selectedEndpoint
    : (llmCustomOpen || form.llmBaseUrl.trim() || form.llmModels.trim()) ? CUSTOM_ENDPOINT : "none";
  const toolboxOff = !Object.hasOwn(capabilities, "toolbox");
  // Things turned on that the minimal runtime can't serve -- the backend
  // rejects saving with any of these while the toolbox is off.
  const toolboxConflicts = toolboxOff
    ? [
        form.repos.length > 0 && !editingName && "repositories",
        form.sshCredentialId !== NONE && "the SSH deploy key",
        ...Object.keys(capabilities).filter((id) => {
          const cap = catalog.find((c) => c.id === id);
          return cap?.requires?.toolbox;
        }).map((id) => catalog.find((c) => c.id === id)?.displayName || id),
      ].filter(Boolean)
    : [];
  // Helper: check if a field was flagged by a 403 (issue #228).
  const isGated = (field) => gatedFields.includes(field);

  // Read-only clone summary for the edit view -- the server's resolved
  // plan (Instance.cloneTargets), which also covers legacy single-repo
  // instances.
  const cloneTargets = (editingName && instance?.cloneTargets) || [];
  // A one-shot task has no human in the loop and exits once it's done --
  // none of the fields these gate (a persistent web UI/IDE/terminal host
  // to expose) mean anything for it. The backend rejects the same
  // combination at Create time -- this just keeps the form from
  // offering something that would fail.
  const showPersistentOnly = form.mode !== "task";
  const willExposeHost = (field, key) => Boolean(form[field].trim()) || (
    !editingName && (
      hostExposed[key] ||
      (exposeByDefault && !hostTouched[key])
    )
  );
  const willExposeServer = hasPasswordProtectedServerURL({
    opencodeAdapter: activeDefinition?.adapter === "opencode",
    terminalIsMain: activeDefinition?.interactive?.terminal === true && activeDefinition?.interactive?.web !== true,
    webUiExternal: willExposeHost("ingressHost", "ingress"),
    webUiAuth: effectiveIngressAuth,
    terminalExternal: capabilities.terminal?.tty?.external === true,
    terminalAuth: capabilities.terminal?.tty?.auth,
  });
  const podSecurity = { level: "restricted", reason: "" };

  // Left-nav sections -- each maps 1:1 to what used to be a top-level
  // Field/Fieldset/CollapsibleFieldset in the old single scrolling form.
  // "visible" mirrors exactly the conditions those elements used to be
  // shown/hidden under; a hidden section simply doesn't appear in the nav.
  const opencodeJsonError =
    activeDefinition?.adapter === "opencode" ? validateOpencodeJson(form.opencodeConfigJson) : null;
  const opencodeReadOnly = opencodeIsReadOnly(!!editingName, activeDefinition?.adapter);
  const opencodeConfigPath = opencodeConfigDisplayPath(activeDefinition);

  const sectionDefs = [
    { id: "basics", label: "Basics", visible: true },
    { id: "image", label: "Image & tools", visible: true },
    { id: "storage", label: "Storage & exposure", visible: true },
    { id: "repo", label: "Repository", visible: !editingName || cloneTargets.length > 0 },
    { id: "ide", label: "code-server IDE", visible: showPersistentOnly },
    { id: "browser", label: "Browser (Chromium)", visible: true },
    { id: "terminal", label: "Terminal (ttyd)", visible: showOpencodeOnly && showPersistentOnly },
    { id: "build", label: "Docker build", visible: true },
    { id: "sandbox", label: "Kubernetes sandbox", visible: true },
    { id: "llm", label: "LLM provider", visible: true },
    { id: "opencodeJson", label: "opencode.json", visible: showOpencodeOnly },
    { id: "secrets", label: "Secrets", visible: true },
    { id: "customSkills", label: "Custom skills", visible: !(editingName && form.mode === "task") },
  ];
  const visibleSections = sectionDefs.filter((s) => s.visible);
  const STEPS = [
    { id: "agent", label: "Agent", sub: "type, mode, LLM", sections: ["basics", "llm", "image", "storage", "opencodeJson"], stepperId: "agent" },
    { id: "repos", label: "Repositories", sub: "cloned at creation", sections: ["repo"], stepperId: "repos" },
    { id: "caps", label: "Capabilities", sub: "what runs alongside", sections: [], stepperId: "caps" },
    { id: "skills", label: "Skills", sub: "library skills", sections: ["customSkills"], stepperId: "skills" },
    { id: "creds", label: "Credentials", sub: "keys, env secrets", sections: ["secrets"], stepperId: "creds" },
    ...(shouldShowNetworkStep(agentEgress, egressProxyAvailable, egressProxyMode) ? [{ id: "network", label: "Network", sub: "egress presets", sections: [], stepperId: "network" }] : []),
    ...(templateMode ? [{ id: "parameters", label: "Parameters", sub: "what deployers fill", sections: [], stepperId: "parameters" }] : []),
    { id: "review", label: "Review", sub: "summary", sections: [], stepperId: "review" },
  ];
  // Advanced opens by itself when something in it needs fixing.
  const showAdvanced = advancedOpen || !!opencodeJsonError;
  const resourceDefault = resourceDefaults.find((row) => row.agentType === form.agentType) || {};
  const resourceErrors = [
    ...[["CPU request", form.resourceRequestsCpu], ["Memory request", form.resourceRequestsMemory], ["CPU limit", form.resourceLimitsCpu], ["Memory limit", form.resourceLimitsMemory]]
      .filter(([, value]) => value && (!isKubernetesQuantity(value) || compareKubernetesQuantities(value, "0") <= 0))
      .map(([label]) => `${label} must be a positive Kubernetes quantity`),
    form.resourceRequestsMemory && form.resourceLimitsMemory && compareKubernetesQuantities(form.resourceRequestsMemory, form.resourceLimitsMemory) > 0
      ? "Memory request must be less than or equal to memory limit" : "",
    form.resourceRequestsCpu && form.resourceLimitsCpu && compareKubernetesQuantities(form.resourceRequestsCpu, form.resourceLimitsCpu) > 0
      ? "CPU request must be less than or equal to CPU limit" : "",
  ].filter(Boolean);
  const volumeInfo = (role) => {
    const stored = instance?.volumes?.[role];
    const detail = liveVolumes?.find((volume) => volume.name === stored?.claimName);
    return stored ? { ...stored, capacity: detail?.size || stored.capacity } : null;
  };
  const storageErrors = [
    ["config", form.storageConfigSize], ["data", form.storageDataSize], ["workspace", form.storageWorkspaceSize],
  ].map(([role, value]) => storageShrinkError(value, volumeInfo(role)?.requestedSize)).filter(Boolean);
  const advancedSummary = ["image", "storage", `cpu ${form.resourceRequestsCpu || resourceDefault.requestsCpu || "default"}, mem ${form.resourceRequestsMemory || resourceDefault.requestsMemory || "default"}/${form.resourceLimitsMemory || resourceDefault.limitsMemory || "default"}`, "runtime class", "agent UI access", showOpencodeOnly && "opencode.json"].filter(Boolean).join(" · ");
  const sectionShown = (id) => STEPS[activeStep].sections.includes(id) && visibleSections.some((s) => s.id === id);
  const stepHasError = (index) => {
    const step = STEPS[index];
    if (step.id === "agent" && allowCustomPodLabels && validateCustomPodLabelRows(form.customPodLabelRows)) return true;
    if (step.id === "agent") return !!opencodeJsonError || resourceErrors.length > 0 || storageErrors.length > 0 || (allowNodeScheduling && !!validateNodeSchedulingRows(form.nodeSelectorRows, form.tolerations)) || (form.mode === "task" && !form.taskInstructions.trim() && !(templateMode && parameterModes.taskInstructions?.mode === "required")) || (!editingName && !form.agentType);
     if (step.id === "creds") return missingRefs.some((ref) => ref.includes("Secrets")) || missingFile.length > 0 || missingRequiredEnvKeys.length > 0 || !!validateCustomEnvRows(form.customEnv);
     if (step.id === "skills") return missingSkills.length > 0;
     if (step.id === "repos") return !toolboxOff && form.repos.some((repo) => !repo.url.trim());
     if (step.id === "caps") return (missingRegistry.length > 0) || (toolboxOff && Object.keys(capabilities).some((id) => {
       const cap = catalog.find((c) => c.id === id);
        return cap?.requires?.toolbox;
      })) || ((!editingName || form.toolsImageRepository !== (instance?.spec?.toolsImageRepository || "") || form.toolsImageTag !== (instance?.spec?.toolsImageTag || "") || JSON.stringify(Object.keys(capabilities).sort()) !== JSON.stringify(Object.keys(capabilitiesBaseline).sort())) && Object.keys(capabilities).some((id) => missingToolReason(catalog.find((cap) => cap.id === id), harnessToolImages.find((img) => img.repository === form.toolsImageRepository && img.tag === form.toolsImageTag))));
     return false;
  };
  const stepChanged = (index) => {
    if (!instance) return false;
    const spec = instance.spec;
    const step = STEPS[index];
    if (step.id === "agent" && allowCustomPodLabels && customPodLabelsChanged(form.customPodLabelRows, spec.labels || {})) return true;
    if (step.id === "agent") return toolboxFollowModeChanged({ templateMode, pinned: toolboxPinned, followedImageId: spec.followedToolboxImageId }) || (allowNodeScheduling ? JSON.stringify(nodeSchedulingPayload(true, form.nodeSelectorRows, form.tolerations)) !== JSON.stringify(nodeSchedulingPayload(true, Object.entries(spec.nodeSelector || {}).map(([key, value]) => ({ key, value })), spec.tolerations || [])) : Object.keys(spec.nodeSelector || {}).length > 0 || (spec.tolerations || []).length > 0) || tagsChanged(form.tags, spec.tags || []) || deletionProtectionChanged(form, spec) || form.readOnlyRootFilesystem !== (spec.readOnlyRootFilesystem === true) || form.runtimeClassName !== (spec.runtimeClassName || NONE) || form.imageRepository !== (spec.imageRepository || "") || form.imageTag !== (spec.imageTag || "") || form.toolsImageRepository !== (spec.toolsImageRepository || "") || form.toolsImageTag !== (spec.toolsImageTag || "") || form.storageConfigSize !== (spec.storageConfigSize || "") || form.storageDataSize !== (spec.storageDataSize || "") || form.storageWorkspaceSize !== (spec.storageWorkspaceSize || "") || form.storageHomeSize !== (spec.storageHomeSize || "") || JSON.stringify(form.keepHomeFolders) !== JSON.stringify(spec.keepHomeFolders || []) || form.resourceRequestsCpu !== (spec.resourceRequestsCpu || "") || form.resourceRequestsMemory !== (spec.resourceRequestsMemory || "") || form.resourceLimitsCpu !== (spec.resourceLimitsCpu || "") || form.resourceLimitsMemory !== (spec.resourceLimitsMemory || "") || form.volumeRetentionPolicy !== (spec.volumeRetentionPolicy || "") || (!opencodeReadOnly && (form.llmBaseUrl !== (spec.llmBaseUrl || "") || form.llmModels !== (spec.llmModels || []).join("\n") || form.opencodeConfigJson !== (spec.opencodeConfigJson || "")));
    if (step.id === "repos") return false;
    if (step.id === "caps") return JSON.stringify(Object.keys(capabilities).sort()) !== JSON.stringify(Object.keys(capabilitiesBaseline).sort()) || JSON.stringify(updateCapabilitiesPayload(capabilitiesBaseline, capabilities, form.agentType)) !== JSON.stringify({});
    if (step.id === "skills") return JSON.stringify([...form.customSkills].sort()) !== JSON.stringify([...(spec.customSkills || [])].sort());
    if (step.id === "creds") return JSON.stringify([...form.fileCredentialIds].sort()) !== JSON.stringify([...(spec.fileCredentialIds || spec.fileCredentialNames || [])].sort()) || form.sshCredentialId !== (spec.sshCredentialId || spec.sshCredentialName || NONE) || JSON.stringify([...form.envCredentialIds].sort()) !== JSON.stringify([...(spec.envCredentialIds || spec.envCredentialNames || [])].sort()) || JSON.stringify(form.customEnv || []) !== JSON.stringify((spec.env || []).map(({ name, value }) => ({ name, value }))) || JSON.stringify([...registryCredentialIds].sort()) !== JSON.stringify([...(spec.capabilities?.buildkit?.registryCredentialIds || [])].sort());
    if (step.id === "network") return proxySettingsChanged(form, spec) || JSON.stringify([...form.egressPresets].sort()) !== JSON.stringify([...(spec.egressPresets || [])].sort()) || JSON.stringify([...form.buildEgressPresets].sort()) !== JSON.stringify([...(spec.capabilities?.buildkit?.buildEgressPresets || [])].sort()) || JSON.stringify([...form.childEgressPresets].sort()) !== JSON.stringify([...(spec.capabilities?.["agenthive-access"]?.childEgressPresets || [])].sort());
    return false;
  };
  const hasChanges = STEPS.some((_, i) => stepChanged(i));

  const dialogName = templateMode ? templateDetails.name : form.name;
  const nameErrors = [
    !dialogName.trim() ? "Name is required" : !templateMode && !/^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(dialogName) ? "Name: lowercase letters, digits and '-'" : "",
    // A precheck collision (name, existing instance, namespace) shows
    // under the name in the header too (mockup: "try acme-api").
    error && /name|already exists/i.test(error) ? error : "",
  ].filter(Boolean);
  const nameError = nameTouched || editingName ? nameErrors[0] : "";
  const stepStatuses = STEPS.map((step, i) => {
    if (stepHasError(i) || (step.id === "agent" && nameError)) return "error";
    if (step.id === "creds" && form.repos.length > 0 && form.sshCredentialId === NONE) return "warning";
    return "";
  });
  const blockingStepStatuses = STEPS.map((step, i) => {
    if (stepHasError(i)) return "error";
    if (step.id === "creds" && form.repos.length > 0 && form.sshCredentialId === NONE) return "warning";
    return "";
  });
  const { blocked, firstStep, target: blockingTarget, message: blockingMessage } = computeBlockingState(STEPS, blockingStepStatuses, nameErrors, !!editingName);

  useEffect(() => {
    // Steps rendered by their own component (Capabilities, Review) have no
    // sections; only a step whose sections are all hidden falls back.
    const sections = STEPS[activeStep].sections;
    if (sections.length > 0 && !sections.some((id) => visibleSections.some((s) => s.id === id))) {
      setActiveStep(0);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeStep, form.agentType, form.mode, editingName, cloneTargets.length]);

  function handleStepChange(stepperId) {
    const index = STEPS.findIndex((s) => s.stepperId === stepperId);
    if (index >= 0) {
      setActiveStep(index);
      setVisitedSteps((prev) => {
        const next = new Set(prev);
        next.add(stepperId);
        return next;
      });
    }
  }

  function handleNameChange(value) {
    setNameTouched(true);
    // A precheck collision or "Name is required" belongs to the old name:
    // keeping it would block Create after the name is fixed.
    setError((e) => (e && /name|already exists/i.test(e) ? "" : e));
    if (templateMode) setTemplateDetails((d) => ({ ...d, name: value }));
    else setForm((f) => ({ ...f, name: value }));
  }

  function goToStep(index) {
    setActiveStep(index);
    const id = STEPS[index].stepperId;
    setVisitedSteps((prev) => {
      const next = new Set(prev);
      next.add(id);
      return next;
    });
  }

  // Step titles' lead lines, worded as in docs/design/245/mockup.html.
  const stepIntros = {
    agent: editingName
      ? "The essentials. The agent and mode were set at creation."
      : templateMode
        ? "Same steps as New instance, plus Parameters. What you choose here is fixed for every agent created from the template, unless you open it on the Parameters step."
        : "The essentials. With the defaults below, you can create the agent right after this step; the name is up in the header.",
    repos: editingName
      ? "Cloned when the agent was created. Editing the agent never re-clones."
      : "Git repositories cloned into the agent's workspace once, when it's created. Optional: without one, the workspace starts empty.",
    caps: "What gets deployed next to the agent. Add one from the catalog, configure it here, then add another. Each one is a hex in the preview.",
    skills: <>Instructions the agent can read, one <code className="rounded bg-muted px-1 text-[12px]">SKILL.md</code> each. <b className="font-semibold text-foreground">View</b> shows exactly what the agent will get.</>,
    creds: "Attach saved credentials. Values are write-only: only names and variable names are ever shown.",
    network: "Choose how this agent connects to the internet and your network.",
    parameters: "Choose which fields people (and orchestrators) fill in when they use this template. Everything else is fixed.",
    review: editingName
      ? "Everything this agent has. Jump to any part to change it; Save is available from every step."
      : "Everything that will be created. Create runs the name/namespace precheck first and keeps this dialog open if it fails.",
  };
  const stepTitle = templateMode ? (templateMode.template ? `Edit template` : "New template") : activeStep === 5 && editingName ? `Edit ${editingName}` : STEPS[activeStep].label;
  // The footer's status line (mockup: left of the buttons).
  const footerMessage = editingName
    ? blocked
      ? blockingMessage
      : ""
    : blocked
      ? blockingMessage
      : !dialogName.trim()
        ? "Give it a name (top) to create; every other step is optional."
        : nameErrors.length
          ? "Fix the name (top) to create."
          : stepStatuses.includes("error")
            ? "Fix the marked steps to create."
            : "Ready: every remaining step is optional.";
  const modelProxyWarning = egressProxyModelCheck?.result === "refused" ? egressProxyModelCheck : null;
  const dialogFooterMessage = modelProxyWarning ? "Check the Network step: this agent couldn't reach its model." : footerMessage;
  const addModelResolution = () => {
    if (!modelProxyWarning) return;
    if (modelProxyWarning.needsNoProxy) {
      const host = modelProxyWarning.host;
      if (host && !form.noProxy.includes(host)) setForm((f) => ({ ...f, noProxy: [...f.noProxy, host] }));
      return;
    }
    const preset = modelProxyWarning.presets?.[0];
    if (preset && !form.egressPresets.includes(preset)) setForm((f) => ({ ...f, egressPresets: [...f.egressPresets, preset] }));
  };
  const activeStepID = STEPS[activeStep]?.id || "agent";
  const helperPlaceID = helperPlaceForDialog({ activeStepID, createView, templateMode, editingName });
  // The form is filled with the default image, so compare with that one.
  const imageBefore = editingName ? { repository: instance?.spec?.imageRepository || "", tag: instance?.spec?.imageTag || "" } : autoFilledImage.current;
  const helperInput = {
    dialog: templateMode ? "Template" : editingName ? "Edit" : "New", agentType: form.agentType, mode: form.mode,
    stepsNeedingFix: stepStatuses.map((status, index) => status ? STEPS[index].label : "").filter(Boolean),
    message: [error, footerMessage].filter(Boolean).join(" "), errorKind: opencodeJsonError ? "opencode-json" : "",
    modelReach: llmChoice === "none" ? "none" : llmChoice === CUSTOM_ENDPOINT ? "custom" : "saved endpoint",
    agentImageChanged: form.imageRepository !== imageBefore.repository || form.imageTag !== imageBefore.tag,
    cpuMemory: [form.resourceRequestsCpu, form.resourceRequestsMemory, form.resourceLimitsCpu, form.resourceLimitsMemory].filter(Boolean).join(" / "),
    volumeSizes: [form.storageConfigSize, form.storageDataSize, form.storageWorkspaceSize].filter(Boolean).join(", "), volumeRetention: form.volumeRetentionPolicy,
    runtimeClass: form.runtimeClassName === NONE ? "default" : form.runtimeClassName, instructionsFilled: Boolean(form.taskInstructions.trim()),
    repositoryCount: form.repos.length, toolboxEnabled: !toolboxOff, enabledCapabilities: Object.keys(capabilities).join(", "),
    toolboxImageLabel: harnessToolImages.find((image) => image.repository === form.toolsImageRepository && image.tag === form.toolsImageTag)?.name || "",
    missingTools: missingToolSummary(capabilities, catalog, harnessToolImages.find((image) => image.repository === form.toolsImageRepository && image.tag === form.toolsImageTag)), skillCount: form.customSkills.length, missingSkills: missingSkills.length,
    sshKeyAttached: form.sshCredentialId !== NONE, envEntryCount: form.envCredentialIds.length + (form.customEnv?.length || 0),
    fileEntryCount: form.fileCredentialIds.length, registryEntryCount: registryCredentialIds.length, missingRequiredKeys: missingRequiredEnvKeys.map(({ key }) => key).join(", "),
    agentPreset: form.egressPresets.join(", "), buildPreset: form.buildEgressPresets.join(", "), childPreset: form.childEgressPresets.join(", "),
    parameterKinds: Object.entries(parameterModes || {}).map(([name, item]) => `${name}: ${item.mode}`).join(", "),
    reviewSummary: `Agent ${form.agentType} (${form.mode}); ${form.repos.length} repositories; ${Object.keys(capabilities).length} capabilities; ${form.customSkills.length} skills`,
  };
  const helperValues = buildHelperPlaceValues(helperPlaceID, helperInput);
  const helperCanOpen = createView !== "backup" && helperCanBeOpened(helperAvailability, isAdmin);
  const helperButton = helperCanOpen && <Button ref={helperButtonRef} className={helperOpen ? "relative z-[70]" : undefined} type="button" variant="secondary" size="sm" aria-expanded={helperOpen} onClick={() => setHelperOpen((open) => !open)}>{helperOpen ? "Hide helper" : "Ask helper"}</Button>;


  // The Toolbox's settings, shown when its row is configured in the
  // Capabilities step (mockup 17-toolbox-image.png): the chosen image as a
  // card with View/Change, and the delivery mode.
  const currentToolboxImage = harnessToolImages.find((img) => img.name === selectedHarnessImage)
    || (selectedHarnessImage === CUSTOM_HARNESS_IMAGE
      ? { name: `${form.toolsImageRepository}:${form.toolsImageTag}`, repository: form.toolsImageRepository, tag: form.toolsImageTag, description: "Current image (not in catalog)" }
      : null);
  const toolboxDeliveryLabel = (TOOLS_DELIVERY_MODE_OPTIONS.find((o) => o.value === (capabilities.toolbox?.delivery || deliveryDefault)) || TOOLS_DELIVERY_MODE_OPTIONS[0]).label;
  const toolboxSummary = [currentToolboxImage?.name, currentToolboxImage && `${(currentToolboxImage.repository || "").split("/").pop()}:${currentToolboxImage.tag}`, toolboxDeliveryLabel.toLowerCase() === "copy" ? "init container copy" : "image volume"].filter(Boolean).join(" · ");
  const toolboxConfig = (
    <div>
      <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold">
        Toolbox image <HintButton tip="toolImage" />
        <span className="font-normal text-muted-foreground">{harnessToolImages.length} in the Harness list</span>
      </div>
      {currentToolboxImage ? (
        <div className="flex items-center gap-3 rounded-[10px] border border-border bg-card p-3">
          <span className="flex h-[39px] w-[34px] shrink-0 items-center justify-center bg-accent text-[9px] font-extrabold text-accent-foreground" style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}>TOOLS</span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5">
              <span className="text-[13px] font-semibold">{currentToolboxImage.name}</span>
              {currentToolboxImage.isDefault && <Pill className="border-accent/50 text-accent">default</Pill>}
            </div>
            {currentToolboxImage.description && <p className="mt-0.5 text-xs text-muted-foreground">{currentToolboxImage.description}</p>}
            <code className="mt-1 inline-block rounded bg-muted px-1.5 py-0.5 text-xs">{currentToolboxImage.repository}:{currentToolboxImage.tag}</code>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <Button type="button" variant="ghost" size="sm" onClick={() => setToolboxViewOpen(true)}>View</Button>
            <Button type="button" variant="secondary" size="sm" onClick={() => setToolboxPickerOpen(true)}>Change</Button>
          </div>
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">
          {harnessToolImages.length === 0 ? "No Toolbox images are configured. Add one on the Harness page." : "No Toolbox image selected."}
          {harnessToolImages.length > 0 && <Button type="button" variant="link" size="sm" onClick={() => setToolboxPickerOpen(true)}>Choose</Button>}
        </p>
      )}
      {shouldShowToolboxFollowMode(templateMode) && currentToolboxImage && <div className="mt-2 flex items-center justify-between text-xs text-muted-foreground">
        <span>{toolboxPinned ? "Pinned to this exact version" : "Following this catalog image"}</span>
        {toolboxPinned
          ? <Button type="button" variant="link" size="sm" onClick={() => setToolboxPinned(false)}>Follow catalog image</Button>
          : <Button type="button" variant="link" size="sm" onClick={() => setToolboxPinned(true)}>Pin this exact version</Button>}
      </div>}
      <div className="mt-3.5 max-w-[340px]">
        <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold">Delivery <HintButton tip="delivery" deliveryDefault={deliveryDefault} /></div>
        <select
          aria-label="Toolbox delivery"
          className="w-full rounded-[7px] border border-border bg-background px-2.5 py-1.5 text-[13px]"
          value={capabilities.toolbox?.delivery || deliveryDefault}
          onChange={(e) => { setDeliveryTouched(true); setCapabilities((prev) => ({ ...prev, toolbox: { ...(prev.toolbox || {}), delivery: e.target.value } })); }}
        >
          {TOOLS_DELIVERY_MODE_OPTIONS.map((o) => <option key={o.value} value={o.value}>{`${o.label}${o.value === deliveryDefault ? " (default)" : ""}: ${o.description.toLowerCase()}`}</option>)}
        </select>
      </div>
    </div>
  );

  const hivePreviewProps = {
    capabilities,
    catalog,
    customSkills: form.customSkills,
    skillsLibrary: customSkills,
    editing: !!editingName,
    pending: !!editingName && hasChanges,
    capabilitiesBaseline,
    skillsBaseline: instance?.spec?.customSkills || [],
    podSecurity,
    agentName: form.name,
    agentType: form.agentType,
    definition: activeDefinition,
    mode: form.mode,
    credentialsCount:
      (form.sshCredentialId !== NONE ? 1 : 0) +
      form.envCredentialIds.length +
      registryCredentialIds.length + form.fileCredentialIds.length,
    egressPresets: agentEgress === "restricted" || form.egressProxy ? form.egressPresets : undefined,
    egressProxy: form.egressProxy,
    noProxy: form.noProxy,
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* From sm up the dialog is a column: header, tabs, a body that shrinks
          to fit 88vh, and a footer that always stays visible. */}
      <DialogContent
        size="xl"
        className={`rounded-[14px] p-0 sm:flex sm:flex-col sm:overflow-hidden sm:h-[min(805px,88vh)] ${helperOpen ? "max-w-[min(1220px,96vw)]" : "max-w-[1120px]"}`}
        onEscapeKeyDown={(event) => {
          if (helperOpen) { event.preventDefault(); setHelperOpen(false); return; }
          if (eventTargetIsAgentPickerPopup(event.target)) event.preventDefault();
        }}
      >
        {/* Kept mounted so typed backup values survive switching views; reset on close. */}
        {!editingName && !templateMode && <div className={createView === "backup" ? "flex min-h-0 flex-1 flex-col" : "hidden"}><CreateViewHeader view={createView} onChange={setCreateView} headerAction={helperButton} /><BackupCreateForm instances={instances || []} credentials={backupCredentials} onSubmit={(restored) => { onOpenChange(false); onNavigate?.({ type: "agent", id: restored.spec.id }); }} error={error} onClearError={() => setError("")} /></div>}
        {createView === "backup" ? null : createView === "template" ? <form onSubmit={handleSubmit} className={`flex min-h-0 flex-1 flex-col ${helperOpen ? "lg:mr-[380px]" : ""}`}>
          <CreateViewHeader view={createView} onChange={setCreateView} headerAction={helperButton} />
          <div className="min-h-0 flex-1 overflow-y-auto p-5">
          {selectedTemplate ? <TemplateFill template={selectedTemplate} name={form.name} onNameChange={(name) => setForm((current) => ({ ...current, name }))} values={templateValues} onValuesChange={setTemplateValues} onChangeTemplate={() => setSelectedTemplate(null)} reason={templateBlockedReason} nameError={error?.startsWith("An agent named") ? error : ""} credentials={creds} gateways={llmEndpoints} showRequiredErrors={showTemplateRequiredErrors}/> : <><h2 className="mb-1 text-base font-semibold">Pick a template</h2><p className="mb-4 text-sm text-muted-foreground">The template decides the setup. You give the agent a name and fill in its open fields.</p><TemplatePicker templates={availableTemplates} user={user} gatingSettings={gatingSettings} toolboxImages={harnessToolImages} selectedId={selectedTemplate?.id} onSelect={(template) => { setTemplateValues(initialTemplateParameters(template)); setShowTemplateRequiredErrors(false); setSelectedTemplate(template); }}/></>}
          {error && !error.startsWith("An agent named") && <p role="alert" className="mt-3 text-sm text-destructive">{error}{/credential.*need a value after a restore/i.test(error) && <> <button type="button" className="underline" onClick={() => { onOpenChange(false); onNavigate?.({ type: "credentials" }); }}>Enter the value on the Credentials page</button>.</>}</p>}
          </div><div className="flex justify-end gap-2 border-t border-border px-5 py-3"><Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>Cancel</Button>{selectedTemplate && <Button type="button" variant="secondary" onClick={customiseCurrentTemplate}>Customise…</Button>}<Button type="submit" disabled={submitting || !selectedTemplate || !!templateBlockedReason}>{submitting ? "Checking…" : "Create"}</Button></div>
        </form>
        : <form onSubmit={handleSubmit} className={`sm:flex sm:min-h-0 sm:flex-1 sm:flex-col ${helperOpen ? "lg:mr-[380px]" : ""}`}>
          <DialogStepper
            activeStep={STEPS[activeStep].stepperId}
            onStepChange={handleStepChange}
            name={dialogName}
            onNameChange={handleNameChange}
            onNameBlur={() => setNameTouched(true)}
            editing={!!editingName}
            error={nameError}
            agentType={form.agentType}
            mode={form.mode}
            stepStatus={stepStatuses}
            stepChanged={STEPS.map((_, i) => stepChanged(i))}
            visitedSteps={[...visitedSteps]}
            templateMode={!!templateMode}
            templateTitle={templateMode?.template ? "Edit template" : "New template"}
            templateControls={!editingName && !templateMode ? <CreateViewSwitcher view={createView} onChange={setCreateView} /> : null}
            headerAction={helperButton}
          >
            <DialogBody className="flex flex-col px-0 pb-0 sm:min-h-0 sm:flex-1">
              <div className="flex min-h-0 flex-col sm:h-[600px] sm:shrink lg:flex-row">
                {/* Narrow: the preview is a strip above the form (mockup 13). */}
               <div className="shrink-0 border-b border-border bg-[hsl(240_4%_6.5%)] px-4 py-2.5 overflow-x-auto lg:hidden">
                   <HivePreview {...hivePreviewProps} compact />
                </div>
                <div className="min-w-0 flex-1 overflow-y-auto px-4 pb-6 pt-5 sm:px-6">
                  {customisingTemplate && <Callout tone="info">Customising: {customisingTemplate}. This agent won't record the template.</Callout>}
                  <h3 className="mb-1 text-[15px] font-semibold text-foreground">{stepTitle}</h3>
                  <p className="mb-4 text-[13px] text-muted-foreground">{stepIntros[STEPS[activeStep].id]}</p>
                {templateMode && activeStep === 0 && <div className="mb-5 space-y-3 rounded-md border border-border p-3">
                  <Field label="Description" hint="Shown in the template list."><Input value={templateDetails.description} onChange={(e) => setTemplateDetails((d) => ({ ...d, description: e.target.value }))}/></Field>
                  <Field label="Access" hint={!isAdmin ? "Only admins can share templates." : "Choose who can see this template."}><div className="inline-flex rounded-md border border-border" role="group" aria-label="Template access"><button type="button" disabled={!isAdmin || !!templateMode?.template?.builtIn} aria-pressed={!templateDetails.shared} className={`px-3 py-1.5 text-sm ${!templateDetails.shared ? "bg-accent/15 text-accent" : "text-muted-foreground"}`} onClick={() => setTemplateDetails((d) => ({ ...d, shared: false }))}>Personal</button><button type="button" disabled={!isAdmin || !!templateMode?.template?.builtIn} aria-pressed={templateDetails.shared} className={`border-l border-border px-3 py-1.5 text-sm ${templateDetails.shared ? "bg-accent/15 text-accent" : "text-muted-foreground"}`} onClick={() => setTemplateDetails((d) => ({ ...d, shared: true }))}>Shared</button></div>{templateMode?.template?.builtIn ? <p className="mt-1 text-xs text-muted-foreground">Built-in templates cannot be renamed or shared.</p> : !isAdmin && <p className="mt-1 text-xs text-muted-foreground">Only admins can share templates.</p>}</Field>
                </div>}
                {templateMode && STEPS[activeStep].id === "parameters" && <ParametersStep value={parameterModes} onChange={setParameterModes} form={form} setForm={setForm} repoRows={parameterRepoRows} setRepoRows={setParameterRepoRows} credentialNeeds={templateCredentialNeeds} onCredentialNeedsChange={setTemplateCredentialNeeds} gatewayOpen={templateGatewayOpen} onGatewayOpenChange={setTemplateGatewayOpen}/>}
                {STEPS[activeStep].id === "review" && (
                  <>
                    {/* Warnings first, as callouts (mockup 10-review.png). */}
                    {!editingName && form.repos.length > 0 && form.sshCredentialId === NONE && (
                      <Callout tone="warn">
                        Repositories are cloned with the SSH deploy key, and none is picked: Create will be rejected.{" "}
                        <button type="button" className="inline-flex items-center gap-1 text-accent hover:underline" onClick={() => goToStep(4)}>Pick one in Credentials <ArrowRight className="h-3 w-3" /></button>
                      </Callout>
                    )}
                    {toolboxOff && <Callout tone="warn">{MINIMAL_RUNTIME_WARNING}</Callout>}
                    {missingRefs.length > 0 && (
                      <Callout tone="err">
                        Saving is blocked by deleted items: {missingRefs.join(", ")}. Detach or recreate them to save. The running agent isn't affected.
                      </Callout>
                    )}
                    {unsharedRefs.length > 0 && <Callout tone="info">No longer shared with you: {unsharedRefs.join(", ")}. These credentials stay attached; remove them to detach.</Callout>}
                    {editingName && form.agentType === "opencode" && opencodeEditImageChange(instance, form.imageRepository, form.imageTag, activeDefinition?.install?.image) && (
                      <OpencodeUpgradeWarning change={opencodeEditImageChange(instance, form.imageRepository, form.imageTag, activeDefinition?.install?.image)} onBackUp={() => setUpgradeBackupOpen(true)} />
                    )}
                    {instance?.updateAvailable && (
                      <Callout tone="info">
                        <b className="font-semibold">Update available: {describeUpdate(instance.updateAvailable) || instance.updateAvailable.reasons.join(", ")}.</b>{" "}
                        Saving also applies pending updates ({instance.updateAvailable.reasons.join(", ")}). The agent will show Restart pending afterwards.
                      </Callout>
                    )}
                    {editingName && (form.resourceRequestsCpu !== (instance.spec.resourceRequestsCpu || "") || form.resourceRequestsMemory !== (instance.spec.resourceRequestsMemory || "") || form.resourceLimitsCpu !== (instance.spec.resourceLimitsCpu || "") || form.resourceLimitsMemory !== (instance.spec.resourceLimitsMemory || "")) && (
                      <Callout tone="info">Saving CPU or memory changes marks the agent Restart pending. Restart the agent to apply the new resources.</Callout>
                    )}
                    {editingName && agentEgress === "restricted" && hasChanges && STEPS.every((_, i) => {
                      if (i === STEPS.findIndex((s) => s.id === "network")) return false;
                      return !stepChanged(i);
                    }) && (
                      <Callout tone="info">Only network changed. Applies immediately; no restart needed.</Callout>
                    )}
                    {templateMode && <div className="mb-3 rounded-[10px] border border-border p-3">
                      <h4 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Parameters</h4>
                      {[
                        ["taskInstructions", "Task instructions"],
                        ["repos", "Repositories"],
                        ["tags", "Tags"],
                      ].filter(([field]) => parameterModes[field]?.mode && parameterModes[field].mode !== "fixed").length ? (
                        <ul className="space-y-1 text-sm">{[
                          ["taskInstructions", "Task instructions"], ["repos", "Repositories"], ["tags", "Tags"],
                        ].filter(([field]) => parameterModes[field]?.mode && parameterModes[field].mode !== "fixed").map(([field, label]) => (
                          <li key={field} className="flex items-center justify-between"><span>{label}</span><span className="text-xs text-muted-foreground">{parameterModes[field].mode === "required" ? "Open · required" : "Open · optional"}</span></li>
                        ))}</ul>
                      ) : <p className="text-sm text-muted-foreground">No open parameters. All settings stay fixed.</p>}
                    </div>}
                    <div className="divide-y divide-border rounded-[10px] border border-border">
                      {[
                        {
                          label: "Agent",
                          value: <>{form.name.trim() ? <b className="font-semibold text-foreground">{form.name.trim()}</b> : <span className="text-red-400">no name yet</span>} · {form.agentType} · {form.mode}</>,
                          step: 0,
                          locked: !!editingName,
                        },
                        {
                          label: "LLM gateway",
                          value: llmChoice === "none"
                            ? "None: the agent signs in to its own provider"
                            : <>{llmChoice !== CUSTOM_ENDPOINT ? <b className="font-semibold text-foreground">{llmChoice}</b> : <code className="rounded bg-muted px-1.5 py-px text-foreground">{form.llmBaseUrl || "(no base URL)"}</code>}{form.llmModels.trim() ? ` · ${form.llmModels.split("\n").map((model) => model.trim()).filter(Boolean).join(", ")}` : ""}</>,
                          step: 0,
                        },
                        {
                          label: "Repositories",
                          value: form.repos.length ? (
                            <div className="flex flex-col gap-1">
                              {form.repos.map((repo, i) => (
                                <span key={repo.key} className="flex flex-wrap items-center gap-1">
                                  <code className="rounded bg-muted px-1.5 py-px text-foreground">{repo.url}</code>
                                  {repo.ref && <> · {repo.ref}</>}
                                  <ArrowRight className="h-3 w-3" />
                                  <code className="rounded bg-muted px-1.5 py-px text-foreground">{clonePaths(form.repos, form.cloneIntoSubdir)[i]}</code>
                                </span>
                              ))}
                            </div>
                          ) : "None: the workspace starts empty",
                          step: 1,
                          locked: !!editingName,
                        },
                        {
                          label: "Advanced",
                          value: [
                            `${form.storageConfigSize || storageDefaults.storageConfigSize || "…"} / ${form.storageDataSize || storageDefaults.storageDataSize || "…"} / ${form.storageWorkspaceSize || storageDefaults[form.workspaceVolume === "ephemeral" ? "temporaryWorkspaceSize" : "storageWorkspaceSize"] || "…"} / home ${form.storageHomeSize || storageDefaults.storageHomeSize || "…"}`,
                            form.mode === "task" ? (form.workspaceVolume === "ephemeral" ? "temporary workspace" : "keep workspace") : "",
                            form.mode !== "task" && form.keepHomeFolders.length > 0 ? `keeps ${form.keepHomeFolders.map((folder) => `~/${folder}`).join(", ")}` : "",
                            (form.volumeRetentionPolicy || "delete") === "retain" ? "keep volumes on remove" : "delete on remove",
                            form.runtimeClassName !== NONE ? `runtime ${form.runtimeClassName}` : "cluster runtime",
                          ].filter(Boolean).join(", "),
                          step: 0,
                          advanced: true,
                        },
                        ...(allowNodeScheduling ? [{ label: "Node selector", value: Object.keys(nodeSchedulingPayload(true, form.nodeSelectorRows, []).nodeSelector).length ? JSON.stringify(nodeSchedulingPayload(true, form.nodeSelectorRows, []).nodeSelector) : "None", step: 0, advanced: true }, { label: "Tolerations", value: form.tolerations.length ? `${form.tolerations.length} configured` : "None", step: 0, advanced: true }] : []),
                        { label: "Capabilities", chips: Object.keys(capabilities).map((id) => catalog.find((c) => c.id === id)?.displayName || id), step: 2 },
                        ...(Object.hasOwn(capabilities, "k8s-sandbox") ? [{ label: "Sandbox permissions", chips: capabilities["k8s-sandbox"]?.permissionSets || [], step: 2 }] : []),
                        {
                          label: "Skills",
                          chips: [...form.customSkills, ...builtInSkills(capabilities, catalog).map((skill) => `${skill.name} (with ${skill.capability})`)],
                          step: 3,
                        },
                        {
                          label: "Credentials",
                          value: <>{form.sshCredentialName !== NONE ? <>SSH: <b className="font-semibold text-foreground">{form.sshCredentialName}</b></> : "no SSH key"}{form.envCredentialNames.length > 0 && <> · env: <b className="font-semibold text-foreground">{form.envCredentialNames.join(", ")}</b></>}{missingRequiredEnvKeys.length > 0 && <span className="ml-2 text-red-400">Missing keys: {missingRequiredEnvKeys.map(({ key }) => key).join(", ")}</span>}</>,
                          step: 4,
                        },
                        { label: `Environment variables · ${(form.customEnv || []).length}`, chips: (form.customEnv || []).map(({ name }) => name), step: 4 },
                        ...(shouldShowNetworkStep(agentEgress, egressProxyAvailable, egressProxyMode) ? [{
                          label: "Network",
                          value: `Egress proxy ${form.egressProxy ? "on" : "off"}${form.noProxy.length ? ` · skips ${form.noProxy.join(", ")}` : ""}`,
                          chips: form.egressPresets.map((name) => egressPresets.find((p) => (p.metadata?.name || p.name) === name)?.spec?.displayName || name),
                          step: STEPS.findIndex((s) => s.id === "network"),
                        }] : []),
                        {
                          label: "Pod security",
                          value: <span className="flex flex-wrap items-center gap-1.5"><Pill className={podSecurity.level === "restricted" ? "border-emerald-500/60 text-emerald-400" : "border-amber-500/60 text-amber-300"}>{podSecurity.level}</Pill>{podSecurity.reason ? `the ${podSecurity.reason}` : "the default for agents"}</span>,
                        },
                      ].map((row) => (
                        <div key={row.label} className="flex items-start gap-2.5 px-3 py-2.5 text-[12.5px] sm:gap-4 sm:px-3.5">
                          <span className="flex w-[92px] shrink-0 items-center gap-1 pt-px text-muted-foreground sm:w-[150px]">{row.label}{row.locked && <Lock className="h-[11px] w-[11px]" aria-label="set at creation" />}</span>
                          <div className="min-w-0 flex-1 text-muted-foreground">
                            {row.chips ? (
                              row.chips.length ? <div className="flex flex-wrap gap-1.5">{row.chips.map((chip) => <span key={chip} className="rounded-full border border-border px-2 py-px text-[11.5px] text-foreground">{chip}</span>)}</div> : "None"
                            ) : row.value}
                          </div>
                          {row.step !== undefined && !row.locked && (
                            <button
                              type="button"
                              className="inline-flex shrink-0 items-center gap-1 text-[12px] text-accent hover:underline"
                              onClick={() => {
                                if (row.advanced) setAdvancedOpen(true);
                                goToStep(row.step);
                              }}
                            >
                              Edit <ArrowRight className="h-3 w-3" />
                            </button>
                          )}
                        </div>
                      ))}
                    </div>
                    {editingName && (() => {
                      const diffRows = buildEditDiffRows({
                        baseline: {
                          agent: {
                            deletionProtection: instance.spec.deletionProtection === true,
                            runtimeClassName: instance.spec.runtimeClassName || NONE,
                            llmBaseUrl: instance.spec.llmBaseUrl || "",
                            llmModels: (instance.spec.llmModels || []).join("\n"),
                            serverPassword: "",
                            nodeSelector: instance.spec.nodeSelector || {},
                            tolerations: instance.spec.tolerations || [],
                          },
                          capabilities: capabilitiesBaseline,
                          skills: { customSkills: instance.spec.customSkills || [] },
                          credentials: {
                            sshCredentialId: instance.spec.sshCredentialId || instance.spec.sshCredentialName || NONE,
                            envCredentialIds: instance.spec.envCredentialIds || instance.spec.envCredentialNames || [],
                            fileCredentialIds: instance.spec.fileCredentialNames || instance.spec.fileCredentialIds || [],
                            customEnv: (instance.spec.env || []).map(({ name, value }) => ({ name, value })),
                          },
                          ...(shouldShowNetworkStep(agentEgress, egressProxyAvailable, egressProxyMode) ? { network: { egressProxy: instance.spec.egressProxy === true, noProxy: instance.spec.noProxy || [], egressPresets: instance.spec.egressPresets || [], buildEgressPresets: instance.spec.capabilities?.buildkit?.buildEgressPresets || [], childEgressPresets: instance.spec.capabilities?.["agenthive-access"]?.childEgressPresets || [] } } : {}),
                        },
                        current: {
                          agent: {
                            deletionProtection: form.deletionProtection === true,
                            runtimeClassName: form.runtimeClassName,
                            llmBaseUrl: form.llmBaseUrl,
                            llmModels: form.llmModels,
                            serverPassword: form.serverPassword,
                            ...(allowNodeScheduling ? nodeSchedulingPayload(true, form.nodeSelectorRows, form.tolerations) : { nodeSelector: {}, tolerations: [] }),
                          },
                          capabilities: capabilities,
                          skills: { customSkills: form.customSkills },
                          credentials: {
                            sshCredentialId: form.sshCredentialId,
                            envCredentialIds: form.envCredentialIds,
                            fileCredentialIds: form.fileCredentialNames,
                            customEnv: form.customEnv,
                          },
                          ...(shouldShowNetworkStep(agentEgress, egressProxyAvailable, egressProxyMode) ? { network: { egressProxy: form.egressProxy, noProxy: form.noProxy, egressPresets: form.egressPresets, buildEgressPresets: form.buildEgressPresets, childEgressPresets: form.childEgressPresets } } : {}),
                        },
                        labels: {
                          agent: { deletionProtection: "Deletion protection", runtimeClassName: "Runtime class", llmBaseUrl: "LLM endpoint", llmModels: "Models", serverPassword: "Server password", nodeSelector: "Node selector", tolerations: "Tolerations" },
                          skills: { customSkills: "Custom skills" },
                          credentials: { sshCredentialId: "SSH key", envCredentialIds: "Env secrets", fileCredentialIds: "Files" },
                          network: { egressProxy: "Egress proxy", noProxy: "Skip the proxy for", egressPresets: "Egress presets", buildEgressPresets: "Build egress", childEgressPresets: "Children egress" },
                        },
                        capabilityCatalog: catalog,
                      });
                      if (diffRows.length === 0) {
                        return <p className="mt-4 text-sm text-muted-foreground">No changes since the agent was created or last saved.</p>;
                      }
                      return (
                        <div className="mt-4 space-y-3">
                          <p className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">Pending changes</p>
                          {diffRows.map((row, i) => (
                            <div key={i} className="flex items-start gap-3 text-sm">
                              <span className="w-28 shrink-0 text-muted-foreground">{row.label}</span>
                              <div className="flex-1 min-w-0">
                                {row.kind === "added" || row.kind === "removed" ? (
                                  <span className={cn(
                                    row.kind === "added" ? "text-blue-400" :
                                    row.kind === "removed" ? "text-red-400" :
                                    "text-foreground",
                                  )}>{row.after}</span>
                                ) : (
                                  <>
                                    <span className="text-muted-foreground/60 line-through">{row.before}</span>
                                    <span className="mx-1 text-muted-foreground">→</span>
                                    <span className="text-foreground">{row.after}</span>
                                  </>
                                )}
                              </div>
                            </div>
                          ))}
                        </div>
                      );
                    })()}
                  </>
                )}

                {sectionShown("basics") && (
                  <>
                    <div className="mb-4">
                      <FieldLabel tip="agent" agentDefinition={activeDefinition} locked={!!editingName}>Agent</FieldLabel>
                      <AgentPicker definitions={agentDefinitions} mode={form.mode} value={form.agentType} onChange={handleAgentTypeChange} disabled={!!editingName} />
                      {modeAgentNotice && <p className="mt-1 text-xs text-muted-foreground">{modeAgentNotice}</p>}
                    </div>

                    <div className="mb-4">
                      <FieldLabel tip="mode" locked={!!editingName}>Mode</FieldLabel>
                      <ChoiceTiles
                        className="max-w-[348px]"
                        options={MODE_TILES}
                        value={form.mode}
                        onChange={handleModeChange}
                        disabled={!!editingName}
                      />
                    </div>
                    {form.mode === "task" && (
                      <p className="-mt-2 mb-4 flex items-start gap-1.5 text-xs text-muted-foreground">
                        <Info className="h-3.5 w-3.5 mt-px shrink-0" />
                        <span>
                          Task mode runs once and exits. No persistent UI: code-server IDE, terminal, and
                          ingress host are not available. The browser is available to the agent only (CDP
                          protocol, no web UI to open).
                        </span>
                      </p>
                    )}
                   {!editingName && activeDefinition?.saveConfig?.enabled && (
                       <div className="mb-4 max-w-[348px]">
                         <FieldLabel tip="restore" agentDefinition={activeDefinition} optional>Start from a saved config</FieldLabel>
                         <select
                           aria-label="Start from a saved config"
                           className={NATIVE_SELECT}
                           value={form.restoreConfigFrom}
                           onChange={(e) => setForm((f) => ({ ...f, restoreConfigFrom: e.target.value }))}
                         >
                           <option value={NONE}>— start empty —</option>
                           {compatibleSavedConfigs(savedConfigs, activeDefinition)
                             .map((c) => (
                               <option key={c.id || c.name} value={c.id}>
                                 {c.name} (from {c.sourceInstance}){isAdmin && c.owner && c.owner !== user?.subject ? ` — ${c.owner}` : ""}
                               </option>
                             ))}
                         </select>
                         {form.mode === "task" && (
                            <p className="mt-1 flex items-start gap-1 text-xs text-muted-foreground">
                              <Info className="h-3.5 w-3.5 mt-px shrink-0" />
                              <span>
                                Each task starts from the saved copy; if the login has expired or been rotated since it was saved, save the config again.
                              </span>
                            </p>
                          )}
                          {form.restoreConfigFrom !== NONE && activeDefinition?.llm?.keyEnv && (
                            <p className="mt-1 flex items-start gap-1 text-xs text-muted-foreground">
                              <Info className="h-3.5 w-3.5 mt-px shrink-0" />
                              <span>An attached <code>{activeDefinition.llm.keyEnv}</code> environment secret may take precedence over restored sign-in settings.</span>
                            </p>
                          )}
                          {form.restoreConfigFrom !== NONE && activeDefinition?.adapter === "opencode" && (
                            <p className="mt-1 flex items-start gap-1 text-xs text-muted-foreground">
                              <Info className="h-3.5 w-3.5 mt-px shrink-0" />
                              <span>If this saved config contains <code>opencode.json</code>, it replaces the seeded file.</span>
                            </p>
                          )}
                       </div>
                     )}

                    {form.mode === "task" && (
                      <Field
                        label={<span className="flex items-center gap-1">Task instructions <HintButton tip="task" /></span>}
                        hint={
                          editingName
                            ? "Set at creation. This can't be changed later."
                            : "The agent receives these instructions once when you create the task. They can't be changed later."
                        }
                      >
                        <Textarea
                          required={!(templateMode && parameterModes.taskInstructions?.mode === "required")}
                          disabled={!!editingName}
                          rows={4}
                          placeholder="Add a health check endpoint to the Go server and open a PR."
                          value={form.taskInstructions}
                          onChange={(e) => setForm((f) => ({ ...f, taskInstructions: e.target.value }))}
                        />
                      </Field>
                    )}
                  </>
                )}

                {sectionShown("llm") && (
                  <div className="mb-4">
                    {opencodeReadOnly ? (
                      <Hint>
                        Set at create. The agent owns this file now: edit <code>{opencodeConfigPath}</code> in the
                        agent&apos;s TTY. Changes survive restarts.
                        <div className="mt-1">LLM endpoint: {form.llmBaseUrl || "None"}. Models: {form.llmModels.split("\n").filter(Boolean).join(", ") || "None"}.</div>
                      </Hint>
                    ) : (
                      <>
                    <div className="max-w-[348px]">
                      <FieldLabel tip="llm" agentType={form.agentType} optional>LLM gateway</FieldLabel>
                      <select
                        aria-label="LLM gateway"
                        className={NATIVE_SELECT}
                        value={llmChoice}
                        onChange={(e) => handleLlmChoice(e.target.value)}
                      >
                        <option value="none">None: the agent&apos;s own provider</option>
                        {llmEndpoints.map((ep) => <option key={ep.name} value={ep.name}>{ep.name}</option>)}
                        <option value={CUSTOM_ENDPOINT}>Custom: type a base URL and models</option>
                      </select>
                    </div>
                    <div className="mt-2 rounded-lg border border-border bg-background px-3 py-2 text-xs leading-relaxed text-muted-foreground">
                      {llmChoice === "none" ? (
                        <>No gateway: the agent signs in to its provider itself: <b className="text-foreground">/login</b> in its terminal, or a provider API key added as an env secret in Credentials. {showOpencodeOnly ? "OpenCode gateway settings are set at creation." : "You can add a gateway later by editing the agent."}</>
                      ) : (
                        <>
                          {llmChoice !== CUSTOM_ENDPOINT && <>Models: <b className="text-foreground">{form.llmModels.split("\n").filter(Boolean).join(", ") || "none listed"}</b>. </>}
                          <GatewayCredentialHint agentType={form.agentType} />
                        </>
                      )}
                    </div>
                    {llmChoice === CUSTOM_ENDPOINT && (
                      <div className="mt-3">
                    <Field label="Base URL">
                      <Input
                        placeholder="https://llm-gateway.example.com/v1"
                        value={form.llmBaseUrl}
                        onChange={(e) => {
                          setSelectedEndpoint(CUSTOM_ENDPOINT);
                          setForm((f) => ({ ...f, llmBaseUrl: e.target.value }));
                        }}
                      />
                    </Field>
                    <Field
                      label="Models"
                      hint={
                        showOpencodeOnly
                          ? "Enter one model name per line. Names must match those exposed by your gateway."
                          : "Enter one model name per line. Claude Code and Codex CLI use only the first model."
                      }
                    >
                      <Textarea
                        rows={3}
                        placeholder={"gpt-4o\nclaude-sonnet-5"}
                        value={form.llmModels}
                        onChange={(e) => {
                          setSelectedEndpoint(CUSTOM_ENDPOINT);
                          setForm((f) => ({ ...f, llmModels: e.target.value }));
                        }}
                      />
                    </Field>
                      </div>
                    )}
                    {showOpencodeOnly && llmChoice !== "none" &&
                      (!editingName ? (
                        <label className="flex items-center gap-2 text-sm my-2">
                          <Checkbox
                            checked={form.llmSetDefault}
                            onCheckedChange={(v) => {
                              llmSetDefaultTouched.current = true;
                              setForm((f) => ({ ...f, llmSetDefault: v === true }));
                            }}
                          />
                          Make this the default model (set at creation; can't be changed later)
                        </label>
                      ) : form.llmSetDefault ? (
                        <p className="text-xs text-muted-foreground mt-1">
                          Set as OpenCode's default model at creation. To change it later, edit the "model"
                          key in the opencode.json section; a "model" set there always wins.
                        </p>
                      ) : null)}
                      </>
                    )}
                  </div>
                )}

                {activeStep === 0 && (
                  <button
                    type="button"
                    aria-expanded={showAdvanced}
                    onClick={() => setAdvancedOpen((v) => !v)}
                    className="mb-4 flex w-full items-center gap-2 rounded-lg border border-border px-3.5 py-2.5 text-left hover:bg-muted/40"
                  >
                    <ArrowRight className={cn("h-3.5 w-3.5 transition-transform", showAdvanced && "rotate-90")} />
                    <span className="text-[13px] font-semibold">Advanced</span>
                    <span className="ml-auto truncate text-[11.5px] text-muted-foreground">{advancedSummary}</span>
                  </button>
                )}
                {activeStep === 0 && showAdvanced && (
                  <div className="mb-2">
                    <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Runtime</h4>
                    <Field
                      label={<span className="flex items-center gap-1">Runtime class <HintButton tip="runtime" /></span>}
                      hint="Optional. Choose a runtime such as gVisor for stronger workload isolation, if your cluster provides one. Changes show Restart pending and apply when you restart a persistent agent."
                      className={isGated("runtimeClassName") ? "rounded-md border-2 border-destructive/50 p-2 -m-2" : undefined}
                    >
                      <Select
                        value={form.runtimeClassName}
                        onValueChange={(v) => setForm((f) => ({ ...f, runtimeClassName: v }))}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value={NONE}>
                            {gatingSettings?.defaultRuntimeClass
                              ? `— default (${gatingSettings.defaultRuntimeClass}) —`
                              : "— cluster default (usually runc) —"}
                          </SelectItem>
                          {allowedRuntimeClasses.map((rc) => (
                            <SelectItem key={rc.name} value={rc.name}>
                              {rc.name} ({rc.handler})
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      {runtimeClasses.length === 0 && (
                        <p className="text-xs text-muted-foreground mt-1">
                          No additional runtimes are available on this cluster.
                        </p>
                      )}
                    </Field>
                    <Field label="Read-only root filesystem" hint="The container can write only to mounted storage such as the workspace, home directory, /tmp, and caches. Tools that install files elsewhere, such as global package installs, may fail.">
                      <label className="flex items-center gap-2 text-sm">
                        <Checkbox checked={form.readOnlyRootFilesystem} onCheckedChange={(checked) => setForm((f) => ({ ...f, readOnlyRootFilesystem: checked === true }))} />
                        Enable read-only root filesystem
                      </label>
                      {editingName && form.readOnlyRootFilesystem !== (instance.spec.readOnlyRootFilesystem === true) && (
                        <p className="mt-1 text-xs text-muted-foreground">Saving changes marks Restart pending. Restart the agent to apply the setting.</p>
                      )}
                    </Field>
                    {allowNodeScheduling && <NodeSchedulingFields
                      nodeSelectorRows={form.nodeSelectorRows}
                      tolerations={form.tolerations}
                      onChange={(values) => setForm((current) => ({ ...current, ...values }))}
                    />}
                  </div>
                )}

                {showAdvanced && sectionShown("image") && <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Agent image</h4>}
                {showAdvanced && sectionShown("image") && (
                  <>
                    {activeDefinition?.install?.npm ? (
                      <Field label="Pinned npm package" hint="The package version is managed by this agent definition.">
                        <Input readOnly value={`${activeDefinition.install.npm.package}@${activeDefinition.install.npm.version}`} />
                      </Field>
                    ) : activeDefinition?.install?.image ? <>
                    <Hint>Uses the selected agent's default image. Change it to pin a specific repository and tag.</Hint>
                    <Field label="Repository" hint={!isAdmin ? "Set by agent type defaults" : undefined}>
                      <Input
                        placeholder="ghcr.io/vadimzharov/opencode-container"
                        value={form.imageRepository}
                        onChange={(e) => setForm((f) => ({ ...f, imageRepository: e.target.value }))}
                        disabled={!isAdmin}
                      />
                    </Field>
                    <Field label="Tag" hint={!isAdmin ? "Set by agent type defaults" : undefined}>
                      <Input
                        placeholder="latest"
                        value={form.imageTag}
                        onChange={(e) => setForm((f) => ({ ...f, imageTag: e.target.value }))}
                        disabled={!isAdmin}
                      />
                    </Field>
                    </> : null}

                  </>
                )}

                {showAdvanced && sectionShown("storage") && <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Storage &amp; exposure</h4>}
                {showAdvanced && sectionShown("storage") && (
                  <>
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Storage</p>
                    <Field label={<span className="flex items-center gap-1">Config PVC size <HintButton tip="storage" /></span>} hint={editingName ? storageCurrentText(volumeInfo("config")) : undefined}>
                      <Input
                        placeholder={storageDefaults.storageConfigSize || "…"}
                        value={form.storageConfigSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageConfigSize: e.target.value }))}
                      />
                    </Field>
                    <Field label="Data PVC size" hint={editingName ? storageCurrentText(volumeInfo("data")) : undefined}>
                      <Input
                        placeholder={storageDefaults.storageDataSize || "…"}
                        value={form.storageDataSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageDataSize: e.target.value }))}
                      />
                    </Field>
                    <Field label={form.mode === "task" && form.workspaceVolume === "ephemeral" ? "Temporary workspace size" : "Workspace PVC size"} hint={editingName ? storageCurrentText(volumeInfo("workspace")) : undefined}>
                      <Input
                        placeholder={form.workspaceVolume === "ephemeral" ? (storageDefaults.temporaryWorkspaceSize || "…") : (storageDefaults.storageWorkspaceSize || "…")}
                        value={form.storageWorkspaceSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageWorkspaceSize: e.target.value }))}
                      />
                    </Field>
                    {form.mode === "task" && (
                      <div className="mb-3">
                        <FieldLabel tip="workspaceVolume" locked={!!editingName}>Workspace</FieldLabel>
                        <ChoiceTiles
                          className="max-w-[348px]"
                          options={[
                            { value: "persistent", label: "Keep workspace", sub: "Kept until the agent is deleted; Re-run and Workspace tab work on it" },
                            { value: "ephemeral", label: "Temporary workspace", sub: "An emptyDir deleted with the task pod; no PVC; Re-run clones fresh" },
                          ]}
                          value={form.workspaceVolume || "persistent"}
                          onChange={(v) => {
                            setForm((f) => ({
                              ...f,
                              workspaceVolume: v,
                              volumeRetentionPolicy: v === "ephemeral" ? "" : f.volumeRetentionPolicy,
                            }));
                          }}
                          disabled={!!editingName}
                        />
                        {templateMode && !form.workspaceVolume && (
                          <p className="mt-1 text-xs text-muted-foreground">Not chosen yet: tasks created from this template in the UI keep their workspace, webhook-triggered tasks use a temporary one. Pick one to make it fixed.</p>
                        )}
                      </div>
                    )}
                    {editingName && <p className="text-xs text-muted-foreground">Volumes can grow, not shrink. Growing needs a StorageClass that allows volume expansion.</p>}
                    {storageErrors.map((message) => <p key={message} className="text-xs text-destructive">{message}</p>)}
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Home folder</p>
                    <Field label="Home folder size" hint={form.mode === "task" ? "Limit of the temporary home folder. It uses node disk only when needed." : "Limit of the temporary home folder. It uses node disk only when needed, and can be made larger or smaller with a restart."}>
                      <Input
                        placeholder={storageDefaults.storageHomeSize || "…"}
                        value={form.storageHomeSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageHomeSize: e.target.value }))}
                      />
                    </Field>
                    {form.mode !== "task" && <KeepHomeFolders value={form.keepHomeFolders} onChange={(folders) => setForm((f) => ({ ...f, keepHomeFolders: folders }))} editing={!!editingName} baseline={instance?.spec?.keepHomeFolders || []} home={agentHome(form.agentType)} />}
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Resources</p>
                    <p className="text-xs text-muted-foreground mb-2">Leave a field empty to follow the fleet default, then the definition default. Placeholders show the effective value and its source. Resource changes mark the agent Restart pending; restart the agent to apply them.</p>
                    <Field label="CPU request">
                      <Input placeholder={`${resourceDefault.requestsCpu || "Loading default…"} (${resourceDefault.fleetRequestsCpu ? "fleet" : "definition"})`} value={form.resourceRequestsCpu} onChange={(e) => setForm((f) => ({ ...f, resourceRequestsCpu: e.target.value }))} />
                    </Field>
                    <Field label="Memory request">
                      <Input placeholder={`${resourceDefault.requestsMemory || "Loading default…"} (${resourceDefault.fleetRequestsMemory ? "fleet" : "definition"})`} value={form.resourceRequestsMemory} onChange={(e) => setForm((f) => ({ ...f, resourceRequestsMemory: e.target.value }))} />
                    </Field>
                    <Field label="CPU limit"><Input placeholder={`${resourceDefault.limitsCpu || "Not set"} (${resourceDefault.fleetLimitsCpu ? "fleet" : "definition"})`} value={form.resourceLimitsCpu} onChange={(e) => setForm((f) => ({ ...f, resourceLimitsCpu: e.target.value }))} /></Field>
                    <Field label="Memory limit" hint="The namespace quota may limit the memory available to this agent. Check Harness → Namespace defaults if the pod cannot schedule.">
                      <Input placeholder={`${resourceDefault.limitsMemory || "Loading default…"} (${resourceDefault.fleetLimitsMemory ? "fleet" : "definition"})`} value={form.resourceLimitsMemory} onChange={(e) => setForm((f) => ({ ...f, resourceLimitsMemory: e.target.value }))} />
                    </Field>
                    {resourceErrors.map((message) => <p key={message} className="text-xs text-destructive">{message}</p>)}
                    <Field
                      label={<span className="flex items-center gap-1">Volume retention <HintButton tip="retention" /></span>}
                      hint={form.workspaceVolume === "ephemeral" ? "Temporary workspace can't be retained — it's deleted with the task pod." : "Delete removes the namespace and PVCs but leaves PV reclaim policies unchanged, so backing storage may survive or be removed. Retain marks eligible bound config, data, workspace, and editor PVs Retain; BuildKit and registry PVs follow their own reclaim policies. Deletion may be irreversible."}
                    >
                      <Select
                        value={form.volumeRetentionPolicy || "delete"}
                        onValueChange={(v) => setForm((f) => ({ ...f, volumeRetentionPolicy: v }))}
                        disabled={form.workspaceVolume === "ephemeral"}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="delete">Delete — delete namespace and PVCs</SelectItem>
                          <SelectItem value="retain" disabled={form.workspaceVolume === "ephemeral"}>Retain — keep PVs for recovery</SelectItem>
                        </SelectContent>
                      </Select>
                    </Field>
                    <label className="flex items-start gap-2.5 rounded-md border border-border px-3 py-2.5">
                      <input type="checkbox" className="mt-0.5 accent-primary" checked={form.deletionProtection} onChange={(e) => setForm((f) => ({ ...f, deletionProtection: e.target.checked }))} />
                      <span><span className="block text-sm font-medium">Deletion protection</span><span className="block text-xs text-muted-foreground">Prevents this agent from being deleted until you turn this off.</span></span>
                    </label>

                    <TagsField key={instance?.spec.id || "new"} value={form.tags} onChange={(tags) => setForm((f) => ({ ...f, tags }))} />
                    {allowCustomPodLabels && !templateMode && <div className="mt-4"><CustomPodLabelsField rows={form.customPodLabelRows} onChange={(customPodLabelRows) => setForm((f) => ({ ...f, customPodLabelRows }))} /></div>}

                    {!templateMode && showPersistentOnly && (
                      <>
                        {(activeDefinition?.interactive?.web || willExposeServer) && <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Exposure</p>}
                        {activeDefinition?.interactive?.web && (
                          <>
                            {allowHostnames ? (
                              <HostField
                                label="Ingress host"
                                suffix="ui"
                                {...hostFieldProps("ingressHost", "ingress")}
                              />
                            ) : (
                              <Field label="Ingress host" hint="Set by an admin; the default hostname is used.">
                                <Input disabled value={form.ingressHost || "(auto-assigned)"} />
                              </Field>
                            )}
                            {activeDefinition.adapter === "opencode" && !willExposeHost("ingressHost", "ingress") && (
                              <p className="text-xs text-muted-foreground -mt-2 mb-2">
                                The opencode web UI has no embedded tab. Without an external URL, use the Terminal tab.
                              </p>
                            )}
                            {activeDefinition.adapter === "opencode" && willExposeHost("ingressHost", "ingress") && (
                              <Field label="Protected by" hint="Scripts and opencode attach from outside the cluster need Password mode.">
                                <Select value={effectiveIngressAuth || "password"} onValueChange={(ingressAuth) => setForm((f) => ({ ...f, ingressAuth }))}>
                                  <SelectTrigger aria-label="Protected by: opencode web UI"><SelectValue /></SelectTrigger>
                                  <SelectContent>
                                    <SelectItem value="password">Password</SelectItem>
                                    <SelectItem value="agenthive" disabled={!surfaceAuthAvailable}>AgentHive sign-in</SelectItem>
                                  </SelectContent>
                                </Select>
                                {!surfaceAuthAvailable && <p className="mt-1 text-xs text-muted-foreground">{surfaceAuthReason}</p>}
                              </Field>
                            )}
                          </>
                        )}
                        {willExposeServer && (
                          <Field label="Server password" hint="Leave empty to generate a password. This uses Basic authentication; put an authenticating proxy in front if the hostname is reachable beyond a trusted network.">
                            <Input
                              type="password"
                              autoComplete="new-password"
                              value={form.serverPassword}
                              onChange={(e) => setForm((f) => ({ ...f, serverPassword: e.target.value }))}
                            />
                          </Field>
                        )}
                      </>
                    )}
                  </>
                )}

                {sectionShown("repo") &&
                  (!editingName ? (
                    <RepositoriesStep
                      repos={form.repos}
                      onChange={(repos) => setForm((f) => ({ ...f, repos }))}
                      savedRepos={savedRepos}
                      cloneIntoSubdir={form.cloneIntoSubdir}
                      onCloneIntoSubdirChange={(v) => setForm((f) => ({ ...f, cloneIntoSubdir: v }))}
                      hasSshCredential={form.sshCredentialId !== NONE}
                      toolboxOff={toolboxOff}
                      onAdd={() => setRepoPickerOpen(true)}
                      onGoToCredentials={() => goToStep(4)}
                    />
                  ) : (
                    <div className="text-sm">
                      <p className="text-muted-foreground mb-2">Cloned at creation. You can't change these repositories later.</p>
                      <ul className="space-y-1.5">
                        {cloneTargets.map((t) => (
                          <li key={t.path + t.url} className="rounded-md border border-border p-2">
                            <div className="font-mono text-xs break-all">{t.url}</div>
                            <div className="text-xs text-muted-foreground mt-0.5">
                              {t.ref ? `${t.ref} → ` : "default branch → "}
                              <code>{t.path}</code>
                            </div>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ))}

                {activeStep === 2 && (
                  <>
                  <CapabilitiesStep
                    catalog={catalog}
                    selected={capabilities}
                    onChange={setCapabilities}
                    agentType={form.agentType}
                    mode={form.mode}
                    isAdmin={isAdmin}
                    toolboxEnabled={!toolboxOff}
                    toolboxImage={harnessToolImages.find((img) => img.repository === form.toolsImageRepository && img.tag === form.toolsImageTag) || null}
                    defaultToolsDeliveryMode={deliveryDefault}
                    credentials={creds}
                    envCredentialIds={form.envCredentialIds}
                    buildkitIsolation={buildkitIsolationSetting}
                    renderConfig={(id) => (id === "toolbox" ? toolboxConfig : null)}
                    configSummary={(id) => (id === "toolbox" ? toolboxSummary : "")}
                    isChild={!!instance?.spec?.parentId}
                    hideHostFields={!!templateMode}
                    templateOwner={isAdmin && instance?.spec?.owner && instance.spec.owner !== user?.subject ? instance.spec.owner : undefined}
                    domain={domain}
                    surfaceAuthDefault={surfaceAuthDefault}
                    surfaceAuthAvailable={surfaceAuthAvailable}
                    surfaceAuthReason={surfaceAuthReason}
                    applySurfaceAuthDefault={!instance && !templateMode}
                  />
                  {Object.hasOwn(capabilities, "k8s-sandbox") && <SandboxPermissionSetPicker value={capabilities["k8s-sandbox"]?.permissionSets || []} onChange={(permissionSets) => setCapabilities((current) => ({ ...current, "k8s-sandbox": { ...(current["k8s-sandbox"] || {}), permissionSets } }))} />}
                  </>
                )}

                {STEPS[activeStep]?.id === "network" && (
                  <>
                  {modelProxyWarning && <Callout><p><strong>This agent couldn&apos;t reach its model.</strong>{" "}{modelProxyWarning.needsNoProxy ? <>The proxy refuses <code>{modelProxyWarning.host}</code>. Add the name to <strong>Skip the proxy for</strong>.</> : <>The proxy refuses <code>{modelProxyWarning.host}</code>. Add a preset that opens it.</>}</p><Button type="button" variant="secondary" size="sm" className="mt-2" onClick={addModelResolution}>{modelProxyWarning.needsNoProxy ? "Add name" : "Add preset"}</Button></Callout>}
                  {activeDefinition?.install?.npm && <p className="mb-3 rounded-md border border-amber-500/40 bg-amber-500/5 p-3 text-sm">This agent installs its CLI from npm when it starts. Under Restricted egress, select a preset that reaches your npm registry, or ask an administrator to apply an agent image override from the <a className="underline" href="/images">Images page</a>.</p>}
                  <NetworkStep
                    presets={agentEgress === "restricted" || (form.egressProxy === true) ? egressPresets : []}
                    proxyRestartPending={!!editingName && proxySettingsChanged(form, instance?.spec)}
                    templateMode={!!templateMode}
                    proxyMode={egressProxyMode}
                    proxyOn={form.egressProxy}
                    noProxy={form.noProxy}
                    onProxyChange={(change) => {
                      if (Object.hasOwn(change, "proxyOn")) {
                        const nextProxyOn = change.proxyOn;
                        setForm((f) => ({ ...f, egressProxy: nextProxyOn, egressPresets: proxyChoiceChangedPresets(f.egressPresets, egressPresets, nextProxyOn, networkPresetsTouched.current) }));
                      }
                      if (Object.hasOwn(change, "noProxy")) setForm((f) => ({ ...f, noProxy: change.noProxy }));
                      if (Object.hasOwn(change, "presets")) { networkStepTouched.current = true; networkPresetsTouched.current = true; setForm((f) => ({ ...f, egressPresets: change.presets })); }
                    }}
                    selected={form.egressPresets}
                    onChange={(presets) => { networkStepTouched.current = true; setForm((f) => ({ ...f, egressPresets: presets })); }}
                    buildEgressPresets={egressPresets}
                    buildEgressSelected={form.buildEgressPresets}
                    buildEgressOnChange={(presets) => { networkStepTouched.current = true; setForm((f) => ({ ...f, buildEgressPresets: presets })); }}
                    buildEgressDisabled={!(isAdmin || (buildkitFleetSettings?.values?.ownersMayChangeBuildEgress === true))}
                    childEgressPresets={egressPresets}
                    childEgressSelected={form.childEgressPresets}
                    childEgressOnChange={(presets) => { networkStepTouched.current = true; setForm((f) => ({ ...f, childEgressPresets: presets })); }}
                    hasBuildkit={!!capabilities.buildkit}
                    hasAgenthiveAccess={!!capabilities["agenthive-access"]}
                    isAdmin={isAdmin}
                    ownersMayChangeBuildEgress={buildkitFleetSettings?.values?.ownersMayChangeBuildEgress === true}
                    capabilityNames={Object.keys(capabilities).map((id) => catalog.find((c) => c.id === id)?.displayName || id)}
                  />
                  </>
                )}

                {showAdvanced && sectionShown("opencodeJson") && <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">opencode.json</h4>}
                {showAdvanced && sectionShown("opencodeJson") && (
                  <>
                    <Hint>
                      {editingName ? (
                        <>
                          Set at create. The agent owns this file now: edit <code>{opencodeConfigPath}</code> in the
                          agent&apos;s TTY. Changes survive restarts.
                        </>
                      ) : (
                        <>
                          Becomes the agent&apos;s <code>{opencodeConfigPath}</code>. You can edit it from the
                          agent&apos;s TTY after creation.
                        </>
                      )}
                    </Hint>
                    <OpencodeJsonEditor
                      value={form.opencodeConfigJson}
                      original={originalOpencodeJson}
                      onChange={(v) => setForm((f) => ({ ...f, opencodeConfigJson: v }))}
                      readOnly={opencodeReadOnly}
                    />
                  </>
                )}

                {sectionShown("secrets") && (
                  <>
                    <FieldLabel tip="ssh" extra={form.repos.length > 0 && <Pill className="border-amber-500/60 text-amber-300">needed to clone your repositories</Pill>}>
                      SSH deploy key
                    </FieldLabel>
                    {sshCreds.length === 0 && <Hint>No SSH credentials yet: create one on the Credentials page first.</Hint>}
                    {toolboxOff && <NeedsToolbox what="An SSH deploy key (git, ssh)" />}
                    <Select
                      disabled={toolboxOff && form.sshCredentialId === NONE}
                      value={form.sshCredentialId}
                      onValueChange={(v) => {
                        const credential = sshCreds.find((c) => c.id === v);
                        setForm((f) => ({ ...f, sshCredentialId: v, sshCredentialName: credential?.name || NONE }));
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={NONE}>— none —</SelectItem>
                        {(missingSsh || unsharedSsh) && (
                          <SelectItem value={form.sshCredentialId}>{form.sshCredentialName} ({unsharedSsh ? "no longer shared" : "deleted"})</SelectItem>
                        )}
                        {sshCreds.map((c) => (
                          <SelectItem key={c.id} value={c.id} title={c.description || undefined}>
                            {c.name}{c.shared ? " · Shared" : ""}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    {!editingName && form.repos.length > 0 && form.sshCredentialId === NONE && (
                      <p className="mt-1 text-[11.5px] text-red-400">{form.repos.length === 1 ? "The repository can't" : "The repositories can't"} be cloned without one.</p>
                    )}
                    {missingSsh && (
                      <p className="text-xs text-destructive mt-1">
                        SSH key "{form.sshCredentialName}" was deleted. Remove it or pick another key to save.
                      </p>
                    )}
                    {unsharedSsh && <p className="mt-1 text-xs text-muted-foreground">No longer shared with you. It stays attached; remove it to detach.</p>}

                    <div className="mb-2.5 mt-6 flex items-center gap-2.5">
                      <b className="text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">Environment secrets · {form.envCredentialIds.length}</b>
                      <HintButton tip="env" />
                      <Button type="button" variant="secondary" size="sm" className="ml-auto" onClick={() => setEnvPickerOpen(true)}>
                        <Plus className="mr-1 h-3.5 w-3.5" /> Add env secret
                      </Button>
                    </div>
                    {missingRequiredEnvKeys.length > 0 && <Callout tone="err">Selected capabilities need env credential keys: {[...new Set(missingRequiredEnvKeys.map(({ key }) => key))].join(", ")}. Attach one or more env credentials that provide them; custom environment variables do not count.</Callout>}
                    {form.envCredentialIds.length === 0 ? (
                      <p className="rounded-[10px] border border-dashed border-border px-4 py-5 text-center text-[13px] text-muted-foreground">
                        No environment secrets. <b className="font-semibold text-foreground">Add env secret</b> attaches a saved bundle; only variable names are shown, never values.
                      </p>
                    ) : (
                      <div className="space-y-2">
                        {envRows(form.envCredentialIds, form.envCredentialNames, envCreds, credentialRefs).map((row) => (
                          <div key={row.id} className={cn("flex items-center gap-2.5 rounded-[10px] border bg-background px-2.5 py-2", row.missing ? "border-red-500/60" : "border-border")}>
                            <span
                              className="flex h-[39px] w-[34px] shrink-0 items-center justify-center bg-muted text-[9px] font-extrabold text-muted-foreground"
                              style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}
                            >
                              ENV
                            </span>
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center gap-1.5">
                                <span className="text-[13px] font-semibold">{row.name}</span>
                                {row.shared && <Pill>shared · {row.owner}</Pill>}
                              </div>
                              {row.missing
                                ? <p className="mt-0.5 flex items-center gap-1 text-[11.5px] text-red-400"><TriangleAlert className="h-3 w-3" /> Deleted. Remove it to save.</p>
                                : row.state === "notShared"
                                  ? <p className="mt-0.5 text-[11.5px] text-muted-foreground">No longer shared with you. It stays attached; remove it to detach.</p>
                                : <div className="mt-0.5 flex flex-wrap gap-1">{(row.envKeys || []).map((k) => <code key={k} className="rounded bg-muted px-1.5 py-px text-[11px] text-muted-foreground">{k}</code>)}</div>
                              }
                            </div>
                            <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => {
                              setForm((f) => {
                                const index = f.envCredentialIds.indexOf(row.id);
                                return { ...f, envCredentialIds: f.envCredentialIds.filter((x) => x !== row.id), envCredentialNames: f.envCredentialNames.filter((_, i) => i !== index) };
                              });
                            }}>Remove</Button>
                          </div>
                        ))}
                      </div>
                    )}
                    <FileCredentialAttachments credentials={fileCreds} selectedIds={form.fileCredentialIds} credentialRefs={credentialRefs} onChange={(rows) => setForm((f) => ({ ...f, fileCredentialIds: rows.map((r) => r.id), fileCredentialNames: rows.map((r) => r.name) }))} />
                    {form.fileCredentialIds.some((id) => fileCreds.find((c) => c.id === id)?.envVar === "KUBECONFIG") && Object.hasOwn(capabilities, "k8s-sandbox") && <Callout tone="warn">KUBECONFIG changes kubectl's default away from the k8s-sandbox service account.</Callout>}
                    <CustomEnvStep rows={form.customEnv || []} onChange={(customEnv) => setForm((f) => ({ ...f, customEnv }))} isCreate={!editingName} />
                    {editingName && JSON.stringify(form.customEnv || []) !== JSON.stringify((instance.spec.env || []).map(({ name, value }) => ({ name, value }))) && (
                      <Callout tone="info">Saving environment variable changes marks the agent Restart pending. Restart the agent to apply them.</Callout>
                    )}
                  </>
                )}

                {sectionShown("customSkills") && (
                  <>
                    {/* Outdated warning for edit mode */}
                    {editingName && instance?.skillsOutdated && instance.skillsOutdated.length > 0 && (
                      <Callout tone="info">
                        <b className="font-semibold">{instance.skillsOutdated.length} skill(s) have been updated:</b> {instance.skillsOutdated.join(", ")}. Saving applies the new versions (no restart needed unless you also add or remove skills).
                      </Callout>
                    )}
                    <SkillsStep
                      builtIn={builtInSkills(capabilities, catalog)}
                      names={form.customSkills}
                      library={customSkills}
                      outdated={(editingName && instance?.skillsOutdated) || []}
                      missing={missingSkills}
                      onAdd={() => setSkillPickerOpen(true)}
                      onView={(skill) => {
                        if (!skill?._builtIn) {
                          setViewSkill(skill);
                          return;
                        }
                        setViewSkill({ ...skill, body: "", error: "", loading: true });
                        loadCapabilitySkill(skill.capabilityId, capabilitySkillCache.current, api.getCapability).then((loaded) => {
                          // Ignore a late answer for a viewer that was closed or switched.
                          setViewSkill((prev) => (prev && prev._builtIn && prev.capabilityId === skill.capabilityId
                            ? { ...prev, body: loaded.body, error: loaded.error, loading: false }
                            : prev));
                        });
                      }}
                      onRemove={(name) => setForm((f) => ({ ...f, customSkills: f.customSkills.filter((n) => n !== name) }))}
                    />
                  </>
                )}
              </div>

              <aside className="hidden w-[360px] shrink-0 flex-col overflow-y-auto border-l border-border bg-[hsl(240_4%_6.5%)] lg:flex">
                  <HivePreview {...hivePreviewProps} />
              </aside>
            </div>

            {applying && progress?.length > 0 && (
              <div className="px-6 py-3 border-t border-border">
                <p className="mb-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">Applying</p>
                <StepList steps={progress} compact />
              </div>
            )}
            {hostWarnings.length > 0 && (
              <div className="flex items-start gap-1.5 rounded-md border border-amber-500/40 bg-amber-500/10 px-6 py-3 text-sm text-amber-700 dark:text-amber-300 border-t border-border">
                <TriangleAlert className="h-4 w-4 mt-0.5 shrink-0" />
                <div>
                  <p className="font-medium">Hostname conflicts detected:</p>
                  <ul className="mt-1 space-y-0.5 list-disc list-inside">
                    {hostWarnings.map((w, i) => (
                      <li key={i}>{w}</li>
                    ))}
                  </ul>
                  <p className="mt-2 text-xs">This will not block {editingName ? "saving" : "creation"}, but traffic may be routed to the wrong instance.</p>
                </div>
              </div>
            )}
          </DialogBody>
          <DialogFooter className="flex-row flex-wrap items-center gap-2 bg-transparent px-4 py-3 sm:px-5">
            {!templateMode && <Button type="button" variant="secondary" onClick={() => setSaveAsOpen(true)}>Save as template…</Button>}
            {error ? (
              <span role="alert" className="flex basis-full items-start gap-1 text-xs text-red-400 sm:mr-auto sm:basis-auto"><X className="mt-px h-3 w-3 shrink-0" /> {error}. The dialog stays open; nothing was {editingName ? "saved" : "created"}{/credentials need a value after a restore/i.test(error) && <> <button type="button" className="underline" onClick={() => { onOpenChange(false); onNavigate?.({ type: "credentials" }); }}>Enter the value on the Credentials page</button>.</>}</span>
            ) : dialogFooterMessage ? (
              <span className="basis-full text-xs text-muted-foreground sm:mr-auto sm:basis-auto">
                {blocked && firstStep !== null ? (
                  <>
                    {editingName
                      ? <>Fix <button type="button" className="text-accent underline hover:no-underline" onClick={() => goToStep(firstStep)}>{STEPS[firstStep].label}</button> to save.</>
                      : blockingTarget === "name"
                        ? <>Fix the <button type="button" className="text-accent underline hover:no-underline" onClick={() => goToStep(0)}>name (top)</button> to create.</>
                        : <>Fix <button type="button" className="text-accent underline hover:no-underline" onClick={() => goToStep(firstStep)}>{STEPS[firstStep].label}</button> to create.</>
                    }
                  </>
                ) : (
                  dialogFooterMessage
                )}
              </span>
            ) : (
              <span className="hidden sm:mr-auto sm:block" />
            )}
            {applying ? (
              <Button
                type="button"
                variant="secondary"
                onClick={() => {
                  onOpenChange(false);
                  onApplyingInBackground?.(editingName);
                }}
                className="h-9 px-2.5 text-[13px] sm:h-10 sm:px-4 sm:text-sm"
              >
                Close, keep applying in background
              </Button>
            ) : (
              <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} className="h-9 border border-border px-2.5 text-[13px] sm:h-10 sm:px-4 sm:text-sm">
                Cancel
              </Button>
            )}
            {activeStep > 0 && <Button type="button" variant="secondary" onClick={() => goToStep(activeStep - 1)} className="h-9 px-2.5 text-[13px] sm:h-10 sm:px-4 sm:text-sm"><ArrowLeft className="h-3 w-3" /> Back</Button>}
            {activeStep < STEPS.length - 1 && <Button type="button" variant="secondary" onClick={() => goToStep(activeStep + 1)} className="h-9 px-2.5 text-[13px] sm:h-10 sm:px-4 sm:text-sm"><span className="sm:hidden">Next</span><span className="hidden sm:inline">Next: {STEPS[activeStep + 1].label}</span> <ArrowRight className="h-3 w-3" /></Button>}
            {!editingName && !templateMode && quotaLabel(quota) && <span className="mr-auto text-xs text-muted-foreground">{quotaLabel(quota)}</span>}
            <Button type="submit" disabled={submitting || !!opencodeJsonError || blocked || (!templateMode && editingName && !hasChanges)} title={blocked ? blockingMessage : !templateMode && editingName && !hasChanges ? "No changes to save" : undefined} className="ml-auto h-9 px-3 text-[13px] sm:ml-0 sm:h-10 sm:px-4 sm:text-sm">
              {submitting
                ? templateMode ? "Saving…" : editingName
                  ? applying
                    ? "Applying…"
                    : "Saving…"
                  : "Checking…"
                : hostWarnings.length > 0
                  ? editingName
                    ? "Save anyway"
                    : "Create anyway"
                  : templateMode ? "Save template" : editingName
                    ? "Save"
                    : "Create"}
            </Button>
           </DialogFooter>
          </DialogStepper>
        </form>}
        {helperOpen && helperCanOpen && <div className="fixed inset-0 z-[60] bg-card lg:absolute lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[380px] lg:border-l lg:border-border"><HelperPanelBoundary onClose={() => setHelperOpen(false)}><AskHelperPanel placeID={helperPlaceID} values={helperValues} availability={helperAvailability} conversationKey={helperConversationKey} onClose={() => setHelperOpen(false)} returnFocusRef={helperButtonRef} insideDialog className="flex h-full min-h-0 w-full flex-col bg-background" /></HelperPanelBoundary></div>}
      </DialogContent>
      <AgentBackupDialog instance={instance} open={upgradeBackupOpen} onOpenChange={setUpgradeBackupOpen} />
      <SaveAsTemplateDialog open={saveAsOpen} onOpenChange={setSaveAsOpen} instanceId={editingId || undefined} user={user} labelsEntered={form.customPodLabelRows.some((row) => row.key.trim() || row.value.trim())} payload={() => buildTemplatePayload({ name: "Setup", instance: buildTemplateInstancePayload(), modes: {}, parameters: [] })} onCreated={(template, openParameters) => {
        if (openParameters) setCreatedTemplate(template);
      }}/>
      {createdTemplate && <InstanceDialog open onOpenChange={(next) => !next && setCreatedTemplate(null)} user={user} authMode={authMode} instance={{ spec: createdTemplate.instance }} templateMode={{ template: createdTemplate, initialStep: "parameters", onSaved: async (payload) => { const updated = await api.updateTemplate(createdTemplate.id, payload); setCreatedTemplate(null); return updated; }}}/>}
      <ToolboxImagePicker
        open={toolboxPickerOpen}
        onOpenChange={setToolboxPickerOpen}
        images={harnessToolImages}
        currentId={selectedHarnessImage}
        onSelect={(img) => handleHarnessImageSelect(img.name)}
      />
      <ToolboxImageView
        open={toolboxViewOpen}
        onOpenChange={setToolboxViewOpen}
        image={harnessToolImages.find((img) => img.name === selectedHarnessImage) || null}
      />
      <EnvSecretPicker
        open={envPickerOpen}
        onOpenChange={setEnvPickerOpen}
        credentials={envCreds}
        selectedIds={form.envCredentialIds}
        onToggle={(cred) => toggleEnvCred(cred, !form.envCredentialIds.includes(cred.id))}
      />
      <SkillPicker
        open={skillPickerOpen}
        onOpenChange={setSkillPickerOpen}
        skills={customSkills}
        selectedNames={form.customSkills}
        onToggle={(skill) => setForm((f) => ({
          ...f,
          customSkills: f.customSkills.includes(skill.name)
            ? f.customSkills.filter((n) => n !== skill.name)
            : [...f.customSkills, skill.name],
        }))}
      />
      <SkillView
        open={!!viewSkill}
        onOpenChange={(open) => !open && setViewSkill(null)}
        skill={viewSkill}
        capability={viewSkill?._builtIn ? { id: viewSkill.capabilityId, displayName: viewSkill.capability } : undefined}
      />
      <RepoPickerDialog
        open={repoPickerOpen}
        onOpenChange={setRepoPickerOpen}
        savedRepos={savedRepos}
        selectedRepos={form.repos}
        onAdd={(repo) => setForm((f) => ({ ...f, repos: [...f.repos, repo] }))}
      />
    </Dialog>
  );
}
