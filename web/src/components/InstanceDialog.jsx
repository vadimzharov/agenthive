import React, { useEffect, useMemo, useRef, useState } from "react";
import { Info, TriangleAlert, ArrowDownCircle, Lock, ArrowLeft, ArrowRight, X, Plus } from "lucide-react";
import { Dialog, DialogContent, DialogFooter, DialogBody } from "./ui/dialog";
import { Field, Hint } from "./ui/label";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { api } from "../lib/api";
import { StepList } from "./InstanceStatus";
import { CapabilitiesStep } from "./instance-dialog/CapabilitiesStep";
import { HivePreview } from "./instance-dialog/HivePreview";
import { capabilitiesFromInstance, createCapabilitiesPayload, updateCapabilitiesPayload } from "./instance-dialog/capabilityPayload";
import { buildEditDiffRows } from "./instance-dialog/editDiff";
import { computeBlockingState } from "./instance-dialog/blockingState.js";
import { ToolboxImagePicker, ToolboxImageView } from "./instance-dialog/ToolboxImagePicker";
import { EnvSecretPicker, SkillPicker } from "./instance-dialog/EnvSkillPicker";
import { SkillView } from "./instance-dialog/SkillView";
import { HintButton } from "./instance-dialog/HintButton";
import { DialogStepper, Pill } from "./instance-dialog/DialogStepper";
import { RepositoriesStep } from "./instance-dialog/RepositoriesStep";
import { SkillsStep, builtInSkills } from "./instance-dialog/SkillsStep";
import { loadCapabilitySkill } from "./instance-dialog/capabilitySkill.js";
import { clonePaths } from "../lib/clonePaths.js";
import { RepoPickerDialog } from "./instance-dialog/RepoPickerDialog";
import { OpencodeJsonEditor, validateOpencodeJson, regeneratedOpencodeKeys } from "./OpencodeJsonEditor";
import { cn, describeUpdate } from "../lib/utils";

const NONE = "__none__";
const CONFIG_SAVEABLE_AGENT_TYPES = new Set(["opencode", "claude", "codex"]);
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

// A library item (credential or custom skill) this instance still refers
// to but that no longer exists -- deleted by hand in Kubernetes, or before
// the in-use delete checks existed (issue #101). Shown checked so the
// admin can see it and uncheck it to detach; the backend rejects saving
// while it's still attached.
// credential: a credential reference missing from the caller's list may
// also exist but be invisible to them -- unshared by an admin, or another
// user's credential on an instance an admin is editing -- and the server
// keeps those attached (#227), so don't claim it's gone.
function MissingRefRow({ name, onDetach, credential = false }) {
  return (
    <label className="flex items-center gap-2 text-sm text-destructive">
      <Checkbox checked onCheckedChange={(v) => v !== true && onDetach()} />
      <span>
        <span className="font-medium">{name}</span> --{" "}
        {credential ? "not in your credentials (deleted, or no longer shared with you); uncheck to detach" : "no longer exists; uncheck to detach"}
      </span>
    </label>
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
        ? `Default: ${preview} -- the ID is assigned on create. Type to override.`
        : "No default domain is set in Settings -- type a hostname, or leave empty for none.";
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
const AGENT_TILES = [
  { value: "opencode", label: "opencode", sub: "Web UI + terminal" },
  { value: "claude", label: "Claude Code", sub: "Terminal UI" },
  { value: "codex", label: "Codex CLI", sub: "Terminal UI" },
];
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
            <span className="block text-[13px] font-semibold text-foreground">{opt.label}</span>
            <span className="block text-[11.5px] text-muted-foreground">{opt.sub}</span>
          </button>
        );
      })}
    </div>
  );
}

// A setting's label: name, hint, then "optional" or a lock (edit mode).
function FieldLabel({ children, tip, optional, locked, extra }) {
  return (
    <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-foreground">
      {children}
      {tip && <HintButton tip={tip} />}
      {extra}
      {optional && <span className="font-normal text-muted-foreground">optional</span>}
      {locked && <span className="flex items-center gap-1 font-normal text-muted-foreground"><Lock className="h-[11px] w-[11px]" /> set at creation</span>}
    </div>
  );
}

const TOOLS_DELIVERY_MODE_OPTIONS = [
  { value: "copy", label: "Copy", description: "Init container -- works on any cluster" },
  { value: "image-volume", label: "Image volume", description: "No copy, needs cluster support" },
];

const EMPTY_FORM = {
  name: "",
  agentType: "opencode",
  runtimeClassName: NONE,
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
  volumeRetentionPolicy: "",
  // [{ key, url, ref, savedId? }] -- see instance-dialog/RepositoriesStep.jsx (issue #22).
  repos: [],
  cloneIntoSubdir: false,
  ingressHost: "",
  serverPassword: "",
  llmBaseUrl: "",
  llmModels: "",
  llmSetDefault: false,
  opencodeConfigJson: "",
  sshCredentialId: NONE,
  sshCredentialName: NONE,
  envCredentialIds: [],
  envCredentialNames: [],
  dockerConfigCredentialIds: [],
  dockerConfigCredentialNames: [],
  customSkills: [],
};

export function InstanceDialog({ open, onOpenChange, instance, onSaved, onCreate, onApplyingInBackground, user }) {
  const editingId = instance ? instance.spec.id : null;
  const editingName = instance ? instance.spec.name : null;
  const [form, setForm] = useState(EMPTY_FORM);
  const [creds, setCreds] = useState([]);
  // null until loaded: "missing" is only known once the library list is in.
  const [credsLoaded, setCredsLoaded] = useState(false);
  const [skillsLoaded, setSkillsLoaded] = useState(false);
  const [llmEndpoints, setLlmEndpoints] = useState([]);
  const [runtimeClasses, setRuntimeClasses] = useState([]);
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
  // Custom gateway chosen with nothing typed yet (else "none" would show).
  const [llmCustomOpen, setLlmCustomOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [error, setError] = useState("");
  const [gatedFields, setGatedFields] = useState([]);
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
  const [capabilities, setCapabilities] = useState({});
  const [capabilitiesBaseline, setCapabilitiesBaseline] = useState({});
  const waitAbort = useRef(null);
  useEffect(() => {
    if (!open) waitAbort.current?.abort();
  }, [open]);
  // The opencode.json the editor was prefilled with -- the instance's
  // effective, rendered file (issue #65), not just spec.opencodeConfigJson,
  // which is empty whenever the whole file came from the LLM provider
  // section. Update sends opencodeConfigJson only when the editor differs
  // from this, so an untouched editor never rewrites the stored config.
  const [originalOpencodeJson, setOriginalOpencodeJson] = useState("");
  // Fleet-wide default domain (Settings panel) -- only used to preview
  // the server-assigned default hostnames (hive-<id>-<suffix>.<domain>,
  // issue #110). The instance ID doesn't exist until Create, so the
  // server fills in every host field the user left untouched; hostTouched
  // tracks which ones they edited (an edited-to-empty field means "no
  // public hostname").
  const [domain, setDomain] = useState("");
  const [exposeByDefault, setExposeByDefault] = useState(false);
  const [hostTouched, setHostTouched] = useState(NO_HOSTS_TOUCHED);
  // Which surfaces the user wants a generated default hostname for
  // (only used on create when exposeByDefault is false).
  const [hostExposed, setHostExposed] = useState({ ingress: false, codeServer: false, browser: false, terminal: false });
  const [activeStep, setActiveStep] = useState(0);
  const [nameTouched, setNameTouched] = useState(false);
  const [visitedSteps, setVisitedSteps] = useState(() => new Set(["agent"]));
  // User-field-gating settings (issue #228) -- fetched on open so the
  // dialog can hide/disable controls for non-admin users.
  const [gatingSettings, setGatingSettings] = useState(null);
  const isAdmin = user?.role === "admin";
  // Gating: compute derived values for the UI controls. When
  // gatingSettings hasn't loaded yet (null), defer to isAdmin so the
  // dialog renders immediately without a flash.
  const allowHostnames = isAdmin || (gatingSettings && gatingSettings.allowHostnameOverrides);
  const allowBuildkit = isAdmin || (gatingSettings && gatingSettings.allowBuildkit);
  const allowSandbox = isAdmin || (gatingSettings && gatingSettings.allowK8sSandbox);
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
  const envCreds = useMemo(() => creds.filter((c) => c.kind === "env"), [creds]);
  const registryCreds = useMemo(() => creds.filter((c) => c.kind === "registry"), [creds]);
  const missingFrom = (names, list) => names.filter((name) => !list.some((item) => item.name === name));
  // Attached names with no matching library item of the right kind.
  const missingSsh = credsLoaded && form.sshCredentialId !== NONE && !sshCreds.some((c) => c.id === form.sshCredentialId);
  const missingEnv = credsLoaded ? form.envCredentialIds.filter((id) => !envCreds.some((c) => c.id === id)) : [];
  const missingRegistry = credsLoaded ? form.dockerConfigCredentialIds.filter((id) => !registryCreds.some((c) => c.id === id)) : [];
  const missingSkills = skillsLoaded ? missingFrom(form.customSkills, customSkills) : [];
  const missingRefs = [
    missingSsh && `SSH key "${form.sshCredentialName}" (Secrets)`,
    ...missingEnv.map((id) => `env credential "${form.envCredentialNames[form.envCredentialIds.indexOf(id)] || id}" (Secrets)`),
    ...missingRegistry.map((id) => `registry credential "${form.dockerConfigCredentialNames[form.dockerConfigCredentialIds.indexOf(id)] || id}" (Docker build)`),
    ...missingSkills.map((n) => `custom skill "${n}" (Custom skills)`),
  ].filter(Boolean);
  useEffect(() => {
    if (!open) return;
    setError("");
    setHostWarnings([]);
    setGatedFields([]);
    setSelectedEndpoint(CUSTOM_ENDPOINT);
    setHostTouched(NO_HOSTS_TOUCHED);
    setHostExposed({ ingress: false });
    setActiveStep(instance ? 5 : 0);
    setNameTouched(false);
    setVisitedSteps(new Set(["agent"]));
    setCredsLoaded(false);
    setSkillsLoaded(false);
    api
      .listCredentials()
      .then((c) => {
        setCreds(c);
        setCredsLoaded(true);
        if (instance) {
          const s = instance.spec;
          const resolveOne = (id, name, kind) => {
            if (!id && !name) return { id: NONE, name: NONE };
            const credential = c.find((cred) => cred.kind === kind && (cred.id === id || cred.name === name));
            return { id: credential?.id || id || name, name: credential?.name || name || id };
          };
          const resolveMany = (ids, names, kind) => {
            const refs = ids?.length ? ids : names || [];
            const credentials = refs.map((ref) => c.find((cred) => cred.kind === kind && (cred.id === ref || cred.name === ref)));
            return {
              ids: credentials.map((credential, index) => credential?.id || refs[index]),
              names: credentials.map((credential, index) => credential?.name || (names || [])[index] || refs[index]),
            };
          };
          const env = resolveMany(s.envCredentialIds, s.envCredentialNames, "env");
          const registry = resolveMany(s.dockerConfigCredentialIds, s.dockerConfigCredentialNames, "registry");
          setForm((f) => ({
            ...f,
            sshCredentialId: resolveOne(s.sshCredentialId, s.sshCredentialName, "ssh").id,
            sshCredentialName: resolveOne(s.sshCredentialId, s.sshCredentialName, "ssh").name,
            envCredentialIds: env.ids,
            envCredentialNames: env.names,
            dockerConfigCredentialIds: registry.ids,
            dockerConfigCredentialNames: registry.names,
          }));
        }
      })
      .catch((err) => setError(`Failed to load saved credentials: ${err.message}`));
    api.listRuntimeClasses().then(setRuntimeClasses).catch(() => setRuntimeClasses([]));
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
      })
      .catch(() => {
        setDomain("");
        setExposeByDefault(false);
      });
    api
      .getUserFieldGatingSettings()
      .then(setGatingSettings)
      .catch(() => setGatingSettings({}));
    api
      .getBuildkitSettings()
      .then((s) => setBuildkitIsolationSetting(s.isolation || ""))
      .catch(() => setBuildkitIsolationSetting(""));
    api
      .getHarnessToolImages()
      .then((imgs) => {
        setHarnessToolImages(imgs);
        if (instance) {
          const s = instance.spec;
          const match = imgs.find((img) => img.repository === s.toolsImageRepository && img.tag === s.toolsImageTag);
          setSelectedHarnessImage(
            match ? match.name : s.toolsImageRepository || s.toolsImageTag ? CUSTOM_HARNESS_IMAGE : ""
          );
        } else {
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
          const baseline = capabilitiesFromInstance(instance);
          setCapabilitiesBaseline(baseline);
          setCapabilities(baseline);
        } else {
          setCapabilitiesBaseline({});
          setCapabilities({ toolbox: { delivery: "copy" } });
        }
      })
      .catch(() => setCatalog([]));

    if (instance) {
      const s = instance.spec;
      setForm({
        ...EMPTY_FORM,
        name: s.name,
        agentType: s.agentType || "opencode",
        runtimeClassName: s.runtimeClassName || NONE,
        mode: s.mode || "persistent",
        taskInstructions: s.taskInstructions || "",
        imageRepository: s.imageRepository || "",
        imageTag: s.imageTag || "",
        toolsImageRepository: s.toolsImageRepository || "",
        toolsImageTag: s.toolsImageTag || "",
        storageConfigSize: s.storageConfigSize || "",
        storageDataSize: s.storageDataSize || "",
        storageWorkspaceSize: s.storageWorkspaceSize || "",
        volumeRetentionPolicy: s.volumeRetentionPolicy || "",
        ingressHost: s.ingressHost || "",
        opencodeConfigJson: instance.opencodeConfigEffective || s.opencodeConfigJson || "",
        llmBaseUrl: s.llmBaseUrl || "",
        llmModels: (s.llmModels || []).join("\n"),
        llmSetDefault: s.llmSetDefault === true,
        sshCredentialId: s.sshCredentialId || s.sshCredentialName || NONE,
        sshCredentialName: s.sshCredentialName || NONE,
        envCredentialIds: s.envCredentialIds || s.envCredentialNames || [],
        envCredentialNames: s.envCredentialNames || [],
        dockerConfigCredentialIds: s.dockerConfigCredentialIds || s.dockerConfigCredentialNames || [],
        dockerConfigCredentialNames: s.dockerConfigCredentialNames || [],
        customSkills: s.customSkills || [],
      });
      setOriginalOpencodeJson(instance.opencodeConfigEffective || s.opencodeConfigJson || "");
    } else {
      setForm(EMPTY_FORM);
      setOriginalOpencodeJson("");
      autoFillImage("opencode");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, instance]);

  async function autoFillImage(agentType) {
    try {
      const defaults = await api.getAgentDefaults();
      const match = defaults.find((d) => d.agentType === agentType);
      if (match) {
        setForm((f) => ({ ...f, imageRepository: match.repository, imageTag: match.tag }));
      }
    } catch {
      // non-fatal convenience fill-in, same as the vanilla UI
    }
  }

  function handleAgentTypeChange(value) {
    // restoreConfigFrom only ever makes sense for the agent type it was
    // picked under (the field itself is hidden otherwise) -- reset it
    // rather than silently submitting a stale selection the backend
    // would just reject.
    setForm((f) => ({
      ...f,
      agentType: value,
      restoreConfigFrom: NONE,
    }));
    if (!editingName) autoFillImage(value);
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
    }));
  }

  function handleHarnessImageSelect(value) {
    setSelectedHarnessImage(value);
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

  function toggleDockerConfigCred(credential, checked) {
    setForm((f) => {
      if (checked) {
        return {
          ...f,
          dockerConfigCredentialIds: [...f.dockerConfigCredentialIds, credential.id],
          dockerConfigCredentialNames: [...f.dockerConfigCredentialNames, credential.name],
        };
      }
      const index = f.dockerConfigCredentialIds.indexOf(credential.id);
      return {
        ...f,
        dockerConfigCredentialIds: f.dockerConfigCredentialIds.filter((id) => id !== credential.id),
        dockerConfigCredentialNames: f.dockerConfigCredentialNames.filter((_, i) => i !== index),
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

  function buildPayload(forCreate) {
    const payload = {
      runtimeClassName: form.runtimeClassName === NONE ? "" : form.runtimeClassName,
      imageRepository: form.imageRepository,
      imageTag: form.imageTag,
      toolsImageRepository: form.toolsImageRepository,
      toolsImageTag: form.toolsImageTag,
      storageConfigSize: form.storageConfigSize,
      storageDataSize: form.storageDataSize,
      storageWorkspaceSize: form.storageWorkspaceSize,
      volumeRetentionPolicy: form.volumeRetentionPolicy,
      ingressHost: form.ingressHost,
      serverPassword: form.serverPassword,
      opencodeConfigJson: form.opencodeConfigJson,
      llmBaseUrl: form.llmBaseUrl,
      llmModels: form.llmModels.split("\n").map((l) => l.trim()).filter(Boolean),
      sshCredentialId: form.sshCredentialId === NONE ? "" : form.sshCredentialId,
      sshCredentialName: form.sshCredentialName === NONE ? "" : form.sshCredentialName,
      envCredentialIds: form.envCredentialIds,
      envCredentialNames: form.envCredentialNames,
      dockerConfigCredentialIds: form.dockerConfigCredentialIds,
      dockerConfigCredentialNames: form.dockerConfigCredentialNames,
      customSkills: form.customSkills,
    };
    if (forCreate) {
      payload.capabilities = createCapabilitiesPayload(capabilities);
    } else {
      payload.capabilities = updateCapabilitiesPayload(capabilitiesBaseline, capabilities);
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
      payload.llmSetDefault = form.llmSetDefault;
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
    }
    return payload;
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

  async function handleSubmit(ev) {
    ev.preventDefault();
    setError("");

    if (blocked) {
      if (firstStep !== null) setActiveStep(firstStep);
      return;
    }

    if (opencodeJsonError) {
      setActiveStep(0);
      setError("opencode.json is not valid JSON -- fix it before saving.");
      return;
    }

    // A missing name doesn't disable Create; clicking it shows why.
    if (!form.name.trim()) {
      setNameTouched(true);
      setError("Name is required");
      return;
    }

    // If host warnings are showing, the user clicked "Save anyway" / "Create anyway".
    // Re-run the precheck to stop on errors, ignore warnings, then proceed.
    if (hostWarnings.length > 0) {
      if (editingName) {
        // Save anyway: re-check for errors.
        setSubmitting(true);
        try {
          const result = await api.checkUpdateInstance(editingId, buildPayload(false));
          const w = result?.warnings || [];
          if (w.length > 0) {
            // Still has warnings -- user confirmed, proceed.
          }
        } catch (err) {
          handlePrecheckError(err);
          setSubmitting(false);
          return;
        }
        setSubmitting(false);
        setHostWarnings([]);
        // Proceed with save.
        setSubmitting(true);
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
        return;
      } else {
        // Create anyway: re-check for errors, proceed on success.
        // The precheck is awaited so errors surface before the dialog closes
        // (AGENTS.md: "A dialog shouldn't close before a fast, knowable failure comes back").
        setSubmitting(true);
        try {
          const result = await api.checkCreateInstance(buildPayload(true));
          // Warnings exist but user confirmed -- proceed with create.
        } catch (err) {
          handlePrecheckError(err);
          setSubmitting(false);
          return;
        }
        setSubmitting(false);
        setHostWarnings([]);
        onCreate(buildPayload(true));
        return;
      }
    } else if (editingName) {
      // Pre-check for hostname conflicts before saving.
      try {
        const result = await api.checkUpdateInstance(editingId, buildPayload(false));
        const warnings = result?.warnings || [];
        if (warnings.length > 0) {
          setHostWarnings(formatConflictWarnings(warnings));
          return;
        }
      } catch (err) {
        handlePrecheckError(err);
        return;
      }
      // Proceed with save.
      setSubmitting(true);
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
      return;
    } else {
      // Create path: pre-check first.
      // The precheck is awaited so errors surface before the dialog closes
      // (AGENTS.md: "A dialog shouldn't close before a fast, knowable failure comes back").
      setSubmitting(true);
      try {
        const result = await api.checkCreateInstance(buildPayload(true));
        const warnings = result?.warnings || [];
        if (warnings.length > 0) {
          setHostWarnings(formatConflictWarnings(warnings));
          setSubmitting(false);
          return;
        }
      } catch (err) {
        handlePrecheckError(err);
        setSubmitting(false);
        return;
      }
      setSubmitting(false);
      onCreate(buildPayload(true));
      return;
    }
  }

  const showOpencodeOnly = form.agentType === "opencode";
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
  const willExposeServer = willExposeHost("ingressHost", "ingress");
  const hasBrowser = Object.hasOwn(capabilities, "browser");
  const podSecurity = hasBrowser
    ? { level: "baseline", reason: "browser runs as root with added capabilities" }
    : { level: "restricted", reason: "" };

  // Left-nav sections -- each maps 1:1 to what used to be a top-level
  // Field/Fieldset/CollapsibleFieldset in the old single scrolling form.
  // "visible" mirrors exactly the conditions those elements used to be
  // shown/hidden under; a hidden section simply doesn't appear in the nav.
  const opencodeJsonError =
    form.agentType === "opencode" ? validateOpencodeJson(form.opencodeConfigJson) : null;
  const opencodeManagedKeys = [];
  if (form.llmBaseUrl.trim()) {
    opencodeManagedKeys.push({
      key: "provider.llm",
      note: "npm, name, options.baseURL, options.apiKey and the model list are regenerated; per-model settings and other options are kept",
    });
    if (form.llmSetDefault) {
      opencodeManagedKeys.push({ key: "model", note: "filled in only when you don't set it" });
    }
  }

  const opencodeRegenerated =
    form.agentType === "opencode" && !opencodeJsonError && form.opencodeConfigJson !== originalOpencodeJson
      ? regeneratedOpencodeKeys(
          form.opencodeConfigJson,
          originalOpencodeJson,
          form.llmBaseUrl.trim(),
          form.llmModels.split("\n").map((l) => l.trim()),
        )
      : [];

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
    { id: "review", label: "Review", sub: "summary", sections: [], stepperId: "review" },
  ];
  // Advanced opens by itself when something in it needs fixing.
  const showAdvanced = advancedOpen || !!opencodeJsonError;
  const advancedSummary = ["image", "storage", "runtime class", "agent UI access", showOpencodeOnly && "opencode.json"].filter(Boolean).join(" · ");
  const sectionShown = (id) => STEPS[activeStep].sections.includes(id) && visibleSections.some((s) => s.id === id);
  const stepHasError = (index) => {
    const step = STEPS[index];
     if (step.id === "agent") return !!opencodeJsonError || (form.mode === "task" && !form.taskInstructions.trim());
     if (step.id === "creds") return missingRefs.some((ref) => ref.includes("Secrets"));
     if (step.id === "skills") return missingSkills.length > 0;
     if (step.id === "repos") return !toolboxOff && form.repos.some((repo) => !repo.url.trim());
     if (step.id === "caps") return toolboxOff && Object.keys(capabilities).some((id) => {
       const cap = catalog.find((c) => c.id === id);
       return cap?.requires?.toolbox;
     });
    return false;
  };
  const stepChanged = (index) => {
    if (!instance) return false;
    const spec = instance.spec;
    if (index === 0) return form.runtimeClassName !== (spec.runtimeClassName || NONE) || form.imageRepository !== (spec.imageRepository || "") || form.imageTag !== (spec.imageTag || "") || form.toolsImageRepository !== (spec.toolsImageRepository || "") || form.toolsImageTag !== (spec.toolsImageTag || "") || form.storageConfigSize !== (spec.storageConfigSize || "") || form.storageDataSize !== (spec.storageDataSize || "") || form.storageWorkspaceSize !== (spec.storageWorkspaceSize || "") || form.volumeRetentionPolicy !== (spec.volumeRetentionPolicy || "") || form.llmBaseUrl !== (spec.llmBaseUrl || "") || form.llmModels !== (spec.llmModels || []).join("\n") || form.opencodeConfigJson !== (instance.opencodeConfigEffective || spec.opencodeConfigJson || "");
    if (index === 1) return false;
    if (index === 2) return JSON.stringify(Object.keys(capabilities).sort()) !== JSON.stringify(Object.keys(capabilitiesBaseline).sort()) || JSON.stringify(updateCapabilitiesPayload(capabilitiesBaseline, capabilities)) !== JSON.stringify({});
    if (index === 3) return JSON.stringify([...form.customSkills].sort()) !== JSON.stringify([...(spec.customSkills || [])].sort());
    if (index === 4) return form.sshCredentialId !== (spec.sshCredentialId || spec.sshCredentialName || NONE) || JSON.stringify([...form.envCredentialIds].sort()) !== JSON.stringify([...(spec.envCredentialIds || spec.envCredentialNames || [])].sort());
    return false;
  };
  const hasChanges = STEPS.some((_, i) => stepChanged(i));

  const nameErrors = [
    !form.name.trim() ? "Name is required" : !/^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(form.name) ? "Name: lowercase letters, digits and '-'" : "",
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
  const { blocked, firstStep, target: blockingTarget, message: blockingMessage } = computeBlockingState(
    STEPS,
    blockingStepStatuses,
    nameErrors,
    !!editingName,
  );

  useEffect(() => {
    // Steps rendered by their own component (Capabilities, Review) have no
    // sections; only a step whose sections are all hidden falls back.
    const sections = STEPS[activeStep].sections;
    if (sections.length > 0 && !sections.some((id) => visibleSections.some((s) => s.id === id))) {
      setActiveStep(0);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeStep, form.agentType, form.mode, editingName, cloneTargets.length]);

  function renderSectionHelp(sectionId) {
    switch (sectionId) {
      case "basics":
        return (
          <p>
            Every instance needs a unique name (a valid DNS label). The name is only a label: AgentHive
            deploys the instance into its own namespace, <code>hive-&lt;id&gt;</code>, where the ID is
            random and assigned on create. Agent and Mode are both locked in at creation: Agent picks which
            coding CLI actually runs (opencode has its own web UI; Claude Code and Codex CLI each expose only
            a terminal), and Mode decides whether this becomes an always-on instance with a persistent UI, or
            a one-time task that runs a single instruction to completion and then exits. Runtime class is the
            one setting here that stays changeable later -- it swaps which container runtime (e.g. gVisor,
            Kata Containers, or the cluster's plain default) the pod runs under, for workloads that need
            stronger isolation from the host.
          </p>
        );
      case "image":
        return (
          <p>
            <strong>Image</strong> is the agent itself (opencode, Claude Code, or Codex CLI) -- left blank,
            it uses whatever the Settings panel has configured as the fleet-wide default for this agent type.
            Every pod also gets the agent-runtime image (configured on the Harness page), which starts the pod,
            its terminal and the agent CLI. The <strong>Toolbox</strong> adds tools on top of that: kubectl,
            helm, git, compilers and more, from the <strong>Agent tools image</strong> you pick here (the
            Harness page's catalog marks one as default). Turning it off leaves it out entirely: the agent can
            chat and edit files, but repositories, an SSH key, Docker build, the registry, the Kubernetes
            sandbox and the browser all need the toolbox and are unavailable while it's off. Toggling it on an
            existing instance takes effect on its next restart. <strong>Delivery mode</strong> controls how
            the images reach the pod -- Copy runs init containers that copy them in (works on any cluster),
            while Image volume mounts them directly via Kubernetes' own Image Volume feature (no copy step, but
            only on a cluster whose kubelet actually supports it).
          </p>
        );
      case "storage":
        return (
          <p>
            Every instance gets three PersistentVolumeClaims: <strong>Config</strong> for the agent's own
            settings/session state, <strong>Data</strong> for anything else it persists, and{" "}
            <strong>Workspace</strong> for the actual project files (including anything cloned in via the
            Repository tab). These sizes are set once at creation -- a StatefulSet's volumes can grow later
            with some storage classes, but not shrink, so size generously if you're unsure.{" "}
            <strong>Volume retention</strong> decides what happens to the PVs when the instance is deleted:{" "}
            <strong>Delete</strong> (the default) removes everything permanently, while{" "}
            <strong>Retain</strong> keeps the PVs backing config, data, workspace and code-server-data so they
            survive namespace deletion and can be recovered later with{" "}
            <code>kubectl get pv -l agenthive.io/instance=&lt;name&gt;</code>. Build cache and local registry
            PVs are always deleted. The k8s sandbox's own PVCs follow the sandbox <code>autoDeleteNamespace</code>{" "}
            setting, not this policy. Exposure only applies to persistent instances, not one-time tasks:{" "}
            <strong>Ingress host</strong> is the public hostname this instance's UI is reachable at, protected
            by a thin HTTP Basic-auth layer using <strong>Server password</strong> -- fine as a baseline, but
            put a real authenticating proxy in front if this is reachable outside a network you trust.
          </p>
        );
      case "repo":
        return (
          <p>
            Optionally git-clones one or more repositories into the workspace PVC, once, at the exact moment
            this instance is created -- driven by a Helm pre-install hook Job, so there's no later request
            that could re-run or change it. That's also why this section becomes a read-only summary once
            you're editing an existing instance. Pick saved repositories (Repositories page) and/or type SSH
            URLs, each with its own optional branch/tag. Only SSH URLs (<code>git@host:org/repo.git</code> or{" "}
            <code>ssh://...</code>) are accepted -- HTTPS isn't supported. One SSH deploy-key credential from
            the Secrets tab is used for every repository, so it must have access to all of them. A single repo
            lands directly in <code>/workspace</code> unless you tick the subdirectory option; two or more
            always get one <code>/workspace/&lt;name&gt;</code> folder each.
          </p>
        );
      case "ide":
        return (
          <p>
            Adds code-server -- full VS Code running in the browser -- as a second container in the same pod,
            sharing the exact same workspace volume the agent itself uses, so an edit either side makes shows
            up instantly for the other. It gets its own hostname and its own Basic-auth password, independent
            of the main UI's. Because this adds a new container with its own volume mounts to an
            already-created StatefulSet, Kubernetes won't always allow toggling it on an existing instance --
            if the next save fails after flipping this, it usually means this has to be decided at create time
            instead.
          </p>
        );
      case "browser":
        return (
          <p>
            Adds a real Chromium browser as another container in the same pod. The agent drives it
            programmatically over the Chrome DevTools Protocol at <code>localhost:9222</code> inside the
            pod -- navigating pages, reading console errors, taking screenshots -- which it learns about
            through a skill mounted alongside. Because containers in one pod share their network, the
            browser reaches any dev server the agent just started on <code>localhost</code> directly.
            For persistent instances, a human can also watch or drive it through a separate web-based
            view (its own login, username <code>admin</code>, with the password set here). In task mode
            the browser is CDP-only -- the agent has exclusive programmatic control, and the host field
            is not available. Safe to toggle on an existing instance (its state is ephemeral, no
            storage-layer change), and note the browser runs with Chromium's own sandbox disabled -- the
            standard tradeoff for an unprivileged container.
          </p>
        );
      case "terminal":
        return (
          <p>
            opencode's own UI is a full web app, not a terminal -- this adds an optional, real terminal into
            that same running opencode process, using the identical ttyd+tmux mechanism Claude Code and Codex
            CLI already use as their only UI. It runs alongside the native web UI, not instead of it, reuses
            this instance's own server password for its own Basic-auth, and is safe to turn on or off at any
            time (it's just an extra container port, not a storage-layer change). Only available for opencode
            -- Claude Code and Codex CLI are already a terminal, so this setting doesn't apply to them.
          </p>
        );
      case "build":
        return (
          <p>
            None of these images come with Docker, Podman, or any other way to build containers -- enabling
            this bundles a <strong>buildkitd</strong> daemon in its own namespace (hive-&lt;id&gt;-build),
            reachable only from this agent over mTLS. The agent talks to it via <code>buildctl</code> to
            build and push images.{" "}
            <strong>Deploy container registry</strong> adds a second, unauthenticated registry in this same
            namespace purely as a default push target when nothing else is configured -- it has no public
            endpoint, reachable only from inside the cluster. <strong>Registry credential</strong> is what
            lets a push reach a real registry like ghcr.io or Docker Hub instead (create one from the
            Credentials page first) -- without one attached, buildctl can only push to this instance's own
            in-cluster registry, if deployed; anything else fails with an authentication error. All three
            settings here are independent of each other and safe to change on an existing instance.
          </p>
        );
      case "sandbox":
        return (
          <p>
            Grants this instance's own ServiceAccount <code>admin</code>-level access to a second Kubernetes
            namespace, entirely separate from this instance's own -- for an agent task that needs to deploy
            and test real manifests against the cluster itself, not just build locally against a
            kind/minikube. Access is strictly confined to that one namespace (a RoleBinding, not a
            ClusterRoleBinding), and a ResourceQuota/LimitRange keep it from starving the rest of the cluster.
            The sandbox namespace is assigned automatically (<code>hive-&lt;id&gt;-sandbox</code>).
            <br />
            <br />
            <strong>Kubernetes awareness</strong> below is unrelated -- a purely informational skill (no namespace,
            no RBAC, no deployment of any kind) that just tells the agent its own hosting is a Kubernetes pod,
            not Docker Compose or a VM.
          </p>
        );
      case "llm":
        return (
          <p>
            Points this instance at an LLM gateway (LiteLLM, or any OpenAI-/Anthropic-API-compatible proxy) instead of (or alongside) the agent's own
            default provider -- useful for routing through a self-hosted gateway, a shared team account, or a
            cheaper/local model. Leaving Base URL empty skips this entirely; filling it in is both necessary
            and sufficient to enable it, for every agent type. The API key itself is never typed here --
            attach an env credential from the Secrets tab instead, the same way any other secret reaches the
            container.{" "}
            {form.agentType === "opencode" && (
              <>
                For opencode specifically: this generates the <code>provider.llm</code> block in
                opencode.json for you (merged with anything you write in the opencode.json editor).
                The env credential's key must be named exactly <code>LLM_API_KEY</code> -- the generated
                config always references it as <code>{"{env:LLM_API_KEY}"}</code>, opencode's own syntax
                for pulling a value from the container's environment.
              </>
            )}
            {form.agentType === "claude" && (
              <>
                For Claude Code specifically: this sets <code>ANTHROPIC_BASE_URL</code> (and{" "}
                <code>ANTHROPIC_MODEL</code>, from the first model below) so it talks to this proxy instead of
                the real Anthropic API. The env credential's key must be named exactly{" "}
                <code>ANTHROPIC_API_KEY</code> -- the same variable Claude Code already uses to call the real
                Anthropic API directly, now just pointed at the proxy's own virtual key instead.
              </>
            )}
            {form.agentType === "codex" && (
              <>
                For Codex CLI specifically: this generates the system <code>config.toml</code>'s{" "}
                <code>model_providers.llm</code> block (the first model below becomes its default model). A user's
                model choice overrides that default and persists; <code>llm</code> is reserved for the gateway
                provider. The env credential's key must be named exactly <code>LLM_API_KEY</code> -- same name
                opencode uses, not a separate Codex-specific variable.
              </>
            )}
          </p>
        );
      case "opencodeJson":
        return (
          <p>
            Raw JSON merged into opencode's own config file -- anything opencode supports that isn't already
             covered by the LLM gateway on the Agent step: additional providers, custom agents, system instructions, and so
            on. When editing an existing agent, the editor shows the whole file the agent currently gets. The{" "}
            LLM gateway (Agent step) owns <code>provider.llm</code>'s <code>npm</code>, <code>name</code>,{" "}
            <code>options.baseURL</code>, <code>options.apiKey</code> and which models exist; per-model
            settings (<code>name</code>, <code>limit</code>, ...) and other options you add there are kept.
            A model that isn't in the LLM gateway's model list is removed. A <code>"model"</code> key you
            set here wins over "Make this the default model". opencode only -- Claude
            Code and Codex CLI have no equivalent config file here (Codex's system gateway defaults live
            entirely on the LLM gateway in the Agent step instead).
          </p>
        );
      case "secrets":
        return (
          <p>
            Attaches credentials saved in the reusable library (manage them from the Credentials page) -- an{" "}
            <strong>SSH deploy key</strong> for this instance's own git clone/push over ssh, and any number of{" "}
            <strong>env secret</strong> bundles whose values get merged into the container's environment (a
            later bundle in the list wins on a key collision, e.g. if two bundles both set the same variable
            name). These are references, not copies: rotating a saved credential's value takes effect here
            automatically on the next save, with nothing to re-enter.
          </p>
        );
      case "customSkills":
        return (
          <p>
            Attaches custom skills from the library (manage them from the Harness page, Skills tab) -- each skill
            is a single <strong>SKILL.md</strong> file that gets mounted into the agent's discovery directory,
            teaching it to do something specific. Adding or removing a skill changes the pod's volume mounts, so
            the pod restarts on that update. If a library skill is edited after it's attached, the instance will
            show a "Skills outdated" badge — saving the instance applies the new version.
          </p>
        );
      default:
        return null;
    }
  }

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
    setForm((f) => ({ ...f, name: value }));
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
      : "The essentials. With the defaults below, you can create the agent right after this step; the name is up in the header.",
    repos: editingName
      ? "Cloned when the agent was created. Editing the agent never re-clones."
      : "Git repositories cloned into the agent's workspace once, when it's created. Optional: without one, the workspace starts empty.",
    caps: "What gets deployed next to the agent. Add one from the catalog, configure it here, then add another. Each one is a hex in the preview.",
    skills: <>Instructions the agent can read, one <code className="rounded bg-muted px-1 text-[12px]">SKILL.md</code> each. <b className="font-semibold text-foreground">View</b> shows exactly what the agent will get.</>,
    creds: "Attach saved credentials. Values are write-only: only names and variable names are ever shown.",
    review: editingName
      ? "Everything this agent has. Jump to any part to change it; Save is available from every step."
      : "Everything that will be created. Create runs the name/namespace precheck first and keeps this dialog open if it fails.",
  };
  const stepTitle = activeStep === 5 && editingName ? `Edit ${editingName}` : STEPS[activeStep].label;
  // The footer's status line (mockup: left of the buttons).
  const footerMessage = editingName
    ? blocked
      ? blockingMessage
      : ""
    : blocked
      ? blockingMessage
      : !form.name.trim()
        ? "Give it a name (top) to create; every other step is optional."
        : nameErrors.length
          ? "Fix the name (top) to create."
          : stepStatuses.includes("error")
            ? "Fix the marked steps to create."
            : "Ready: every remaining step is optional.";


  // The Toolbox's settings, shown when its row is configured in the
  // Capabilities step (mockup 17-toolbox-image.png): the chosen image as a
  // card with View/Change, and the delivery mode.
  const currentToolboxImage = harnessToolImages.find((img) => img.name === selectedHarnessImage)
    || (selectedHarnessImage === CUSTOM_HARNESS_IMAGE
      ? { name: `${form.toolsImageRepository}:${form.toolsImageTag}`, repository: form.toolsImageRepository, tag: form.toolsImageTag, description: "Current image (not in catalog)" }
      : null);
  const toolboxDeliveryLabel = (TOOLS_DELIVERY_MODE_OPTIONS.find((o) => o.value === (capabilities.toolbox?.delivery || "copy")) || TOOLS_DELIVERY_MODE_OPTIONS[0]).label;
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
          {harnessToolImages.length === 0 ? "No agent tools images configured -- add one on the Harness page." : "No agent tools image selected."}
          {harnessToolImages.length > 0 && <Button type="button" variant="link" size="sm" onClick={() => setToolboxPickerOpen(true)}>Choose</Button>}
        </p>
      )}
      <div className="mt-3.5 max-w-[340px]">
        <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold">Delivery <HintButton tip="delivery" /></div>
        <select
          aria-label="Toolbox delivery"
          className="w-full rounded-[7px] border border-border bg-background px-2.5 py-1.5 text-[13px]"
          value={capabilities.toolbox?.delivery || "copy"}
          onChange={(e) => setCapabilities((prev) => ({ ...prev, toolbox: { ...(prev.toolbox || {}), delivery: e.target.value } }))}
        >
          {TOOLS_DELIVERY_MODE_OPTIONS.map((o) => <option key={o.value} value={o.value}>{o.value === "copy" ? "Init container copy (default)" : `${o.label}: ${o.description.toLowerCase()}`}</option>)}
        </select>
      </div>
    </div>
  );

  const hivePreviewProps = {
    capabilities,
    catalog,
    customSkills: form.customSkills,
    editing: !!editingName,
    pending: !!editingName && hasChanges,
    capabilitiesBaseline,
    skillsBaseline: instance?.spec?.customSkills || [],
    podSecurity,
    agentName: form.name,
    agentType: form.agentType,
    mode: form.mode,
    credentialsCount:
      (form.sshCredentialId !== NONE ? 1 : 0) +
      form.envCredentialIds.length +
      form.dockerConfigCredentialIds.length,
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* From sm up the dialog is a column: header, tabs, a body that shrinks
          to fit 88vh, and a footer that always stays visible. */}
      <DialogContent size="xl" className="max-w-[1120px] rounded-[14px] p-0 sm:flex sm:flex-col sm:overflow-hidden">
        <form onSubmit={handleSubmit} className="sm:flex sm:min-h-0 sm:flex-1 sm:flex-col">
          <DialogStepper
            activeStep={STEPS[activeStep].stepperId}
            onStepChange={handleStepChange}
            name={form.name}
            onNameChange={handleNameChange}
            onNameBlur={() => setNameTouched(true)}
            editing={!!editingName}
            error={nameError}
            agentType={form.agentType}
            mode={form.mode}
            stepStatus={stepStatuses}
            stepChanged={STEPS.map((_, i) => stepChanged(i))}
            visitedSteps={[...visitedSteps]}
          >
            <DialogBody className="flex flex-col px-0 pb-0 sm:min-h-0 sm:flex-1">
              <div className="flex min-h-0 flex-col sm:h-[600px] sm:shrink lg:flex-row">
                {/* Narrow: the preview is a strip above the form (mockup 13). */}
                <div className="shrink-0 border-b border-border bg-[hsl(240_4%_6.5%)] px-4 py-2.5 lg:hidden">
                  <HivePreview {...hivePreviewProps} compact />
                </div>
                <div className="min-w-0 flex-1 overflow-y-auto px-4 pb-6 pt-5 sm:px-6">
                  <h3 className="mb-1 text-[15px] font-semibold text-foreground">{stepTitle}</h3>
                  <p className="mb-4 text-[13px] text-muted-foreground">{stepIntros[STEPS[activeStep].id]}</p>
                {activeStep === 5 && (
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
                        This agent refers to {missingRefs.length === 1 ? "an item that isn't" : "items that aren't"} in your lists: {missingRefs.join(", ")}. A deleted item makes saving fail until you detach it in the step named (or recreate it); a credential that's only no longer shared with you stays attached. The running agent isn't affected.
                      </Callout>
                    )}
                    {instance?.updateAvailable && (
                      <Callout tone="info">
                        <b className="font-semibold">Update available: {describeUpdate(instance.updateAvailable) || instance.updateAvailable.reasons.join(", ")}.</b>{" "}
                        Saving also applies pending updates ({instance.updateAvailable.reasons.join(", ")}). The agent will show Restart pending afterwards.
                      </Callout>
                    )}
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
                            `${form.storageConfigSize || "1Gi"} / ${form.storageDataSize || "5Gi"} / ${form.storageWorkspaceSize || "20Gi"}`,
                            (form.volumeRetentionPolicy || "delete") === "retain" ? "keep volumes on remove" : "delete on remove",
                            form.runtimeClassName !== NONE ? `runtime ${form.runtimeClassName}` : "cluster runtime",
                          ].filter(Boolean).join(", "),
                          step: 0,
                          advanced: true,
                        },
                        { label: "Capabilities", chips: Object.keys(capabilities).map((id) => catalog.find((c) => c.id === id)?.displayName || id), step: 2 },
                        {
                          label: "Skills",
                          chips: [...form.customSkills, ...builtInSkills(capabilities, catalog).map((skill) => `${skill.name} (with ${skill.capability})`)],
                          step: 3,
                        },
                        {
                          label: "Credentials",
                          value: <>{form.sshCredentialName !== NONE ? <>SSH: <b className="font-semibold text-foreground">{form.sshCredentialName}</b></> : "no SSH key"}{form.envCredentialNames.length > 0 && <> · env: <b className="font-semibold text-foreground">{form.envCredentialNames.join(", ")}</b></>}</>,
                          step: 4,
                        },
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
                            runtimeClassName: instance.spec.runtimeClassName || NONE,
                            llmBaseUrl: instance.spec.llmBaseUrl || "",
                            llmModels: (instance.spec.llmModels || []).join("\n"),
                            serverPassword: "",
                          },
                          capabilities: capabilitiesBaseline,
                          skills: { customSkills: instance.spec.customSkills || [] },
                          credentials: {
                            sshCredentialId: instance.spec.sshCredentialId || instance.spec.sshCredentialName || NONE,
                            envCredentialIds: instance.spec.envCredentialIds || instance.spec.envCredentialNames || [],
                          },
                        },
                        current: {
                          agent: {
                            runtimeClassName: form.runtimeClassName,
                            llmBaseUrl: form.llmBaseUrl,
                            llmModels: form.llmModels,
                            serverPassword: form.serverPassword,
                          },
                          capabilities: capabilities,
                          skills: { customSkills: form.customSkills },
                          credentials: {
                            sshCredentialId: form.sshCredentialId,
                            envCredentialIds: form.envCredentialIds,
                          },
                        },
                        labels: {
                          agent: { runtimeClassName: "Runtime class", llmBaseUrl: "LLM endpoint", llmModels: "Models", serverPassword: "Server password" },
                          skills: { customSkills: "Custom skills" },
                          credentials: { sshCredentialId: "SSH key", envCredentialIds: "Env secrets" },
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
                      <FieldLabel tip="agent" locked={!!editingName}>Agent</FieldLabel>
                      <ChoiceTiles options={AGENT_TILES} value={form.agentType} onChange={handleAgentTypeChange} disabled={!!editingName} />
                    </div>

                    <div className="mb-4">
                      <FieldLabel tip="mode" locked={!!editingName}>Mode</FieldLabel>
                      <ChoiceTiles
                        className="max-w-[348px]"
                        options={MODE_TILES}
                        value={form.mode}
                        onChange={(v) => setForm((f) => ({ ...f, mode: v, restoreConfigFrom: NONE }))}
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
                    {!editingName && form.mode === "persistent" && CONFIG_SAVEABLE_AGENT_TYPES.has(form.agentType) && (
                      <div className="mb-4 max-w-[348px]">
                        <FieldLabel tip="restore" optional>Start from a saved config</FieldLabel>
                        <select
                          aria-label="Start from a saved config"
                          className={NATIVE_SELECT}
                          value={form.restoreConfigFrom}
                          onChange={(e) => setForm((f) => ({ ...f, restoreConfigFrom: e.target.value }))}
                        >
                          <option value={NONE}>— start empty —</option>
                          {savedConfigs
                            .filter((c) => c.agentType === form.agentType)
                            .map((c) => (
                              <option key={c.id || c.name} value={c.id}>{c.name} (from {c.sourceInstance})</option>
                            ))}
                        </select>
                      </div>
                    )}

                    {form.mode === "task" && (
                      <Field
                        label={<span className="flex items-center gap-1">Task instructions <HintButton tip="task" /></span>}
                        hint={
                          editingName
                            ? "Set at creation -- not editable."
                            : "Handed to the agent's own non-interactive CLI form once, right when this instance is created -- there's no later request that could change it."
                        }
                      >
                        <Textarea
                          required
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
                    <div className="max-w-[348px]">
                      <FieldLabel tip="llm" optional>LLM gateway</FieldLabel>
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
                        <>No gateway: the agent signs in to its provider itself: <b className="text-foreground">/login</b> in its terminal, or a provider API key added as an env secret in Credentials. You can add a gateway later by editing the agent.</>
                      ) : (
                        <>
                          {llmChoice !== CUSTOM_ENDPOINT && <>Models: <b className="text-foreground">{form.llmModels.split("\n").filter(Boolean).join(", ") || "none listed"}</b>. </>}
                          The gateway&apos;s key goes in an env secret named <code className="rounded bg-muted px-1">LLM_API_KEY</code> (Credentials step).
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
                          ? "(one per line -- must match the model names your gateway exposes exactly)"
                          : "(one per line -- Claude Code and Codex CLI only use the first; the rest are ignored)"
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
                    {showOpencodeOnly &&
                      (!editingName ? (
                        <label className="flex items-center gap-2 text-sm my-2">
                          <Checkbox
                            checked={form.llmSetDefault}
                            onCheckedChange={(v) => setForm((f) => ({ ...f, llmSetDefault: v === true }))}
                          />
                          Make this the default model (create-time only -- can't be changed after)
                        </label>
                      ) : form.llmSetDefault ? (
                        <p className="text-xs text-muted-foreground mt-1">
                          Set as opencode's default model at creation -- not editable here. To change it, edit the "model"
                          key in the opencode.json section; a "model" set there always wins.
                        </p>
                      ) : null)}
                      </div>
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
                      hint="Optional -- runs this instance's pod(s) under an alternative container runtime (e.g. gVisor or Kata Containers) for stronger workload isolation, if the cluster has one configured. Safe to change on an existing instance; it just rolls the pod."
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
                          No RuntimeClasses found on this cluster -- only the default is available.
                        </p>
                      )}
                    </Field>
                  </div>
                )}

                {showAdvanced && sectionShown("image") && <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Agent tools image</h4>}
                {showAdvanced && sectionShown("image") && (
                  <>
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Image</p>
                    <Hint>Auto-filled from the selected agent's default (Settings panel) -- override only to pin a specific repository/tag.</Hint>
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

                  </>
                )}

                {showAdvanced && sectionShown("storage") && <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Storage &amp; exposure</h4>}
                {showAdvanced && sectionShown("storage") && (
                  <>
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Storage</p>
                    <Field label={<span className="flex items-center gap-1">Config PVC size <HintButton tip="storage" /></span>}>
                      <Input
                        placeholder="1Gi"
                        value={form.storageConfigSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageConfigSize: e.target.value }))}
                      />
                    </Field>
                    <Field label="Data PVC size">
                      <Input
                        placeholder="5Gi"
                        value={form.storageDataSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageDataSize: e.target.value }))}
                      />
                    </Field>
                    <Field label="Workspace PVC size">
                      <Input
                        placeholder="20Gi"
                        value={form.storageWorkspaceSize}
                        onChange={(e) => setForm((f) => ({ ...f, storageWorkspaceSize: e.target.value }))}
                      />
                    </Field>
                    <Field
                      label={<span className="flex items-center gap-1">Volume retention <HintButton tip="retention" /></span>}
                      hint="On instance delete: Delete removes all data permanently. Retain keeps the PVs (config, data, workspace, code-server-data) so they can be recovered later via kubectl. The k8s sandbox's own PVCs follow autoDeleteNamespace, not this policy."
                    >
                      <Select
                        value={form.volumeRetentionPolicy || "delete"}
                        onValueChange={(v) => setForm((f) => ({ ...f, volumeRetentionPolicy: v }))}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="delete">Delete — remove all data</SelectItem>
                          <SelectItem value="retain">Retain — keep PVs for recovery</SelectItem>
                        </SelectContent>
                      </Select>
                    </Field>

                    {showPersistentOnly && (
                      <>
                        <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Exposure</p>
                        {allowHostnames ? (
                          <HostField
                            label="Ingress host"
                            suffix={form.agentType === "opencode" ? "ui" : "tty"}
                            {...hostFieldProps("ingressHost", "ingress")}
                          />
                        ) : (
                          <Field label="Ingress host" hint="Set by an admin; the default hostname is used.">
                            <Input disabled value={form.ingressHost || "(auto-assigned)"} />
                          </Field>
                        )}
                        {form.agentType === "opencode" && !willExposeHost("ingressHost", "ingress") && (
                          <p className="text-xs text-muted-foreground -mt-2 mb-2">
                            The opencode web UI has no embedded tab. Without an external URL, use the Terminal tab.
                          </p>
                        )}
                        {willExposeServer && (
                          <Field label="Server password" hint="(leave empty to auto-generate; basic-auth only, put a real authenticating proxy in front)">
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
                      <p className="text-muted-foreground mb-2">Cloned at creation -- not editable.</p>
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
                  <CapabilitiesStep
                    catalog={catalog}
                    selected={capabilities}
                    onChange={setCapabilities}
                    agentType={form.agentType}
                    mode={form.mode}
                    isAdmin={isAdmin}
                    toolboxEnabled={!toolboxOff}
                    credentials={creds}
                    buildkitIsolation={buildkitIsolationSetting}
                    renderConfig={(id) => (id === "toolbox" ? toolboxConfig : null)}
                    configSummary={(id) => (id === "toolbox" ? toolboxSummary : "")}
                  />
                )}


                {showAdvanced && sectionShown("opencodeJson") && <h4 className="mb-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground">opencode.json</h4>}
                {showAdvanced && sectionShown("opencodeJson") && (
                  <>
                    <Hint>
                      {editingName ? (
                        <>
                          The agent's current <code>~/.config/opencode/opencode.json</code>. It's read-only inside
                          the pod, so edit it here. Saving doesn't restart the agent: it's marked{" "}
                          <span className="font-medium">Restart pending</span> and picks the change up when you
                          restart it.
                        </>
                      ) : (
                        <>
                          Becomes the agent's <code>~/.config/opencode/opencode.json</code> (read-only inside the
                          pod -- edit it here later).
                        </>
                      )}
                    </Hint>
                    <OpencodeJsonEditor
                      value={form.opencodeConfigJson}
                      original={originalOpencodeJson}
                      onChange={(v) => setForm((f) => ({ ...f, opencodeConfigJson: v }))}
                      managedKeys={opencodeManagedKeys}
                      regenerated={opencodeRegenerated}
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
                        {missingSsh && (
                          <SelectItem value={form.sshCredentialId}>{form.sshCredentialName} (not in your credentials)</SelectItem>
                        )}
                        {sshCreds.map((c) => (
                          <SelectItem key={c.id} value={c.id}>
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
                        SSH credential "{form.sshCredentialName}" isn't in your credentials -- it was deleted, or is no longer shared with you. It stays attached if it still exists; pick another one or "none" to detach it.
                      </p>
                    )}

                    <div className="mb-2.5 mt-6 flex items-center gap-2.5">
                      <b className="text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">Environment secrets · {form.envCredentialIds.length}</b>
                      <HintButton tip="env" />
                      <Button type="button" variant="secondary" size="sm" className="ml-auto" onClick={() => setEnvPickerOpen(true)}>
                        <Plus className="mr-1 h-3.5 w-3.5" /> Add env secret
                      </Button>
                    </div>
                    {missingEnv.length > 0 && (
                      <div className="rounded-md border border-border p-2 space-y-1.5">
                        {missingEnv.map((id) => (
                          <MissingRefRow credential key={id} name={form.envCredentialNames[form.envCredentialIds.indexOf(id)] || id} onDetach={() => setForm((f) => {
                            const index = f.envCredentialIds.indexOf(id);
                            return { ...f, envCredentialIds: f.envCredentialIds.filter((x) => x !== id), envCredentialNames: f.envCredentialNames.filter((_, i) => i !== index) };
                          })} />
                        ))}
                      </div>
                    )}
                    {form.envCredentialIds.length === 0 && missingEnv.length === 0 ? (
                      <p className="rounded-[10px] border border-dashed border-border px-4 py-5 text-center text-[13px] text-muted-foreground">
                        No environment secrets. <b className="font-semibold text-foreground">Add env secret</b> attaches a saved bundle; only variable names are shown, never values.
                      </p>
                    ) : (
                      <div className="space-y-2">
                        {form.envCredentialIds.map((id) => {
                          const cred = envCreds.find((c) => c.id === id);
                          const name = form.envCredentialNames[form.envCredentialIds.indexOf(id)] || id;
                          return (
                            <div key={id} className="flex items-center gap-2.5 rounded-[10px] border border-border bg-background px-2.5 py-2">
                              <span
                                className="flex h-[39px] w-[34px] shrink-0 items-center justify-center bg-muted text-[9px] font-extrabold text-muted-foreground"
                                style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}
                              >
                                ENV
                              </span>
                              <div className="min-w-0 flex-1">
                                <div className="flex items-center gap-1.5">
                                  <span className="text-[13px] font-semibold">{name}</span>
                                  {cred?.shared && <Pill>shared · {cred.owner}</Pill>}
                                </div>
                                <div className="mt-0.5 flex flex-wrap gap-1">
                                  {(cred?.envKeys || []).map((k) => <code key={k} className="rounded bg-muted px-1.5 py-px text-[11px] text-muted-foreground">{k}</code>)}
                                </div>
                              </div>
                              <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => toggleEnvCred({ id, name }, false)}>Remove</Button>
                            </div>
                          );
                        })}
                      </div>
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
                    >
                      {missingSkills.length > 0 && (
                        <div className="mb-2 space-y-1.5 rounded-[10px] border border-red-500/55 p-2">
                          {missingSkills.map((n) => (
                            <MissingRefRow
                              key={n}
                              name={n}
                              onDetach={() => setForm((f) => ({ ...f, customSkills: f.customSkills.filter((x) => x !== n) }))}
                            />
                          ))}
                        </div>
                      )}
                    </SkillsStep>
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
            {error ? (
              <span role="alert" className="flex basis-full items-start gap-1 text-xs text-red-400 sm:mr-auto sm:basis-auto"><X className="mt-px h-3 w-3 shrink-0" /> {error}. The dialog stays open; nothing was {editingName ? "saved" : "created"}.</span>
            ) : footerMessage ? (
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
                  footerMessage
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
            <Button type="submit" disabled={submitting || !!opencodeJsonError || blocked || (editingName && !hasChanges)} title={blocked ? blockingMessage : editingName && !hasChanges ? "No changes to save" : undefined} className="ml-auto h-9 px-3 text-[13px] sm:ml-0 sm:h-10 sm:px-4 sm:text-sm">
              {submitting
                ? editingName
                  ? applying
                    ? "Applying…"
                    : "Saving…"
                  : "Checking…"
                : hostWarnings.length > 0
                  ? editingName
                    ? "Save anyway"
                    : "Create anyway"
                  : editingName
                    ? "Save"
                    : "Create"}
            </Button>
           </DialogFooter>
          </DialogStepper>
        </form>
      </DialogContent>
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
