import React, { useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { SettingsTile } from "./ui/settings-tile";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Field } from "./ui/label";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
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
        <ToolsImageTile />
        <DomainTile />
        <StorageClassTile />
        <K8sSandboxTile />
        <LiteLLMEndpointsTile />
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

// The shared toolbox (kubectl, helm, git, the claude CLI, ...) copied into
// every agent pod by an init container -- see
// agents/agent-tools/Dockerfile and templates/statefulset.yaml's
// agent-tools-copy initContainer. One fleet-wide image, not per-agentType
// like AgentImagesTile above, since both agent types share the same
// toolbox.
function ToolsImageTile() {
  const [repository, setRepository] = useState("");
  const [tag, setTag] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getToolsImageSettings()
      .then((s) => {
        setRepository(s.repository || "");
        setTag(s.tag || "");
      })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setToolsImageSettings({ repository: repository.trim(), tag: tag.trim() });
      setRepository(saved.repository || "");
      setTag(saved.tag || "");
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Agent tools image"
      description="A shared toolbox (kubectl, helm, git, the Claude CLI, ...) copied into every agent pod by an init container, so the agent container itself can stay the unmodified upstream vendor image instead of a custom-built wrapper. Used by both agent types. Override here if you publish your own build of agents/agent-tools/Dockerfile. Doesn't affect instances already created."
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
        <div className="grid grid-cols-2 gap-4 max-w-xl">
          <Field label="Repository">
            <Input
              value={repository}
              onChange={(e) => {
                setJustSaved(false);
                setRepository(e.target.value);
              }}
            />
          </Field>
          <Field label="Tag">
            <Input
              value={tag}
              onChange={(e) => {
                setJustSaved(false);
                setTag(e.target.value);
              }}
            />
          </Field>
        </div>
      )}
    </SettingsTile>
  );
}

function K8sSandboxTile() {
  const [settings, setSettings] = useState(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getK8sSandboxSettings()
      .then(setSettings)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function update(field, value) {
    setJustSaved(false);
    setSettings((s) => ({ ...s, [field]: value }));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setK8sSandboxSettings(settings);
      setSettings(saved);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Kubernetes sandbox"
      description="Ceiling applied to every instance's optional Kubernetes sandbox namespace (admin access to a separate namespace, for deploying/testing manifests -- see the create-instance form). One ceiling for all of them, same as Storage above. Changes reach already-enabled sandboxes too, on their instance's next edit -- unlike a StorageClass, a ResourceQuota isn't locked in at creation."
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
      {loading || !settings ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-4">
          <div className="grid grid-cols-2 sm:grid-cols-3 gap-4">
            <Field label="Max pods">
              <Input value={settings.quotaMaxPods} onChange={(e) => update("quotaMaxPods", e.target.value)} />
            </Field>
            <Field label="Max PVCs">
              <Input value={settings.quotaMaxPvcs} onChange={(e) => update("quotaMaxPvcs", e.target.value)} />
            </Field>
            <Field label="CPU requests">
              <Input value={settings.quotaCpuRequests} onChange={(e) => update("quotaCpuRequests", e.target.value)} />
            </Field>
            <Field label="Memory requests">
              <Input
                value={settings.quotaMemoryRequests}
                onChange={(e) => update("quotaMemoryRequests", e.target.value)}
              />
            </Field>
            <Field label="Memory limits">
              <Input value={settings.quotaMemoryLimits} onChange={(e) => update("quotaMemoryLimits", e.target.value)} />
            </Field>
            <Field label="Storage requests">
              <Input
                value={settings.quotaStorageRequests}
                onChange={(e) => update("quotaStorageRequests", e.target.value)}
              />
            </Field>
          </div>
          <label className="flex items-center gap-2 text-sm">
            <Checkbox
              checked={settings.autoDeleteNamespace}
              onCheckedChange={(v) => update("autoDeleteNamespace", v === true)}
            />
            Automatically delete the sandbox namespace (and everything deployed into it) when its instance is deleted
          </label>
        </div>
      )}
    </SettingsTile>
  );
}

// Rows carry a `modelsText` scratch field (the Textarea's raw, not-yet-
// split value) alongside the `models` array the API actually returns --
// same reasoning InstanceDialog.jsx's litellmModels form field has for
// storing the newline-joined text instead of the array directly, just
// kept as a sibling field here since each row also needs name/baseUrl.
function LiteLLMEndpointsTile() {
  const [endpoints, setEndpoints] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getLiteLLMEndpoints()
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
      const saved = await api.setLiteLLMEndpoints(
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
      title="LiteLLM endpoints"
      description="Named LLM gateways (LiteLLM, or any OpenAI-/Anthropic-API-compatible proxy) admins pre-configure here so they show up as a dropdown in the create-instance form, instead of every admin typing a Base URL and model list by hand each time. The API key itself is never stored here -- it still reaches each instance as an attached env credential, named LITELLM_API_KEY for opencode or ANTHROPIC_API_KEY for Claude."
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
                  placeholder="https://litellm.example.com/v1"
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
