import React, { useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { SettingsTile } from "./ui/settings-tile";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Field } from "./ui/label";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { Checkbox } from "./ui/checkbox";
import { api } from "../lib/api";

// Each settings concern gets its own <SettingsTile> below, stacked in this
// page -- AgentImagesTile is the first; a future one (e.g. quotas,
// notifications) is just another tile added to the list, not a rework of
// this page.
export function SettingsPage() {
  return (
    <div>
      <div className="mb-6">
        <h2 className="text-lg font-semibold">Settings</h2>
        <p className="text-sm text-muted-foreground mt-0.5">Fleet-wide configuration, grouped by concern.</p>
      </div>

      <div className="space-y-6">
        <AgentImagesTile />
        <AgentResourcesTile />
        <DomainTile />
        <RoutingTile />
        <StorageClassTile />
        <LLMEndpointsTile />
        <UserFieldGatingTile />
      </div>
    </div>
  );
}

// Radix Select rejects an item value of "" (reserved for "no selection"),
// so the "use the cluster's default StorageClass" choice needs a stand-in
// sentinel -- same pattern InstanceDialog.jsx uses for its "— none —"
// credential option.
const CLUSTER_DEFAULT = "__cluster_default__";

function StorageClassTile() {
  const [classes, setClasses] = useState([]);
  const [value, setValue] = useState(CLUSTER_DEFAULT);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getStorageClassSettings()
      .then((s) => {
        setClasses(s.storageClasses || []);
        setValue(s.storageClassName || CLUSTER_DEFAULT);
      })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setStorageClassSettings(value === CLUSTER_DEFAULT ? "" : value);
      setValue(saved.storageClassName || CLUSTER_DEFAULT);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Storage"
      description="StorageClass used for every instance's persistent volumes (config/data/workspace, code-server, buildkitd cache, registry), across all agent types -- one class for all of them. Only applies to instances created from now on: an existing instance keeps whatever StorageClass it was created with, since Kubernetes won't let that change on a running volume."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="max-w-sm">
          <Select
            value={value}
            onValueChange={(v) => {
              setJustSaved(false);
              setValue(v);
            }}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={CLUSTER_DEFAULT}>— cluster default —</SelectItem>
              {classes.map((c) => (
                <SelectItem key={c.name} value={c.name}>
                  {c.name}
                  {c.isDefault ? " (cluster default)" : ""}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}
    </SettingsTile>
  );
}

// DomainTile is a pure form-convenience setting -- see
// AgentSettingsStore.GetDomain's doc comment. Saving it never touches any
// existing instance; it only changes what the create-instance dialog
// suggests for ingressHost/opencodeTerminalHost on a brand-new one.
function DomainTile() {
  const [value, setValue] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getDomainSettings()
      .then((s) => setValue(s.domain || ""))
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setDomainSettings(value);
      setValue(saved.domain || "");
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Domain"
      description={
        <>
          Default domain the create-instance dialog suggests hostnames from: <code>&lt;name&gt;-ui.&lt;domain&gt;</code>{" "}
          for a web UI (opencode), <code>&lt;name&gt;-tui.&lt;domain&gt;</code> for a terminal (Claude, or opencode
          with its terminal toggle on). Only a suggestion -- editable per instance same as any other field, and
          leaving this blank just leaves those fields blank by default, as before this setting existed.
        </>
      }
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="max-w-sm">
          <Field label="Domain">
            <Input
              placeholder="apps.example.com"
              value={value}
              onChange={(e) => {
                setJustSaved(false);
                setValue(e.target.value);
              }}
            />
          </Field>
        </div>
      )}
    </SettingsTile>
  );
}

// RoutingTile: fleet-wide Ingress-vs-HTTPRoute choice for every agent URL
// (main UI + code-server/browser/terminal), plus extra labels/annotations
// on every route -- see internal/instances/routing.go. Options for the
// type that isn't selected stay in local state (so flipping the toggle
// back and forth doesn't lose what was typed) but are dropped on save.
const ROUTE_TYPES = [
  { value: "httpRoute", label: "HTTPRoute (Gateway API)" },
  { value: "ingress", label: "Ingress" },
];

function RoutingTile() {
  const [type, setType] = useState("httpRoute");
  const [parentRefs, setParentRefs] = useState([]);
  const [ingressClassName, setIngressClassName] = useState("");
  const [labels, setLabels] = useState([]);
  const [annotations, setAnnotations] = useState([]);
  const [isDefault, setIsDefault] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  function load(s) {
    setType(s.type || "httpRoute");
    setParentRefs(
      (s.parentRefs || []).map((r) => ({ name: r.name || "", namespace: r.namespace || "", sectionName: r.sectionName || "" }))
    );
    setIngressClassName(s.ingressClassName || "");
    setLabels(s.labels || []);
    setAnnotations(s.annotations || []);
    setIsDefault(!!s.isDefault);
  }

  useEffect(() => {
    api
      .getRoutingSettings()
      .then(load)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  const dirty = (fn) => (...args) => {
    setJustSaved(false);
    fn(...args);
  };

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setRoutingSettings({
        type,
        parentRefs: type === "httpRoute" ? parentRefs : [],
        ingressClassName: type === "ingress" ? ingressClassName : "",
        labels,
        annotations,
      });
      load(saved);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Routing"
      description={
        <>
          How every agent URL is exposed -- the main UI and each capability host (code-server, browser, opencode
          terminal). Labels and annotations are added to every route AgentHive creates; for Ingress, annotations merge
          with the chart's defaults (cert-manager issuer, nginx timeouts for long-lived connections), same key
          overrides. Applies to new instances, and to existing ones on their next edit/redeploy -- switching type then
          swaps their HTTPRoutes for Ingresses (or back).
          {isDefault && " Nothing saved yet: showing the built-in defaults."}
        </>
      }
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-6">
          <div className="max-w-sm">
            <Field label="Route type">
              <Select value={type} onValueChange={dirty(setType)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {ROUTE_TYPES.map((t) => (
                    <SelectItem key={t.value} value={t.value}>
                      {t.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>

          {type === "httpRoute" ? (
            <div className="space-y-3">
              <h4 className="text-sm font-medium">Gateway parentRefs</h4>
              {parentRefs.length === 0 && (
                <p className="text-sm text-muted-foreground">At least one Gateway is required for HTTPRoute mode.</p>
              )}
              {parentRefs.map((r, i) => (
                <div key={i} className="grid grid-cols-1 sm:grid-cols-[1fr_1fr_1fr_auto] gap-3 items-start">
                  <Field label="Gateway name">
                    <Input
                      value={r.name}
                      placeholder="my-gateway"
                      onChange={(e) =>
                        dirty(setParentRefs)((rs) => rs.map((x, idx) => (idx === i ? { ...x, name: e.target.value } : x)))
                      }
                    />
                  </Field>
                  <Field label="Namespace" hint="optional">
                    <Input
                      value={r.namespace}
                      placeholder="gateway-system"
                      onChange={(e) =>
                        dirty(setParentRefs)((rs) =>
                          rs.map((x, idx) => (idx === i ? { ...x, namespace: e.target.value } : x))
                        )
                      }
                    />
                  </Field>
                  <Field label="Section name" hint="optional">
                    <Input
                      value={r.sectionName}
                      placeholder="https"
                      onChange={(e) =>
                        dirty(setParentRefs)((rs) =>
                          rs.map((x, idx) => (idx === i ? { ...x, sectionName: e.target.value } : x))
                        )
                      }
                    />
                  </Field>
                  <Button
                    variant="ghost"
                    size="icon"
                    className="mt-6"
                    title="Remove parentRef"
                    onClick={() => dirty(setParentRefs)((rs) => rs.filter((_, idx) => idx !== i))}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              ))}
              <Button
                variant="secondary"
                onClick={() => dirty(setParentRefs)((rs) => [...rs, { name: "", namespace: "", sectionName: "" }])}
              >
                <Plus className="h-4 w-4" /> Add parentRef
              </Button>
            </div>
          ) : (
            <div className="max-w-sm">
              <Field label="Ingress class name" hint="blank keeps the chart default (nginx)">
                <Input value={ingressClassName} placeholder="nginx" onChange={(e) => dirty(setIngressClassName)(e.target.value)} />
              </Field>
            </div>
          )}

          <KeyValueList title="Additional labels" addLabel="Add label" rows={labels} onChange={dirty(setLabels)} />
          <KeyValueList
            title="Additional annotations"
            addLabel="Add annotation"
            rows={annotations}
            onChange={dirty(setAnnotations)}
          />
        </div>
      )}
    </SettingsTile>
  );
}

function KeyValueList({ title, addLabel, rows, onChange }) {
  return (
    <div className="space-y-3">
      <h4 className="text-sm font-medium">{title}</h4>
      {rows.length === 0 && <p className="text-sm text-muted-foreground">None.</p>}
      {rows.map((r, i) => (
        <div key={i} className="grid grid-cols-1 sm:grid-cols-[1fr_1.5fr_auto] gap-3 items-start">
          <Input
            aria-label={`${title} key ${i + 1}`}
            value={r.key}
            placeholder="key"
            onChange={(e) => onChange((rs) => rs.map((x, idx) => (idx === i ? { ...x, key: e.target.value } : x)))}
          />
          <Input
            aria-label={`${title} value ${i + 1}`}
            value={r.value}
            placeholder="value"
            onChange={(e) => onChange((rs) => rs.map((x, idx) => (idx === i ? { ...x, value: e.target.value } : x)))}
          />
          <Button
            variant="ghost"
            size="icon"
            title="Remove"
            onClick={() => onChange((rs) => rs.filter((_, idx) => idx !== i))}
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ))}
      <Button variant="secondary" onClick={() => onChange((rs) => [...rs, { key: "", value: "" }])}>
        <Plus className="h-4 w-4" /> {addLabel}
      </Button>
    </div>
  );
}

function AgentImagesTile() {
  const [rows, setRows] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getAgentDefaults()
      .then(setRows)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function updateRow(agentType, field, value) {
    setJustSaved(false);
    setRows((rs) => rs.map((r) => (r.agentType === agentType ? { ...r, [field]: value } : r)));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      await api.setAgentDefaults(
        rows.map((r) => ({ agentType: r.agentType, repository: r.repository.trim(), tag: r.tag.trim() }))
      );
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Agent images"
      description="Default image repository/tag per agent type, used whenever the create-instance form's Image fields are left blank for that agent. Pre-defined out of the box; override here if you publish your own builds. Doesn't affect instances already created."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <Table>
          <Thead>
            <Tr>
              <Th>Agent</Th>
              <Th>Repository</Th>
              <Th>Tag</Th>
            </Tr>
          </Thead>
          <Tbody>
            {rows.map((r) => (
              <Tr key={r.agentType}>
                <Td className="font-medium whitespace-nowrap">{r.displayName}</Td>
                <Td>
                  <Input value={r.repository} onChange={(e) => updateRow(r.agentType, "repository", e.target.value)} />
                </Td>
                <Td>
                  <Input value={r.tag} onChange={(e) => updateRow(r.agentType, "tag", e.target.value)} />
                </Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}
    </SettingsTile>
  );
}

// Sibling of AgentImagesTile, same per-agentType row shape, just sizing
// instead of the image -- CPU is request-only, memory gets both request
// and limit (no CPU limit field), matching the asymmetry the chart's own
// main-container `resources` block and AgentResourceDefault already have.
function AgentResourcesTile() {
  const [rows, setRows] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getAgentResourceDefaults()
      .then(setRows)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function updateRow(agentType, field, value) {
    setJustSaved(false);
    setRows((rs) => rs.map((r) => (r.agentType === agentType ? { ...r, [field]: value } : r)));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      await api.setAgentResourceDefaults(
        rows.map((r) => ({
          agentType: r.agentType,
          requestsCpu: r.requestsCpu.trim(),
          requestsMemory: r.requestsMemory.trim(),
          limitsMemory: r.limitsMemory.trim(),
        }))
      );
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Agent resources"
      description="Default CPU/memory per agent type for the main agent container, used whenever a new instance doesn't override them itself. Doesn't affect instances already created."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <Table>
          <Thead>
            <Tr>
              <Th>Agent</Th>
              <Th>CPU request</Th>
              <Th>Memory request</Th>
              <Th>Memory limit</Th>
            </Tr>
          </Thead>
          <Tbody>
            {rows.map((r) => (
              <Tr key={r.agentType}>
                <Td className="font-medium whitespace-nowrap">{r.displayName}</Td>
                <Td>
                  <Input value={r.requestsCpu} onChange={(e) => updateRow(r.agentType, "requestsCpu", e.target.value)} />
                </Td>
                <Td>
                  <Input
                    value={r.requestsMemory}
                    onChange={(e) => updateRow(r.agentType, "requestsMemory", e.target.value)}
                  />
                </Td>
                <Td>
                  <Input
                    value={r.limitsMemory}
                    onChange={(e) => updateRow(r.agentType, "limitsMemory", e.target.value)}
                  />
                </Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}
    </SettingsTile>
  );
}

// Rows carry a `modelsText` scratch field (the Textarea's raw, not-yet-
// split value) alongside the `models` array the API actually returns --
// same reasoning InstanceDialog.jsx's llmModels form field has for
// storing the newline-joined text instead of the array directly, just
// kept as a sibling field here since each row also needs name/baseUrl.
function LLMEndpointsTile() {
  const [endpoints, setEndpoints] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getLLMEndpoints()
      .then(setEndpoints)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function update(i, field, value) {
    setJustSaved(false);
    setEndpoints((rows) => rows.map((r, idx) => (idx === i ? { ...r, [field]: value } : r)));
  }

  function addRow() {
    setJustSaved(false);
    setEndpoints((rows) => [...rows, { name: "", baseUrl: "", models: [] }]);
  }

  function removeRow(i) {
    setJustSaved(false);
    setEndpoints((rows) => rows.filter((_, idx) => idx !== i));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setLLMEndpoints(
        endpoints.map((e) => ({
          name: e.name.trim(),
          baseUrl: e.baseUrl.trim(),
          models: (e.modelsText ?? (e.models || []).join("\n"))
            .split("\n")
            .map((m) => m.trim())
            .filter(Boolean),
        }))
      );
      setEndpoints(saved);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="LLM gateway endpoints"
      description="Named LLM gateways (LiteLLM, or any OpenAI-/Anthropic-API-compatible proxy) admins pre-configure here so they show up as a dropdown in the create-instance form, instead of every admin typing a Base URL and model list by hand each time. The API key itself is never stored here -- it still reaches each instance as an attached env credential, named LLM_API_KEY for opencode and Codex, or ANTHROPIC_API_KEY for Claude."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-4">
          {endpoints.length === 0 && <p className="text-sm text-muted-foreground">No endpoints configured yet.</p>}
          {endpoints.map((e, i) => (
            <div
              key={i}
              className="grid grid-cols-1 sm:grid-cols-[1fr_1.5fr_1.5fr_auto] gap-3 items-start border-b border-border pb-4 last:border-b-0 last:pb-0"
            >
              <Field label="Name">
                <Input value={e.name} onChange={(ev) => update(i, "name", ev.target.value)} placeholder="team-proxy" />
              </Field>
              <Field label="Base URL">
                <Input
                  value={e.baseUrl}
                  onChange={(ev) => update(i, "baseUrl", ev.target.value)}
                  placeholder="https://llm-gateway.example.com/v1"
                />
              </Field>
              <Field label="Models" hint="one per line -- opencode only; Claude uses the first as ANTHROPIC_MODEL">
                <Textarea
                  rows={2}
                  value={e.modelsText ?? (e.models || []).join("\n")}
                  onChange={(ev) => update(i, "modelsText", ev.target.value)}
                  placeholder={"gpt-4o\nclaude-sonnet-5"}
                />
              </Field>
              <Button variant="ghost" size="icon" className="mt-6" onClick={() => removeRow(i)} title="Remove endpoint">
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
          <Button variant="secondary" onClick={addRow}>
            <Plus className="h-4 w-4" /> Add endpoint
          </Button>
        </div>
      )}
    </SettingsTile>
  );
}

// UserFieldGatingTile: controls which instance fields non-admin users
// may set (issue #228). Three checkboxes, allowed runtime classes
// (multi-select from GET /api/runtime-classes), and default runtime class
// (select including "cluster default").
const CLUSTER_DEFAULT_RC = "__cluster_default__";

function UserFieldGatingTile() {
  const [allowHostnameOverrides, setAllowHostnameOverrides] = useState(false);
  const [allowBuildkit, setAllowBuildkit] = useState(false);
  const [allowK8sSandbox, setAllowK8sSandbox] = useState(false);
  const [allowedRuntimeClasses, setAllowedRuntimeClasses] = useState([]);
  const [defaultRuntimeClass, setDefaultRuntimeClass] = useState(CLUSTER_DEFAULT_RC);
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    Promise.all([
      api.getUserFieldGatingSettings().catch(() => ({})),
      api.listRuntimeClasses().catch(() => []),
    ]).then(([settings, rcs]) => {
      setAllowHostnameOverrides(!!settings.allowHostnameOverrides);
      setAllowBuildkit(!!settings.allowBuildkit);
      setAllowK8sSandbox(!!settings.allowK8sSandbox);
      setAllowedRuntimeClasses(settings.allowedRuntimeClasses || []);
      setDefaultRuntimeClass(settings.defaultRuntimeClass || CLUSTER_DEFAULT_RC);
      setRuntimeClasses(rcs);
    })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setUserFieldGatingSettings({
        allowHostnameOverrides,
        allowBuildkit,
        allowK8sSandbox,
        allowedRuntimeClasses,
        defaultRuntimeClass: defaultRuntimeClass === CLUSTER_DEFAULT_RC ? "" : defaultRuntimeClass,
      });
      setAllowHostnameOverrides(!!saved.allowHostnameOverrides);
      setAllowBuildkit(!!saved.allowBuildkit);
      setAllowK8sSandbox(!!saved.allowK8sSandbox);
      setAllowedRuntimeClasses(saved.allowedRuntimeClasses || []);
      setDefaultRuntimeClass(saved.defaultRuntimeClass || CLUSTER_DEFAULT_RC);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  function toggleRuntimeClass(name) {
    setJustSaved(false);
    setAllowedRuntimeClasses((rcs) =>
      rcs.includes(name) ? rcs.filter((r) => r !== name) : [...rcs, name]
    );
  }

  return (
    <SettingsTile
      title="User field gating"
      description="Controls which instance fields non-admin users may set. By default all are gated: non-admins can only use cluster defaults and de-escalate (turn off buildkit or sandbox on an existing instance). In auth.mode=none everyone is admin, so gating has no effect."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-5 max-w-lg">
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={allowHostnameOverrides} onCheckedChange={(v) => { setJustSaved(false); setAllowHostnameOverrides(v === true); }} />
              Allow hostname overrides
            </label>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={allowBuildkit} onCheckedChange={(v) => { setJustSaved(false); setAllowBuildkit(v === true); }} />
              Allow buildkit
            </label>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={allowK8sSandbox} onCheckedChange={(v) => { setJustSaved(false); setAllowK8sSandbox(v === true); }} />
              Allow Kubernetes sandbox
            </label>
          </div>

          <div>
            <Field label="Allowed runtime classes" hint="Runtime classes non-admins may set. Empty means only the default below is allowed.">
              <div className="space-y-1 mt-1">
                {runtimeClasses.length === 0 && (
                  <p className="text-xs text-muted-foreground">No runtime classes available on this cluster.</p>
                )}
                {runtimeClasses.map((rc) => (
                  <label key={rc.name} className="flex items-center gap-2 text-sm">
                    <Checkbox
                      checked={allowedRuntimeClasses.includes(rc.name)}
                      onCheckedChange={() => toggleRuntimeClass(rc.name)}
                    />
                    {rc.name} ({rc.handler})
                  </label>
                ))}
              </div>
            </Field>
          </div>

          <div className="max-w-sm">
            <Field label="Default runtime class" hint="Applied to new instances when runtimeClassName is not set. Applies to all callers, including admins.">
              <Select value={defaultRuntimeClass} onValueChange={(v) => { setJustSaved(false); setDefaultRuntimeClass(v); }}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={CLUSTER_DEFAULT_RC}>— cluster default —</SelectItem>
                  {runtimeClasses.map((rc) => (
                    <SelectItem key={rc.name} value={rc.name}>
                      {rc.name} ({rc.handler})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
        </div>
      )}
    </SettingsTile>
  );
}
