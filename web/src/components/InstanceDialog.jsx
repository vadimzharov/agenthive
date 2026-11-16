import React, { useEffect, useMemo, useState } from "react";
import { HelpCircle } from "lucide-react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Field, Hint } from "./ui/label";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { TileSelect } from "./ui/tile-select";
import { api } from "../lib/api";
import { RepoPicker } from "./RepoPicker";
import { OpencodeJsonEditor, validateOpencodeJson } from "./OpencodeJsonEditor";
import { AGENT_TYPE_INFO, AGENT_TYPE_ICON } from "../lib/agentTypes";
import { cn } from "../lib/utils";

const NONE = "__none__";
// Sentinel for the LiteLLM endpoint picker's "type it myself" choice --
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

const AGENT_TYPE_OPTIONS = [
  { value: "opencode", label: "opencode", icon: AGENT_TYPE_ICON.opencode },
  { value: "claude", label: "Claude Code", icon: AGENT_TYPE_ICON.claude },
  { value: "codex", label: "Codex CLI", icon: AGENT_TYPE_ICON.codex },
];

const MODE_OPTIONS = [
  { value: "persistent", label: "Persistent", description: "Always-on web UI" },
  { value: "task", label: "One-time task", description: "Runs once, then exits" },
];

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
  toolsDeliveryMode: "copy",
  storageConfigSize: "",
  storageDataSize: "",
  storageWorkspaceSize: "",
  // [{ key, url, ref, savedId? }] -- see RepoPicker.jsx (issue #22).
  repos: [],
  cloneIntoSubdir: false,
  ingressHost: "",
  serverPassword: "",
  codeServerEnabled: false,
  codeServerHost: "",
  codeServerPassword: "",
  browserEnabled: false,
  browserHost: "",
  browserPassword: "",
  opencodeTerminalEnabled: false,
  opencodeTerminalHost: "",
  buildkitEnabled: false,
  registryEnabled: false,
  k8sSandboxEnabled: false,
  k8sSandboxNamespace: "",
  k8sAwarenessEnabled: false,
  litellmBaseUrl: "",
  litellmModels: "",
  litellmSetDefault: false,
  opencodeConfigJson: "",
  sshCredentialName: NONE,
  envCredentialNames: [],
  dockerConfigCredentialNames: [],
  customSkills: [],
};

export function InstanceDialog({ open, onOpenChange, instance, onSaved, onCreate }) {
  const editingName = instance ? instance.spec.name : null;
  const [form, setForm] = useState(EMPTY_FORM);
  const [creds, setCreds] = useState([]);
  const [litellmEndpoints, setLitellmEndpoints] = useState([]);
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
  // Which saved endpoint (if any) last auto-filled litellmBaseUrl/
  // litellmModels -- purely a UI convenience, never sent to the API:
  // those two form fields remain the actual source of truth, editable
  // afterward same as the Image fields' own auto-fill. Resets to
  // CUSTOM_ENDPOINT (not tracked against any particular saved endpoint)
  // whenever the dialog opens, even when editing an instance that was
  // originally created from one -- there's no stored link back to which
  // endpoint supplied those values, by design (see LiteLLMEndpoint's doc
  // comment in agent_settings.go).
  const [selectedEndpoint, setSelectedEndpoint] = useState(CUSTOM_ENDPOINT);
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  // Captured once per dialog-open, from what the server already has --
  // not part of `form` itself, since it's never sent back. Once a
  // sandbox is enabled, its namespace is create-only (see the
  // k8sSandboxNamespace Field below): this is what that Field's
  // `disabled` check reads, so re-checking the box in the same editing
  // session doesn't quietly make the namespace editable again.
  const [originalK8sSandboxEnabled, setOriginalK8sSandboxEnabled] = useState(false);
  // The opencode.json the editor was prefilled with -- the instance's
  // effective, rendered file (issue #65), not just spec.opencodeConfigJson,
  // which is empty whenever the whole file came from the LLM provider
  // section. Update sends opencodeConfigJson only when the editor differs
  // from this, so an untouched editor never rewrites the stored config.
  const [originalOpencodeJson, setOriginalOpencodeJson] = useState("");
  // Fleet-wide suggestion domain (Settings panel) -- see
  // SettingsPage.jsx's DomainTile. "Touched" tracks whether the admin has
  // typed into that specific host field directly, so the name-driven
  // auto-fill below (ingressHost: <name>-ui.<domain> for opencode's web
  // UI / <name>-tui.<domain> for Claude's terminal; opencodeTerminalHost:
  // <name>-tui.<domain>) only ever proposes a value, never fights a
  // manual edit -- same "suggest once, defer to the user after" contract
  // autoFillImage already has for the Image fields, just driven by a
  // continuously-typed field (name) instead of a one-shot selection
  // (agent type), hence needing this extra bit instead of reusing that
  // same unconditional-overwrite shape.
  const [domain, setDomain] = useState("");
  const [ingressHostTouched, setIngressHostTouched] = useState(false);
  const [terminalHostTouched, setTerminalHostTouched] = useState(false);
  const [browserHostTouched, setBrowserHostTouched] = useState(false);
  const [k8sSandboxNamespaceTouched, setK8sSandboxNamespaceTouched] = useState(false);
  // Which section of the left nav rail is showing in the content pane --
  // replaces the old single long scrolling form. Always starts on
  // "basics" when the dialog opens (see the reset effect below), same
  // "fixed default, never stale" reasoning CollapsibleFieldset's own doc
  // comment gives for always starting closed.
  const [activeSection, setActiveSection] = useState("basics");
  // The right-side help drawer -- on by default (per the product decision
  // behind adding it at all: an admin new to this form shouldn't have to
  // discover an affordance just to get the explanation), but a plain
  // per-open UI toggle, not persisted -- same "fixed default, never
  // stale" reasoning as activeSection above.
  const [helpOpen, setHelpOpen] = useState(true);

  const sshCreds = useMemo(() => creds.filter((c) => c.kind === "ssh"), [creds]);
  const envCreds = useMemo(() => creds.filter((c) => c.kind === "env"), [creds]);
  const registryCreds = useMemo(() => creds.filter((c) => c.kind === "registry"), [creds]);

  useEffect(() => {
    if (!open) return;
    setError("");
    setSelectedEndpoint(CUSTOM_ENDPOINT);
    setIngressHostTouched(false);
    setTerminalHostTouched(false);
    setBrowserHostTouched(false);
    setK8sSandboxNamespaceTouched(false);
    setActiveSection("basics");
    setHelpOpen(true);
    api.listCredentials().then(setCreds).catch((err) => setError(`Failed to load saved credentials: ${err.message}`));
    api.listRuntimeClasses().then(setRuntimeClasses).catch(() => setRuntimeClasses([]));
    api.listSavedConfigs().then(setSavedConfigs).catch(() => setSavedConfigs([]));
    api.listRepositories().then((r) => setSavedRepos(r || [])).catch(() => setSavedRepos([]));
    api.listCustomSkills().then(setCustomSkills).catch(() => setCustomSkills([]));
    api
      .getLiteLLMEndpoints()
      .then(setLitellmEndpoints)
      .catch((err) => setError(`Failed to load saved LiteLLM endpoints: ${err.message}`));
    api
      .getDomainSettings()
      .then((s) => setDomain(s.domain || ""))
      .catch(() => setDomain(""));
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
        toolsDeliveryMode: s.toolsDeliveryMode || "copy",
        storageConfigSize: s.storageConfigSize || "",
        storageDataSize: s.storageDataSize || "",
        storageWorkspaceSize: s.storageWorkspaceSize || "",
        ingressHost: s.ingressHost || "",
        opencodeConfigJson: instance.opencodeConfigEffective || s.opencodeConfigJson || "",
        litellmBaseUrl: s.litellmBaseUrl || "",
        litellmModels: (s.litellmModels || []).join("\n"),
        litellmSetDefault: s.litellmSetDefault === true,
        codeServerEnabled: s.codeServerEnabled === true,
        codeServerHost: s.codeServerHost || "",
        browserEnabled: s.browserEnabled === true,
        browserHost: s.browserHost || "",
        opencodeTerminalEnabled: s.opencodeTerminalEnabled === true,
        opencodeTerminalHost: s.opencodeTerminalHost || "",
        buildkitEnabled: s.buildkitEnabled === true,
        registryEnabled: s.registryEnabled === true,
        k8sSandboxEnabled: s.k8sSandboxEnabled === true,
        k8sSandboxNamespace: s.k8sSandboxNamespace || "",
        k8sAwarenessEnabled: s.k8sAwarenessEnabled === true,
        sshCredentialName: s.sshCredentialName || NONE,
        envCredentialNames: s.envCredentialNames || [],
        dockerConfigCredentialNames: s.dockerConfigCredentialNames || [],
        customSkills: s.customSkills || [],
      });
      setOriginalK8sSandboxEnabled(s.k8sSandboxEnabled === true);
      setOriginalOpencodeJson(instance.opencodeConfigEffective || s.opencodeConfigJson || "");
    } else {
      setForm(EMPTY_FORM);
      setOriginalK8sSandboxEnabled(false);
      setOriginalOpencodeJson("");
      autoFillImage("opencode");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, instance]);

  // Suggests ingressHost/opencodeTerminalHost from <name> + the Settings
  // panel's default domain, for a brand-new instance only (never touches
  // an existing one's saved values -- same boundary codeServerHost etc.
  // already respect by simply not having an equivalent auto-fill at
  // all). The suffix on ingressHost depends on what that one host
  // actually exposes: opencode's own web UI ("-ui") vs. a ttyd terminal,
  // which is the ONLY UI either Claude or Codex has ("-tui") --
  // opencodeTerminalHost is always "-tui" since it's only ever a
  // terminal, for opencode's separate optional one.
  useEffect(() => {
    if (editingName || !open) return;
    if (!domain || !form.name) return;
    setForm((f) => {
      const next = { ...f };
      if (!ingressHostTouched) {
        next.ingressHost = `${f.name}-${f.agentType === "opencode" ? "ui" : "tui"}.${domain}`;
      }
      if (!terminalHostTouched) {
        next.opencodeTerminalHost = `${f.name}-tui.${domain}`;
      }
      if (!browserHostTouched) {
        next.browserHost = `${f.name}-browser.${domain}`;
      }
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingName, domain, form.name, form.agentType, ingressHostTouched, terminalHostTouched, browserHostTouched]);

  // Same "suggest once, defer to the user after" contract as ingressHost/
  // opencodeTerminalHost above, but unconditional on the Settings panel's
  // domain (a sandbox namespace is just a Kubernetes namespace name, not a
  // hostname) -- so it fills in as soon as a brand-new instance has a name,
  // whether or not a default domain is configured.
  useEffect(() => {
    if (editingName || !open) return;
    if (!form.name || k8sSandboxNamespaceTouched) return;
    setForm((f) => ({ ...f, k8sSandboxNamespace: `${f.name}-k8s-sandbox` }));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingName, form.name, k8sSandboxNamespaceTouched]);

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
    setForm((f) => ({ ...f, agentType: value, restoreConfigFrom: NONE }));
    if (!editingName) autoFillImage(value);
  }

  function handleEndpointSelect(value) {
    setSelectedEndpoint(value);
    if (value === CUSTOM_ENDPOINT) return;
    const match = litellmEndpoints.find((e) => e.name === value);
    if (!match) return;
    setForm((f) => ({
      ...f,
      litellmBaseUrl: match.baseUrl,
      litellmModels: (match.models || []).join("\n"),
    }));
  }

  function handleHarnessImageSelect(value) {
    setSelectedHarnessImage(value);
    if (value === CUSTOM_HARNESS_IMAGE) return;
    const match = harnessToolImages.find((img) => img.name === value);
    if (!match) return;
    setForm((f) => ({ ...f, toolsImageRepository: match.repository, toolsImageTag: match.tag }));
  }

  function toggleEnvCred(name, checked) {
    setForm((f) => ({
      ...f,
      envCredentialNames: checked
        ? [...f.envCredentialNames, name]
        : f.envCredentialNames.filter((n) => n !== name),
    }));
  }

  function toggleDockerConfigCred(name, checked) {
    setForm((f) => ({
      ...f,
      dockerConfigCredentialNames: checked
        ? [...f.dockerConfigCredentialNames, name]
        : f.dockerConfigCredentialNames.filter((n) => n !== name),
    }));
  }

  async function handleSubmit(ev) {
    ev.preventDefault();
    setError("");

    if (opencodeJsonError) {
      setActiveSection("opencodeJson");
      setError("opencode.json is not valid JSON -- fix it before saving.");
      return;
    }

    const payload = {
      runtimeClassName: form.runtimeClassName === NONE ? "" : form.runtimeClassName,
      imageRepository: form.imageRepository,
      imageTag: form.imageTag,
      toolsImageRepository: form.toolsImageRepository,
      toolsImageTag: form.toolsImageTag,
      toolsDeliveryMode: form.toolsDeliveryMode,
      storageConfigSize: form.storageConfigSize,
      storageDataSize: form.storageDataSize,
      storageWorkspaceSize: form.storageWorkspaceSize,
      ingressHost: form.ingressHost,
      serverPassword: form.serverPassword,
      opencodeConfigJson: form.opencodeConfigJson,
      litellmBaseUrl: form.litellmBaseUrl,
      litellmModels: form.litellmModels.split("\n").map((l) => l.trim()).filter(Boolean),
      codeServerEnabled: form.codeServerEnabled,
      codeServerHost: form.codeServerHost,
      codeServerPassword: form.codeServerPassword,
      browserEnabled: form.browserEnabled,
      browserHost: form.browserHost,
      browserPassword: form.browserPassword,
      opencodeTerminalEnabled: form.opencodeTerminalEnabled,
      opencodeTerminalHost: form.opencodeTerminalHost,
      buildkitEnabled: form.buildkitEnabled,
      registryEnabled: form.registryEnabled,
      k8sSandboxEnabled: form.k8sSandboxEnabled,
      k8sSandboxNamespace: form.k8sSandboxNamespace,
      k8sAwarenessEnabled: form.k8sAwarenessEnabled,
      sshCredentialName: form.sshCredentialName === NONE ? "" : form.sshCredentialName,
      envCredentialNames: form.envCredentialNames,
      dockerConfigCredentialNames: form.dockerConfigCredentialNames,
      customSkills: form.customSkills,
    };

    if (editingName) {
      // Only when changed: nil on the backend means "leave as-is", while
      // an explicit "" clears the custom config.
      payload.opencodeConfigJson =
        form.opencodeConfigJson !== originalOpencodeJson ? form.opencodeConfigJson : undefined;
      // Update stays blocking: it's editing a row already visible in the
      // list, in place -- there's no "appears in the list" moment to
      // decouple from, unlike Create below, and the admin is often
      // waiting specifically to see whether the save took (e.g. a
      // password rotation).
      setSubmitting(true);
      try {
        const updated = await api.updateInstance(editingName, payload);
        onSaved(updated);
      } catch (err) {
        setError(err.message);
      } finally {
        setSubmitting(false);
      }
      return;
    }

    payload.name = form.name;
    payload.agentType = form.agentType;
    payload.restoreConfigFrom = form.restoreConfigFrom === NONE ? "" : form.restoreConfigFrom;
    payload.repos = form.repos.map((r) => ({ url: r.url.trim(), ref: (r.ref || "").trim() }));
    payload.cloneIntoSubdir = form.repos.length === 1 && form.cloneIntoSubdir;
    payload.litellmSetDefault = form.litellmSetDefault;
    payload.mode = form.mode;
    if (form.mode === "task") {
      payload.taskInstructions = form.taskInstructions;
      // None of these mean anything for a one-shot task -- the backend
      // rejects the combination outright, so don't even offer it.
      payload.ingressHost = "";
      payload.codeServerEnabled = false;
      payload.browserEnabled = false;
      payload.opencodeTerminalEnabled = false;
    }
    // The real Create (namespace + quota + network policies + secrets +
    // Helm install) genuinely takes ~10-15s against this cluster, and
    // sitting on a blocked "Creating…" button/dialog for that whole
    // stretch felt stuck, not busy (confirmed by the user reporting
    // exactly that) -- so it still hands off to the parent and runs in
    // the background rather than being awaited here directly. But closing
    // this dialog *before even knowing the name is available* threw away
    // everything the admin had just typed on an error that was knowable
    // in milliseconds (a name already taken, or a sandbox namespace an
    // earlier failed Create left behind -- also reported firsthand).
    // CheckCreateAvailable is Create's own first checks with none of its
    // mutations, so this await is fast and side-effect-free: on failure,
    // the dialog stays open with the error shown and the form untouched;
    // only on success does it hand off and close, exactly as before.
    setSubmitting(true);
    try {
      await api.checkCreateInstance(payload);
    } catch (err) {
      setError(err.message);
      setSubmitting(false);
      return;
    }
    setSubmitting(false);
    onCreate(payload);
  }

  const showOpencodeOnly = form.agentType === "opencode";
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

  // Left-nav sections -- each maps 1:1 to what used to be a top-level
  // Field/Fieldset/CollapsibleFieldset in the old single scrolling form.
  // "visible" mirrors exactly the conditions those elements used to be
  // shown/hidden under; a hidden section simply doesn't appear in the nav.
  const opencodeJsonError =
    form.agentType === "opencode" ? validateOpencodeJson(form.opencodeConfigJson) : null;
  const opencodeManagedKeys = [];
  if (form.litellmBaseUrl.trim()) {
    opencodeManagedKeys.push({ key: "provider.litellm", note: "regenerated on every save" });
    if (form.litellmSetDefault) {
      opencodeManagedKeys.push({ key: "model", note: "filled in only when you don't set it" });
    }
  }

  const sectionDefs = [
    { id: "basics", label: "Basics", visible: true },
    { id: "image", label: "Image & tools", visible: true },
    { id: "storage", label: "Storage & exposure", visible: true },
    { id: "repo", label: "Repository", visible: !editingName || cloneTargets.length > 0 },
    { id: "ide", label: "code-server IDE", visible: showPersistentOnly },
    { id: "browser", label: "Browser (Chromium)", visible: showPersistentOnly },
    { id: "terminal", label: "Terminal (ttyd)", visible: showOpencodeOnly && showPersistentOnly },
    { id: "build", label: "Docker build", visible: true },
    { id: "sandbox", label: "Kubernetes sandbox", visible: true },
    { id: "llm", label: "LLM provider", visible: true },
    { id: "opencodeJson", label: "opencode.json", visible: showOpencodeOnly },
    { id: "secrets", label: "Secrets", visible: true },
    { id: "customSkills", label: "Custom skills", visible: !(editingName && form.mode === "task") },
  ];
  const visibleSections = sectionDefs.filter((s) => s.visible);

  // A section can disappear out from under the active selection (e.g.
  // switching agent type away from opencode while "Terminal" is open) --
  // fall back to Basics rather than rendering an empty pane.
  useEffect(() => {
    if (!visibleSections.some((s) => s.id === activeSection)) {
      setActiveSection("basics");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeSection, form.agentType, form.mode, editingName, cloneTargets.length]);

  // The right-side help drawer's content -- one case per nav section,
  // answering "what is this tab for" in more depth than the terse
  // parenthetical `hint` prop most individual Fields carry. Kept as one
  // switch here rather than inline in each section's own fields block
  // (where this lived before splitting it into a separate drawer) so the
  // fields and their explanation can scroll/resize independently.
  function renderHelp() {
    switch (activeSection) {
      case "basics":
        return (
          <p>
            Every instance needs a unique name -- it becomes both the Kubernetes namespace AgentHive creates
            for it and the Helm release name, so it has to be a valid DNS label and can't collide with
            anything already on the cluster. Agent and Mode are both locked in at creation: Agent picks which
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
            Two separate images make up this pod. <strong>Image</strong> is the agent itself (opencode,
            Claude Code, or Codex CLI) -- left blank, it uses whatever the Settings panel has configured as
            the fleet-wide default for this agent type. <strong>Agent tools image</strong> is a shared toolbox
            (kubectl, helm, git, the Claude/Codex CLIs, and more) every instance needs regardless of agent
            type, picked from the catalog maintained on the Harness page (one entry there is marked
            default); <strong>Delivery mode</strong> controls how it actually reaches the pod -- Copy runs an
            init container that copies the image's filesystem in (works on any cluster), while Image volume
            mounts the image directly via Kubernetes' own Image Volume feature (no copy step, but only on a
            cluster whose kubelet actually supports it).
          </p>
        );
      case "storage":
        return (
          <p>
            Every instance gets three PersistentVolumeClaims: <strong>Config</strong> for the agent's own
            settings/session state, <strong>Data</strong> for anything else it persists, and{" "}
            <strong>Workspace</strong> for the actual project files (including anything cloned in via the
            Repository tab). These sizes are set once at creation -- a StatefulSet's volumes can grow later
            with some storage classes, but not shrink, so size generously if you're unsure. Exposure only
            applies to persistent instances, not one-time tasks: <strong>Ingress host</strong> is the public
            hostname this instance's UI is reachable at, protected by a thin HTTP Basic-auth layer using{" "}
            <strong>Server password</strong> -- fine as a baseline, but put a real authenticating proxy in
            front if this is reachable outside a network you trust.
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
            Adds a real Chromium browser as another container in the same pod -- one shared browser serving
            two audiences at once. A human opens the <strong>Browser host</strong> URL and watches or drives
            it through a web-based view (its own login, username <code>admin</code>, with the password set
            here). The agent drives the very same running browser programmatically over the Chrome DevTools
            Protocol at <code>localhost:9222</code> inside the pod -- navigating pages, reading console
            errors, taking screenshots -- which it learns about through a skill mounted alongside. Because
            containers in one pod share their network, the browser reaches any dev server the agent just
            started on <code>localhost</code> directly. Safe to toggle on an existing instance (its state is
            ephemeral, no storage-layer change), and note the browser runs with Chromium's own sandbox
            disabled -- the standard tradeoff for an unprivileged container.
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
            this bundles a <strong>buildkitd</strong> daemon in the same namespace instead, which the agent
            talks to over the network via <code>buildctl</code> to build and push images.{" "}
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
            The namespace name is locked in once enabled -- to point this at a different namespace, disable
            it, save, then re-enable with the new name.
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
            Points this instance at a LiteLLM-compatible proxy instead of (or alongside) the agent's own
            default provider -- useful for routing through a self-hosted gateway, a shared team account, or a
            cheaper/local model. Leaving Base URL empty skips this entirely; filling it in is both necessary
            and sufficient to enable it, for every agent type. The API key itself is never typed here --
            attach an env credential from the Secrets tab instead, the same way any other secret reaches the
            container.{" "}
            {form.agentType === "opencode" && (
              <>
                For opencode specifically: this generates the <code>provider.litellm</code> block in
                opencode.json for you (merged with whatever you write in the opencode.json tab, if anything).
                The env credential's key must be named exactly <code>LITELLM_API_KEY</code> -- the generated
                config always references it as <code>{"{env:LITELLM_API_KEY}"}</code>, opencode's own syntax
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
                For Codex CLI specifically: this generates its <code>config.toml</code>'s{" "}
                <code>model_providers.litellm</code> block (the first model below becomes its default model).
                The env credential's key must be named exactly <code>LITELLM_API_KEY</code> -- same name
                opencode uses, not a separate Codex-specific variable.
              </>
            )}
          </p>
        );
      case "opencodeJson":
        return (
          <p>
            Raw JSON merged into opencode's own config file -- anything opencode supports that isn't already
            covered by the LLM provider tab: additional providers, custom agents, system instructions, and so
            on. When editing an existing agent, the editor shows the whole file the agent currently gets. The{" "}
            <code>provider.litellm</code> block is always regenerated from the LLM provider tab, so edits to
            it here are replaced; a <code>"model"</code> key you set here wins over "Make this the default
            model". opencode only -- Claude
            Code and Codex CLI have no equivalent config file here (Codex's own generated config lives
            entirely in the LLM provider tab instead).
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

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="xl" className={helpOpen ? "max-w-[1180px]" : undefined}>
        <button
          type="button"
          onClick={() => setHelpOpen((v) => !v)}
          aria-label={helpOpen ? "Hide help" : "Show help"}
          aria-pressed={helpOpen}
          className={cn(
            "absolute right-12 top-4 rounded-sm p-0.5 transition-colors",
            helpOpen ? "text-accent" : "text-muted-foreground opacity-60 hover:opacity-100"
          )}
        >
          <HelpCircle className="h-4 w-4" />
        </button>
        <DialogHeader title={editingName ? `Edit ${editingName}` : "New instance"} />
        <form onSubmit={handleSubmit}>
          <DialogBody className="px-0 pb-0 flex flex-col">
            <div className="flex h-[480px] min-h-0 border-t border-border">
              <nav className="w-52 shrink-0 border-r border-border overflow-y-auto py-3 px-2" aria-label="New instance sections">
                {visibleSections.map((s) => (
                  <button
                    key={s.id}
                    type="button"
                    onClick={() => setActiveSection(s.id)}
                    aria-current={activeSection === s.id}
                    className={cn(
                      "block w-full text-left rounded-md px-3 py-2 text-sm font-medium transition-colors mb-0.5",
                      activeSection === s.id
                        ? "bg-accent/10 text-accent"
                        : "text-muted-foreground hover:bg-muted hover:text-foreground"
                    )}
                  >
                    {s.label}
                  </button>
                ))}
              </nav>

              <div className="flex-1 overflow-y-auto px-6 py-5">
                <h3 className="text-sm font-semibold text-foreground mb-4">
                  {visibleSections.find((s) => s.id === activeSection)?.label}
                </h3>

                {activeSection === "basics" && (
                  <>
                    <Field label="Name (namespace + release name)">
                      <Input
                        required
                        disabled={!!editingName}
                        pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                        maxLength={63}
                        placeholder="my-team-opencode"
                        value={form.name}
                        onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                      />
                    </Field>

                    <Field label="Agent" hint="(create-time only -- can't be changed after)">
                      <TileSelect
                        options={AGENT_TYPE_OPTIONS}
                        value={form.agentType}
                        onValueChange={handleAgentTypeChange}
                        disabled={!!editingName}
                      />
                    </Field>
                    {AGENT_TYPE_INFO[form.agentType] && (
                      <p className="text-xs leading-relaxed text-muted-foreground -mt-1 mb-2">
                        {AGENT_TYPE_INFO[form.agentType]}
                      </p>
                    )}

                    <Field label="Mode" hint="(create-time only -- can't be changed after)">
                      <TileSelect
                        options={MODE_OPTIONS}
                        value={form.mode}
                        onValueChange={(v) => setForm((f) => ({ ...f, mode: v, restoreConfigFrom: NONE }))}
                        disabled={!!editingName}
                      />
                    </Field>
                    {!editingName && form.mode === "persistent" && (form.agentType === "claude" || form.agentType === "codex") && (
                      <Field
                        label="Restore saved config"
                        hint="Optional -- restores a previously saved login + session history (see the Saved configs page) into this brand-new instance instead of starting it empty. Create-only, can't be changed after."
                      >
                        <Select
                          value={form.restoreConfigFrom}
                          onValueChange={(v) => setForm((f) => ({ ...f, restoreConfigFrom: v }))}
                        >
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value={NONE}>— start empty —</SelectItem>
                            {savedConfigs
                              .filter((c) => c.agentType === form.agentType)
                              .map((c) => (
                                <SelectItem key={c.name} value={c.name}>
                                  {c.name} (from {c.sourceInstance})
                                </SelectItem>
                              ))}
                          </SelectContent>
                        </Select>
                      </Field>
                    )}
                    <Field
                      label="Runtime class"
                      hint="Optional -- runs this instance's pod(s) under an alternative container runtime (e.g. gVisor or Kata Containers) for stronger workload isolation, if the cluster has one configured. Safe to change on an existing instance; it just rolls the pod."
                    >
                      <Select
                        value={form.runtimeClassName}
                        onValueChange={(v) => setForm((f) => ({ ...f, runtimeClassName: v }))}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value={NONE}>— cluster default (usually runc) —</SelectItem>
                          {runtimeClasses.map((rc) => (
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

                    {form.mode === "task" && (
                      <Field
                        label="Task instructions"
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

                {activeSection === "image" && (
                  <>
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Image</p>
                    <Hint>Auto-filled from the selected agent's default (Settings panel) -- override only to pin a specific repository/tag.</Hint>
                    <Field label="Repository">
                      <Input
                        placeholder="ghcr.io/vadimzharov/opencode-container"
                        value={form.imageRepository}
                        onChange={(e) => setForm((f) => ({ ...f, imageRepository: e.target.value }))}
                      />
                    </Field>
                    <Field label="Tag">
                      <Input
                        placeholder="latest"
                        value={form.imageTag}
                        onChange={(e) => setForm((f) => ({ ...f, imageTag: e.target.value }))}
                      />
                    </Field>

                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Agent tools image</p>
                    <Hint>The shared toolbox (kubectl, helm, git, the Claude CLI, ...) delivered into this pod -- pick one of the images configured on the Harness page.</Hint>
                    <Field
                      label="Delivery mode"
                      hint="How the toolbox reaches this pod. Image volume needs the cluster's kubelet to actually support it (not every cluster does) -- naming it on one that doesn't will fail when the instance is created/updated."
                    >
                      <TileSelect
                        options={TOOLS_DELIVERY_MODE_OPTIONS}
                        value={form.toolsDeliveryMode}
                        onValueChange={(v) => setForm((f) => ({ ...f, toolsDeliveryMode: v }))}
                      />
                    </Field>
                    <Field label="Image">
                      <Select value={selectedHarnessImage} onValueChange={handleHarnessImageSelect}>
                        <SelectTrigger>
                          <SelectValue placeholder="Select an agent tools image" />
                        </SelectTrigger>
                        <SelectContent>
                          {selectedHarnessImage === CUSTOM_HARNESS_IMAGE && (
                            <SelectItem value={CUSTOM_HARNESS_IMAGE}>
                              {form.toolsImageRepository}:{form.toolsImageTag} (current, not in catalog)
                            </SelectItem>
                          )}
                          {harnessToolImages.map((img) => (
                            <SelectItem key={img.name} value={img.name}>
                              {img.name} ({img.repository}:{img.tag}){img.isDefault ? " -- default" : ""}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      {harnessToolImages.length === 0 && (
                        <p className="text-xs text-muted-foreground mt-1">
                          No agent tools images configured -- add one on the Harness page.
                        </p>
                      )}
                    </Field>
                  </>
                )}

                {activeSection === "storage" && (
                  <>
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Storage</p>
                    <Field label="Config PVC size">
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

                    {showPersistentOnly && (
                      <>
                        <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Exposure</p>
                        <Field
                          label="Ingress host"
                          hint={!editingName ? "(suggested from the Settings panel's default domain; edit freely)" : undefined}
                        >
                          <Input
                            placeholder="my-team.opencode.example.com"
                            value={form.ingressHost}
                            onChange={(e) => {
                              setIngressHostTouched(true);
                              setForm((f) => ({ ...f, ingressHost: e.target.value }));
                            }}
                          />
                        </Field>
                        <Field label="Server password" hint="(leave empty to auto-generate; basic-auth only, put a real authenticating proxy in front)">
                          <Input
                            type="password"
                            autoComplete="new-password"
                            value={form.serverPassword}
                            onChange={(e) => setForm((f) => ({ ...f, serverPassword: e.target.value }))}
                          />
                        </Field>
                      </>
                    )}
                  </>
                )}

                {activeSection === "repo" &&
                  (!editingName ? (
                    <RepoPicker
                      savedRepos={savedRepos}
                      value={form.repos}
                      onChange={(repos) => setForm((f) => ({ ...f, repos }))}
                      cloneIntoSubdir={form.cloneIntoSubdir}
                      onCloneIntoSubdirChange={(v) => setForm((f) => ({ ...f, cloneIntoSubdir: v }))}
                      hasSshCredential={form.sshCredentialName !== NONE}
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

                {activeSection === "ide" && (
                  <>
                    <label className="flex items-center gap-2 text-sm my-2">
                      <Checkbox
                        checked={form.codeServerEnabled}
                        onCheckedChange={(v) => setForm((f) => ({ ...f, codeServerEnabled: v === true }))}
                      />
                      Enable code-server
                    </label>
                    <Field label="IDE host">
                      <Input
                        placeholder="my-team-ide.opencode.example.com"
                        value={form.codeServerHost}
                        onChange={(e) => setForm((f) => ({ ...f, codeServerHost: e.target.value }))}
                      />
                    </Field>
                    <Field label="IDE password" hint="(leave empty to auto-generate)">
                      <Input
                        type="password"
                        autoComplete="new-password"
                        value={form.codeServerPassword}
                        onChange={(e) => setForm((f) => ({ ...f, codeServerPassword: e.target.value }))}
                      />
                    </Field>
                  </>
                )}

                {activeSection === "browser" && (
                  <>
                    <label className="flex items-center gap-2 text-sm my-2">
                      <Checkbox
                        checked={form.browserEnabled}
                        onCheckedChange={(v) => setForm((f) => ({ ...f, browserEnabled: v === true }))}
                      />
                      Enable in-pod browser
                    </label>
                    <Field
                      label="Browser host"
                      hint={
                        !editingName
                          ? "(suggested from the Settings panel's default domain; edit freely. The agent's CDP access needs no host)"
                          : "(the human-facing web view; the agent's CDP access needs no host)"
                      }
                    >
                      <Input
                        placeholder="my-team-browser.opencode.example.com"
                        value={form.browserHost}
                        onChange={(e) => {
                          setBrowserHostTouched(true);
                          setForm((f) => ({ ...f, browserHost: e.target.value }));
                        }}
                      />
                    </Field>
                    <Field label="Browser password" hint="(leave empty to auto-generate; username: admin)">
                      <Input
                        type="password"
                        autoComplete="new-password"
                        value={form.browserPassword}
                        onChange={(e) => setForm((f) => ({ ...f, browserPassword: e.target.value }))}
                      />
                    </Field>
                  </>
                )}

                {activeSection === "terminal" && (
                  <>
                    <label className="flex items-center gap-2 text-sm my-2">
                      <Checkbox
                        checked={form.opencodeTerminalEnabled}
                        onCheckedChange={(v) => setForm((f) => ({ ...f, opencodeTerminalEnabled: v === true }))}
                      />
                      Enable terminal
                    </label>
                    <Field
                      label="Terminal host"
                      hint={!editingName ? "(suggested from the Settings panel's default domain; edit freely)" : undefined}
                    >
                      <Input
                        placeholder="my-team-terminal.opencode.example.com"
                        value={form.opencodeTerminalHost}
                        onChange={(e) => {
                          setTerminalHostTouched(true);
                          setForm((f) => ({ ...f, opencodeTerminalHost: e.target.value }));
                        }}
                      />
                    </Field>
                  </>
                )}

                {activeSection === "build" && (
                  <>
                    <label className="flex items-center gap-2 text-sm my-2">
                      <Checkbox
                        checked={form.buildkitEnabled}
                        onCheckedChange={(v) => setForm((f) => ({ ...f, buildkitEnabled: v === true }))}
                      />
                      Enable Docker build (buildkitd)
                    </label>
                    <label className="flex items-center gap-2 text-sm my-2">
                      <Checkbox
                        checked={form.registryEnabled}
                        onCheckedChange={(v) => setForm((f) => ({ ...f, registryEnabled: v === true }))}
                      />
                      Deploy container registry
                    </label>
                    <p className="text-xs text-muted-foreground mt-1">
                      A plain, unauthenticated registry in this instance's own namespace (no public endpoint) --
                      a default push target for buildkitd when no other registry is configured. Safe to toggle
                      independently of buildkitd above, though only useful alongside it.
                    </p>
                    <Field
                      label="Registry credentials"
                      hint="Optional -- lets buildctl push to an authenticated registry (e.g. ghcr.io) instead of only the unauthenticated one above. Attach more than one to pull from one registry and push to another; their logins are merged into a single config.json. Manage saved logins from the Credentials page."
                    >
                      {registryCreds.length === 0 ? (
                        <p className="text-sm text-muted-foreground">No registry credentials saved yet.</p>
                      ) : (
                        <div className="rounded-md border border-border p-2 max-h-36 overflow-y-auto space-y-1.5">
                          {registryCreds.map((c) => (
                            <label key={c.name} className="flex items-center gap-2 text-sm">
                              <Checkbox
                                checked={form.dockerConfigCredentialNames.includes(c.name)}
                                onCheckedChange={(v) => toggleDockerConfigCred(c.name, v === true)}
                              />
                              {c.name} ({c.registryServer})
                            </label>
                          ))}
                        </div>
                      )}
                    </Field>
                  </>
                )}

                {activeSection === "sandbox" && (
                  <>
                    <label className="flex items-center gap-2 text-sm my-2">
                      <Checkbox
                        checked={form.k8sSandboxEnabled}
                        onCheckedChange={(v) => setForm((f) => ({ ...f, k8sSandboxEnabled: v === true }))}
                      />
                      Enable Kubernetes sandbox
                    </label>
                    {form.k8sSandboxEnabled && (
                      <Field
                        label="Namespace"
                        hint={
                          originalK8sSandboxEnabled
                            ? "Can't be changed while enabled -- uncheck, save, then re-enable with a new name if you want a different one."
                            : !editingName
                            ? "(suggested from the instance name; edit freely) Must not already exist -- creation fails with a clear error if it does, so just pick another name and retry."
                            : "Must not already exist -- creation fails with a clear error if it does, so just pick another name and retry."
                        }
                      >
                        <Input
                          placeholder="my-sandbox"
                          value={form.k8sSandboxNamespace}
                          disabled={originalK8sSandboxEnabled}
                          onChange={(e) => {
                            setK8sSandboxNamespaceTouched(true);
                            setForm((f) => ({ ...f, k8sSandboxNamespace: e.target.value }));
                          }}
                        />
                      </Field>
                    )}
                    <div className="mt-5 pt-4 border-t border-border">
                      <label className="flex items-center gap-2 text-sm my-2">
                        <Checkbox
                          checked={form.k8sAwarenessEnabled}
                          onCheckedChange={(v) => setForm((f) => ({ ...f, k8sAwarenessEnabled: v === true }))}
                        />
                        Enable Kubernetes awareness
                      </label>
                      <p className="text-xs text-muted-foreground mt-1">
                        Unrelated to the sandbox above -- purely informational. Mounts a skill telling the agent its
                        own hosting is a Kubernetes pod (not Compose/a VM): logs via the kubelet, only
                        PersistentVolumeClaims survive a restart, no Docker socket. Doesn't grant any cluster access
                        by itself.
                      </p>
                    </div>
                  </>
                )}

                {activeSection === "llm" && (
                  <>
                    {litellmEndpoints.length > 0 && (
                      <Field label="Endpoint" hint="Pick a saved one to auto-fill Base URL/Models below, or type your own.">
                        <Select value={selectedEndpoint} onValueChange={handleEndpointSelect}>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value={CUSTOM_ENDPOINT}>— type it myself —</SelectItem>
                            {litellmEndpoints.map((ep) => (
                              <SelectItem key={ep.name} value={ep.name}>
                                {ep.name}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </Field>
                    )}
                    <Field label="Base URL">
                      <Input
                        placeholder="https://litellm.example.com/v1"
                        value={form.litellmBaseUrl}
                        onChange={(e) => {
                          setSelectedEndpoint(CUSTOM_ENDPOINT);
                          setForm((f) => ({ ...f, litellmBaseUrl: e.target.value }));
                        }}
                      />
                    </Field>
                    <Field
                      label="Models"
                      hint={
                        showOpencodeOnly
                          ? "(one per line -- must match your LiteLLM config's model_name values exactly)"
                          : "(one per line -- Claude Code and Codex CLI only use the first; the rest are ignored)"
                      }
                    >
                      <Textarea
                        rows={3}
                        placeholder={"gpt-4o\nclaude-sonnet-5"}
                        value={form.litellmModels}
                        onChange={(e) => {
                          setSelectedEndpoint(CUSTOM_ENDPOINT);
                          setForm((f) => ({ ...f, litellmModels: e.target.value }));
                        }}
                      />
                    </Field>
                    {showOpencodeOnly &&
                      (!editingName ? (
                        <label className="flex items-center gap-2 text-sm my-2">
                          <Checkbox
                            checked={form.litellmSetDefault}
                            onCheckedChange={(v) => setForm((f) => ({ ...f, litellmSetDefault: v === true }))}
                          />
                          Make this the default model (create-time only -- can't be changed after)
                        </label>
                      ) : form.litellmSetDefault ? (
                        <p className="text-xs text-muted-foreground mt-1">
                          Set as opencode's default model at creation -- not editable here. To change it, edit the "model"
                          key in the opencode.json section; a "model" set there always wins.
                        </p>
                      ) : null)}
                  </>
                )}

                {activeSection === "opencodeJson" && (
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
                    />
                  </>
                )}

                {activeSection === "secrets" && (
                  <>
                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">SSH deploy key</p>
                    <Hint>Pick a saved credential -- create one via the "Credentials" button first if the list is empty.</Hint>
                    <Select
                      value={form.sshCredentialName}
                      onValueChange={(v) => setForm((f) => ({ ...f, sshCredentialName: v }))}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={NONE}>— none —</SelectItem>
                        {sshCreds.map((c) => (
                          <SelectItem key={c.name} value={c.name}>
                            {c.name}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>

                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">Env secrets</p>
                    <Hint>Attach any number of saved env bundles.</Hint>
                    {envCreds.length === 0 ? (
                      <p className="text-sm text-muted-foreground">No env credentials saved yet.</p>
                    ) : (
                      <div className="rounded-md border border-border p-2 max-h-36 overflow-y-auto space-y-1.5">
                        {envCreds.map((c) => (
                          <label key={c.name} className="flex items-center gap-2 text-sm">
                            <Checkbox
                              checked={form.envCredentialNames.includes(c.name)}
                              onCheckedChange={(v) => toggleEnvCred(c.name, v === true)}
                            />
                            {c.name} ({(c.envKeys || []).join(", ")})
                          </label>
                        ))}
                      </div>
                    )}
                  </>
                )}

                {activeSection === "customSkills" && (
                  <>
                    {/* Outdated warning for edit mode */}
                    {editingName && instance?.skillsOutdated && instance.skillsOutdated.length > 0 && (
                      <div className="rounded-md border px-3 py-2 text-xs mb-3" style={{ background: "#2e1065", borderColor: "#7c3aed", color: "#c084fc" }}>
                        <strong>{instance.skillsOutdated.length} skill(s) have been updated:</strong> {instance.skillsOutdated.join(", ")}. Saving applies the new versions (no restart needed unless you also add or remove skills).
                      </div>
                    )}

                    <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Attach custom skills</p>
                    <Hint>Skills from the library that will be mounted into this instance. Adding or removing a skill restarts the pod.</Hint>
                    {customSkills.length === 0 ? (
                      <p className="text-sm text-muted-foreground">No custom skills in the library yet. Create one on the Harness page, Skills tab.</p>
                    ) : (
                      <div className="rounded-md border border-border p-2 max-h-48 overflow-y-auto space-y-1.5">
                        {customSkills.map((skill) => {
                          const isOutdated = editingName && instance?.skillsOutdated?.includes(skill.name);
                          return (
                            <label key={skill.name} className="flex items-start gap-2 text-sm">
                              <Checkbox
                                checked={form.customSkills.includes(skill.name)}
                                onCheckedChange={(v) => {
                                  setForm((f) => ({
                                    ...f,
                                    customSkills: v
                                      ? [...f.customSkills, skill.name]
                                      : f.customSkills.filter((n) => n !== skill.name),
                                  }));
                                }}
                              />
                              <div>
                                <div className="flex items-center gap-1.5">
                                  <span className="font-medium">{skill.name}</span>
                                  {isOutdated && (
                                    <span className="rounded-full px-1.5 py-0 text-[9px] font-semibold" style={{ background: "#2e1065", color: "#c084fc" }}>changed</span>
                                  )}
                                </div>
                                <div className="text-xs text-muted-foreground">{skill.description}</div>
                              </div>
                            </label>
                          );
                        })}
                      </div>
                    )}
                  </>
                )}
              </div>

              {helpOpen && (
                <aside className="w-[280px] shrink-0 border-l border-border bg-muted/20 overflow-y-auto px-5 py-5">
                  <p className="flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-accent mb-2">
                    <HelpCircle className="h-3 w-3" />
                    About this section
                  </p>
                  <p className="text-sm font-semibold text-foreground mb-2.5">
                    {visibleSections.find((s) => s.id === activeSection)?.label}
                  </p>
                  <div className="text-xs leading-relaxed text-muted-foreground [&_strong]:text-foreground [&_strong]:font-semibold [&_code]:rounded [&_code]:bg-muted [&_code]:px-1 [&_code]:py-0.5 [&_code]:text-[11px] [&_code]:font-mono">
                    {renderHelp()}
                  </div>
                </aside>
              )}
            </div>

            {error && <p className="text-sm text-destructive px-6 py-3 border-t border-border">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={submitting || !!opencodeJsonError}>
              {submitting ? (editingName ? "Saving…" : "Checking…") : editingName ? "Save" : "Create"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
