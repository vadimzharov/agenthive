import React, { useEffect, useMemo, useState } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Field, Hint } from "./ui/label";
import { Fieldset } from "./ui/card";
import { CollapsibleFieldset } from "./ui/collapsible";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { api } from "../lib/api";
import { AGENT_TYPE_INFO } from "../lib/agentTypes";

const NONE = "__none__";
// Sentinel for the LiteLLM endpoint picker's "type it myself" choice --
// same reasoning as NONE above (Radix Select rejects value=""), kept as
// a separate constant since NONE elsewhere means "no credential
// attached", a different meaning than "no endpoint selected, Base URL/
// Models below are typed by hand".
const CUSTOM_ENDPOINT = "__custom__";

const EMPTY_FORM = {
  name: "",
  agentType: "opencode",
  runtimeClassName: NONE,
  mode: "persistent",
  taskInstructions: "",
  imageRepository: "",
  imageTag: "",
  toolsImageRepository: "",
  toolsImageTag: "",
  toolsDeliveryMode: "copy",
  storageConfigSize: "",
  storageDataSize: "",
  storageWorkspaceSize: "",
  repoUrl: "",
  repoRef: "",
  ingressHost: "",
  serverPassword: "",
  codeServerEnabled: false,
  codeServerHost: "",
  codeServerPassword: "",
  opencodeTerminalEnabled: false,
  opencodeTerminalHost: "",
  buildkitEnabled: false,
  registryEnabled: false,
  k8sSandboxEnabled: false,
  k8sSandboxNamespace: "",
  litellmBaseUrl: "",
  litellmModels: "",
  litellmSetDefault: false,
  opencodeConfigJson: "",
  sshCredentialName: NONE,
  envCredentialNames: [],
};

export function InstanceDialog({ open, onOpenChange, instance, onSaved, onCreate }) {
  const editingName = instance ? instance.spec.name : null;
  const [form, setForm] = useState(EMPTY_FORM);
  const [creds, setCreds] = useState([]);
  const [litellmEndpoints, setLitellmEndpoints] = useState([]);
  const [runtimeClasses, setRuntimeClasses] = useState([]);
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

  const sshCreds = useMemo(() => creds.filter((c) => c.kind === "ssh"), [creds]);
  const envCreds = useMemo(() => creds.filter((c) => c.kind === "env"), [creds]);

  useEffect(() => {
    if (!open) return;
    setError("");
    setSelectedEndpoint(CUSTOM_ENDPOINT);
    setIngressHostTouched(false);
    setTerminalHostTouched(false);
    api.listCredentials().then(setCreds).catch((err) => setError(`Failed to load saved credentials: ${err.message}`));
    api.listRuntimeClasses().then(setRuntimeClasses).catch(() => setRuntimeClasses([]));
    api
      .getLiteLLMEndpoints()
      .then(setLitellmEndpoints)
      .catch((err) => setError(`Failed to load saved LiteLLM endpoints: ${err.message}`));
    api
      .getDomainSettings()
      .then((s) => setDomain(s.domain || ""))
      .catch(() => setDomain(""));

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
        repoUrl: s.repoUrl || "",
        repoRef: s.repoRef || "",
        ingressHost: s.ingressHost || "",
        opencodeConfigJson: s.opencodeConfigJson || "",
        litellmBaseUrl: s.litellmBaseUrl || "",
        litellmModels: (s.litellmModels || []).join("\n"),
        litellmSetDefault: s.litellmSetDefault === true,
        codeServerEnabled: s.codeServerEnabled === true,
        codeServerHost: s.codeServerHost || "",
        opencodeTerminalEnabled: s.opencodeTerminalEnabled === true,
        opencodeTerminalHost: s.opencodeTerminalHost || "",
        buildkitEnabled: s.buildkitEnabled === true,
        registryEnabled: s.registryEnabled === true,
        k8sSandboxEnabled: s.k8sSandboxEnabled === true,
        k8sSandboxNamespace: s.k8sSandboxNamespace || "",
        sshCredentialName: s.sshCredentialName || NONE,
        envCredentialNames: s.envCredentialNames || [],
      });
      setOriginalK8sSandboxEnabled(s.k8sSandboxEnabled === true);
    } else {
      setForm(EMPTY_FORM);
      setOriginalK8sSandboxEnabled(false);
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
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editingName, domain, form.name, form.agentType, ingressHostTouched, terminalHostTouched]);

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
    setForm((f) => ({ ...f, agentType: value }));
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

  function toggleEnvCred(name, checked) {
    setForm((f) => ({
      ...f,
      envCredentialNames: checked
        ? [...f.envCredentialNames, name]
        : f.envCredentialNames.filter((n) => n !== name),
    }));
  }

  async function handleSubmit(ev) {
    ev.preventDefault();
    setError("");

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
      opencodeTerminalEnabled: form.opencodeTerminalEnabled,
      opencodeTerminalHost: form.opencodeTerminalHost,
      buildkitEnabled: form.buildkitEnabled,
      registryEnabled: form.registryEnabled,
      k8sSandboxEnabled: form.k8sSandboxEnabled,
      k8sSandboxNamespace: form.k8sSandboxNamespace,
      sshCredentialName: form.sshCredentialName === NONE ? "" : form.sshCredentialName,
      envCredentialNames: form.envCredentialNames,
    };

    if (editingName) {
      // Update stays blocking: it's editing a row already visible in the
      // list, in place -- there's no "appears in the list" moment to
      // decouple from, unlike Create below, and the admin is often
      // waiting specifically to see whether the save took (e.g. a
      // password rotation).
      setSubmitting(true);
      try {
        await api.updateInstance(editingName, payload);
        onSaved();
      } catch (err) {
        setError(err.message);
      } finally {
        setSubmitting(false);
      }
      return;
    }

    payload.name = form.name;
    payload.agentType = form.agentType;
    payload.repoUrl = form.repoUrl;
    payload.repoRef = form.repoRef;
    payload.litellmSetDefault = form.litellmSetDefault;
    payload.mode = form.mode;
    if (form.mode === "task") {
      payload.taskInstructions = form.taskInstructions;
      // None of these mean anything for a one-shot task -- the backend
      // rejects the combination outright, so don't even offer it.
      payload.ingressHost = "";
      payload.codeServerEnabled = false;
      payload.opencodeTerminalEnabled = false;
    }
    // Create hands off to the parent instead of awaiting here: a real
    // Create (namespace + quota + network policies + secrets + Helm
    // install) genuinely takes ~10-15s against this cluster, and sitting
    // on a blocked "Creating…" button/dialog for that whole stretch felt
    // stuck, not busy (confirmed by the user reporting exactly that). The
    // parent closes this dialog immediately, shows the new instance as
    // "Provisioning" in the list right away, and keeps the actual request
    // running in the background -- same backend latency, but nothing
    // appears frozen while it happens.
    onCreate(payload);
  }

  const showOpencodeOnly = form.agentType === "opencode";
  // A one-shot task has no human in the loop and exits once it's done --
  // none of the fields these gate (a persistent web UI/IDE/terminal host
  // to expose) mean anything for it. The backend rejects the same
  // combination at Create time -- this just keeps the form from
  // offering something that would fail.
  const showPersistentOnly = form.mode !== "task";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg">
        <DialogHeader title={editingName ? `Edit ${editingName}` : "New instance"} />
        <form onSubmit={handleSubmit}>
          <DialogBody>
            <Field label="Name (namespace + release name)">
              <Input
                required
                disabled={!!editingName}
                pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?"
                maxLength={63}
                placeholder="my-team-opencode"
                value={form.name}
                onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
              />
            </Field>

            <Field label="Agent" hint="(create-time only -- can't be changed after)">
              <Select
                value={form.agentType}
                onValueChange={handleAgentTypeChange}
                disabled={!!editingName}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="opencode">opencode (own web UI)</SelectItem>
                  <SelectItem value="claude">
                    Claude Code (terminal in browser -- API key or subscription login)
                  </SelectItem>
                  <SelectItem value="codex">
                    Codex CLI (terminal in browser -- API key or ChatGPT login)
                  </SelectItem>
                </SelectContent>
              </Select>
            </Field>
            {AGENT_TYPE_INFO[form.agentType] && (
              <p className="text-xs leading-relaxed text-muted-foreground -mt-1 mb-2">
                {AGENT_TYPE_INFO[form.agentType]}
              </p>
            )}

            <Field label="Mode" hint="(create-time only -- can't be changed after)">
              <Select
                value={form.mode}
                onValueChange={(v) => setForm((f) => ({ ...f, mode: v }))}
                disabled={!!editingName}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="persistent">Persistent (always-on web UI)</SelectItem>
                  <SelectItem value="task">One-time task (runs once, then exits)</SelectItem>
                </SelectContent>
              </Select>
            </Field>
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

            <CollapsibleFieldset
              legend="Image"
              hint="Auto-filled from the selected agent's default (Settings panel) -- override only to pin a specific repository/tag."
            >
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
            </CollapsibleFieldset>

            <CollapsibleFieldset
              legend="Agent tools image"
              hint="The shared toolbox (kubectl, helm, git, the Claude CLI, ...) delivered into this pod -- see the Settings panel for the fleet-wide default. Leave Repository/Tag blank to use it; override only to pin a specific build."
            >
              <Field
                label="Delivery mode"
                hint="How the toolbox reaches this pod. Image volume needs the cluster's kubelet to actually support it (not every cluster does) -- naming it on one that doesn't will fail when the instance is created/updated."
              >
                <Select
                  value={form.toolsDeliveryMode}
                  onValueChange={(v) => setForm((f) => ({ ...f, toolsDeliveryMode: v }))}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="copy">Copy (init container -- works on any cluster)</SelectItem>
                    <SelectItem value="image-volume">Image volume (no copy, needs cluster support)</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field label="Repository">
                <Input
                  placeholder="harbor.apps.vadimtx.com/default-registry/agent-tools"
                  value={form.toolsImageRepository}
                  onChange={(e) => setForm((f) => ({ ...f, toolsImageRepository: e.target.value }))}
                />
              </Field>
              <Field label="Tag">
                <Input
                  placeholder="v0.1.0"
                  value={form.toolsImageTag}
                  onChange={(e) => setForm((f) => ({ ...f, toolsImageTag: e.target.value }))}
                />
              </Field>
            </CollapsibleFieldset>

            <Fieldset legend="Storage">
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
            </Fieldset>

            {showPersistentOnly && (
              <Fieldset legend="Exposure">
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
              </Fieldset>
            )}

            <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground mt-6 mb-1">
              Optional
            </p>

            {!editingName ? (
              <CollapsibleFieldset
                legend="Clone a repository (optional, create-time only)"
                hint={
                  <>
                    Git-clones this repo into the workspace once, right when the instance is created.
                    There's no way to change or re-run this later -- it only ever happens at creation,
                    which is why this section disappears once you're editing an existing instance. For a
                    private repo, pick an SSH credential below and use an SSH clone URL (
                    <code>git@github.com:...</code>).
                  </>
                }
              >
                <Field label="Repository URL">
                  <Input
                    placeholder="git@github.com:org/repo.git"
                    value={form.repoUrl}
                    onChange={(e) => setForm((f) => ({ ...f, repoUrl: e.target.value }))}
                  />
                </Field>
                <Field label="Branch/tag" hint="(optional; default branch if empty)">
                  <Input
                    placeholder="main"
                    value={form.repoRef}
                    onChange={(e) => setForm((f) => ({ ...f, repoRef: e.target.value }))}
                  />
                </Field>
              </CollapsibleFieldset>
            ) : form.repoUrl ? (
              <p className="text-xs text-muted-foreground mb-2">
                Cloned from {form.repoUrl}
                {form.repoRef ? ` (${form.repoRef})` : ""} at creation -- not editable.
              </p>
            ) : null}

            {showPersistentOnly && (
              <CollapsibleFieldset
                legend="code-server IDE"
                hint="A second container in the same pod, sharing the workspace with opencode, so you can open/edit the same files in a full VS Code UI. Toggling this for an existing instance may fail the next save (Kubernetes won't let a StatefulSet's volumes change after creation) -- decide at create time if you can."
              >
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
              </CollapsibleFieldset>
            )}

            {showOpencodeOnly && showPersistentOnly && (
              <CollapsibleFieldset
                legend="Terminal (ttyd)"
                hint="A real terminal into this same opencode process -- same ttyd/tmux mechanism Claude Code's own UI uses, running alongside opencode's native web UI (not instead of it). Safe to toggle on or off for an existing instance. Reuses this instance's own server password for basic auth, same as the web UI above."
              >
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
              </CollapsibleFieldset>
            )}

            <CollapsibleFieldset
              legend="Docker build (buildkitd)"
              hint="Bundles a buildkitd daemon in the same namespace so the agent can build/push container images via buildctl, despite having no docker/podman itself. Works the same way for either agent type. Safe to toggle on or off for an existing instance."
            >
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
            </CollapsibleFieldset>

            <CollapsibleFieldset
              legend="Kubernetes sandbox"
              hint="Grants this agent admin access to a separate Kubernetes namespace of its own -- for deploying and testing manifests against a real cluster, not a local kind/minikube. Access is confined to exactly that one namespace."
            >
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
                      : "Must not already exist -- creation fails with a clear error if it does, so just pick another name and retry."
                  }
                >
                  <Input
                    placeholder="my-sandbox"
                    value={form.k8sSandboxNamespace}
                    disabled={originalK8sSandboxEnabled}
                    onChange={(e) => setForm((f) => ({ ...f, k8sSandboxNamespace: e.target.value }))}
                  />
                </Field>
              )}
            </CollapsibleFieldset>

            <CollapsibleFieldset
              legend="LLM provider (LiteLLM)"
              hint={
                showOpencodeOnly ? (
                  <>
                    Generates the <code>provider.litellm</code> block in opencode.json for you (merged
                    with whatever you write below, if anything) -- leave Base URL empty to skip this
                    entirely. For the API key: attach an env credential named exactly{" "}
                    <code>LITELLM_API_KEY</code> below -- the generated config always references it as{" "}
                    <code>{"{env:LITELLM_API_KEY}"}</code>, opencode's own syntax for pulling a value
                    from the container's environment, same as any other secret here.
                  </>
                ) : (
                  <>
                    Sets <code>ANTHROPIC_BASE_URL</code> (and <code>ANTHROPIC_MODEL</code>, from the
                    first model below) so Claude Code talks to this proxy instead of the real
                    Anthropic API -- leave Base URL empty to skip this entirely. The key still reaches
                    the container as <code>ANTHROPIC_API_KEY</code> below, now the proxy's own virtual
                    key rather than a real Anthropic one.
                  </>
                )
              }
            >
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
                    : "(one per line -- Claude only uses the first; the rest are ignored)"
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
                    Set as opencode's default model at creation -- not editable (edit the opencode.json field below
                    by hand, including its "model" key, if you need to change it).
                  </p>
                ) : null)}
            </CollapsibleFieldset>

            {showOpencodeOnly && (
              <CollapsibleFieldset
                legend="opencode.json"
                hint="Anything else -- agents, instructions, other providers. Merged with the LiteLLM block above, not replaced by it."
              >
                <Textarea
                  rows={8}
                  placeholder="{}"
                  value={form.opencodeConfigJson}
                  onChange={(e) => setForm((f) => ({ ...f, opencodeConfigJson: e.target.value }))}
                />
              </CollapsibleFieldset>
            )}

            <CollapsibleFieldset
              legend="SSH deploy key (optional)"
              hint='Pick a saved credential -- create one via the "Credentials" button first if the list is empty.'
            >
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
            </CollapsibleFieldset>

            <CollapsibleFieldset legend="Env secrets (optional)" hint="Attach any number of saved env bundles.">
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
            </CollapsibleFieldset>

            {error && <p className="text-sm text-destructive mb-2">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={submitting}>
              {submitting ? "Saving…" : editingName ? "Save" : "Create"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
