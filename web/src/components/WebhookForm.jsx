import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Plus, Trash2, ChevronDown, ChevronUp, Loader2, Sparkles } from "lucide-react";
import { Card } from "./ui/card";
import { Input, Textarea } from "./ui/input";
import { Field } from "./ui/label";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Badge } from "./ui/badge";
import { WebhookSecretDialog } from "./WebhookSecretDialog";

import { api } from "../lib/api";
import { WEBHOOK_PRESETS } from "../lib/webhookPresets";
import { cn } from "../lib/utils";
import { addWebhookAuthorFilter, nextWebhookVariableName, renameWebhookVariable, webhookVariablesForAPI, shouldRunWebhookPreview, shouldShowWebhookLoading, webhookFormToSpec, webhookToForm } from "../lib/webhookForm";

const AUTH_TYPES = [
  { value: "hmac-sha256", label: "HMAC-SHA256" },
  { value: "standard-webhooks", label: "Standard Webhooks" },
  { value: "token", label: "Token" },
];

const VAR_TYPES = [
  { value: "number", label: "Number" },
  { value: "choice", label: "Choice" },
  { value: "pattern", label: "Pattern" },
];

const TARGET_TYPES = [
  { value: "agent", label: "Task on a persistent agent" },
  { value: "template", label: "New agent from template" },
];

const EMPTY_FILTER = { header: "", path: "", in: [], notIn: [] };
const EMPTY_VARIABLE = { path: "", type: "number", values: [], pattern: "", default: "" };

function OptionSelect({ value, onChange, options }) {
  return (
    <select className="h-9 w-full rounded-md border border-border bg-transparent px-3 py-1 text-sm" value={value} onChange={(event) => onChange(event.target.value)}>
      {options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
    </select>
  );
}

function emptySpec() {
  return {
    name: "",
    description: "",
    enabled: true,
    auth: { type: "hmac-sha256", header: "", prefix: "", encoding: "hex" },
    filters: [],
    variables: {},
    prompt: "",
    repositories: [],
    target: { agent: { id: "", timeoutSeconds: 3600 } },
    duplicates: null,
    maxPerHour: 20,
  };
}

export function WebhookForm({ webhookId, user, onNavigate, onCreated }) {
  const isNew = webhookId === "new";
  const [spec, setSpec] = useState(emptySpec());
  const [loading, setLoading] = useState(isNew);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [secret, setSecret] = useState(null);
  const [secretWebhookId, setSecretWebhookId] = useState("");
  const [preset, setPreset] = useState(null);
  const [agents, setAgents] = useState([]);
  const [templates, setTemplates] = useState([]);
  const [targetType, setTargetType] = useState("agent");
  const [repoUrl, setRepoUrl] = useState("");
  const [secretMode, setSecretMode] = useState("generate"); // "generate" | "paste"
  const [pasteSecret, setPasteSecret] = useState("");

  // Try it state
  const [tryItPayload, setTryItPayload] = useState("");
  const [tryItHeaders, setTryItHeaders] = useState("{}");
  const [tryItResult, setTryItResult] = useState(null);
  const [tryItLoading, setTryItLoading] = useState(false);
  const [tryItError, setTryItError] = useState("");

  const previewTimerRef = useRef(null);

  const loadExisting = useCallback(async () => {
    try {
      const wh = await api.getWebhook(webhookId);
      const { spec: s, targetType: loadedTargetType, secretMode: loadedSecretMode } = webhookToForm(wh);
      setSpec(s);
      setSecretMode(loadedSecretMode);
      setTargetType(loadedTargetType);
    } catch (err) {
      setError(`Failed to load webhook: ${err.message}`);
    } finally {
      setLoading(false);
    }
  }, [webhookId]);

  useEffect(() => {
    if (isNew) return;
    loadExisting();
  }, [isNew, loadExisting]);

  useEffect(() => {
    api.listInstances().then(setAgents).catch(() => {});
    api.listTemplates().then(setTemplates).catch(() => {});
  }, []);

  const applyPreset = useCallback((key) => {
    const p = WEBHOOK_PRESETS[key];
    if (!p) return;
    setPreset(key);
    setSpec((prev) => ({
      ...prev,
      auth: { ...p.auth },
      duplicates: p.duplicates ? { ...p.duplicates } : null,
      filters: p.filters.map((f) => ({ ...f })),
      variables: Object.fromEntries(
        Object.entries(p.variables).map(([k, v]) => [k, { ...v }])
      ),
      prompt: p.prompt,
    }));
    if (p.samples) {
      const firstKey = Object.keys(p.samples)[0];
      setTryItPayload(JSON.stringify(p.samples[firstKey], null, 2));
    }
  }, []);

  const updateField = useCallback((field, value) => {
    setSpec((prev) => ({ ...prev, [field]: value }));
  }, []);

  const updateAuth = useCallback((field, value) => {
    setSpec((prev) => ({ ...prev, auth: { ...prev.auth, [field]: value } }));
  }, []);

  const addFilter = useCallback(() => {
    setSpec((prev) => ({ ...prev, filters: [...prev.filters, { ...EMPTY_FILTER }] }));
  }, []);

  const updateFilter = useCallback((idx, field, value) => {
    setSpec((prev) => {
      const filters = [...prev.filters];
      filters[idx] = { ...filters[idx], [field]: value };
      return { ...prev, filters };
    });
  }, []);

  const removeFilter = useCallback((idx) => {
    setSpec((prev) => ({ ...prev, filters: prev.filters.filter((_, i) => i !== idx) }));
  }, []);

  const addVariable = useCallback(() => {
    setSpec((prev) => {
      const name = nextWebhookVariableName(prev.variables);
      const vars = { ...prev.variables, [name]: { ...EMPTY_VARIABLE } };
      return { ...prev, variables: vars };
    });
  }, []);

  // Renaming re-keys the variable (the spec's map is keyed by name), so the
  // name input commits on blur or Enter rather than on every keystroke.
  const renameVariable = useCallback((oldName, newName) => {
    const result = renameWebhookVariable(spec, oldName, newName);
    if (result.spec && result.spec !== spec) setSpec(result.spec);
    return result.error;
  }, [spec]);

  const updateVariable = useCallback((name, field, value) => {
    setSpec((prev) => {
      const vars = { ...prev.variables, [name]: { ...prev.variables[name], [field]: value } };
      return { ...prev, variables: vars };
    });
  }, []);

  const removeVariable = useCallback((name) => {
    setSpec((prev) => {
      const vars = { ...prev.variables };
      delete vars[name];
      return { ...prev, variables: vars };
    });
  }, []);

  const setTarget = useCallback((type, id) => {
    setTargetType(type);
    if (type === "agent") {
      setSpec((prev) => ({
        ...prev,
        target: { agent: { id, timeoutSeconds: prev.target.agent?.timeoutSeconds || 3600 } },
      }));
    } else {
      setSpec((prev) => ({
        ...prev,
        target: {
          template: {
            id,
            parameters: prev.target.template?.parameters || {},
            maxRunning: prev.target.template?.maxRunning || 3,
            timeoutSeconds: prev.target.template?.timeoutSeconds || 3600,
            deleteFinishedAfter: prev.target.template?.deleteFinishedAfter || "24h",
          },
        },
      }));
    }
  }, []);

  const addRepo = useCallback(() => {
    if (!repoUrl.trim()) return;
    setSpec((prev) => ({
      ...prev,
      repositories: [...prev.repositories, { url: repoUrl.trim(), branch: "" }],
    }));
    setRepoUrl("");
  }, [repoUrl]);

  const removeRepo = useCallback((idx) => {
    setSpec((prev) => ({
      ...prev,
      repositories: prev.repositories.filter((_, i) => i !== idx),
    }));
  }, []);

  const runPreview = useCallback(async () => {
    if (!shouldRunWebhookPreview(isNew, preset)) return;
    setTryItLoading(true);
    setTryItError("");
    setTryItResult(null);
    try {
      let payload;
      try {
        payload = JSON.parse(tryItPayload || "{}");
      } catch {
        setTryItError("Invalid JSON payload");
        setTryItLoading(false);
        return;
      }
      let headers = {};
      try {
        headers = JSON.parse(tryItHeaders || "{}");
      } catch {
        setTryItError("Invalid JSON headers");
        setTryItLoading(false);
        return;
      }
      const result = await api.previewWebhook({
        spec: {
          name: spec.name || "test",
          enabled: true,
          auth: spec.auth,
          filters: spec.filters,
          variables: webhookVariablesForAPI(spec.variables),
          prompt: spec.prompt,
          target: spec.target,
          duplicates: spec.duplicates,
          maxPerHour: spec.maxPerHour || 20,
        },
        headers,
        payload,
      });
      setTryItResult(result);
    } catch (err) {
      setTryItError(err.message);
    } finally {
      setTryItLoading(false);
    }
  }, [isNew, preset, tryItPayload, tryItHeaders, spec]);

  // Debounced preview
  useEffect(() => {
    if (previewTimerRef.current) clearTimeout(previewTimerRef.current);
    previewTimerRef.current = setTimeout(runPreview, 500);
    return () => {
      if (previewTimerRef.current) clearTimeout(previewTimerRef.current);
    };
  }, [runPreview]);

  const handleSave = async () => {
    setSaving(true);
    setError("");
    try {
      const payload = webhookFormToSpec(spec, secretMode, pasteSecret);
      let result;
      if (isNew) {
        result = await api.createWebhook(payload);
        if (result.secret) {
          setSecret(result.secret);
          setSecretWebhookId(result.id);
        }
        onNavigate({ type: "webhook-detail", id: result.id });
        onCreated?.(result);
      } else {
        result = await api.updateWebhook(webhookId, payload);
        if (result.secret) {
          setSecret(result.secret);
          setSecretWebhookId(webhookId);
        }
        onNavigate({ type: "webhooks" });
      }
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  };

  if (shouldShowWebhookLoading(isNew, loading)) return <div className="text-muted-foreground">Loading…</div>;

  // Preset selection step (new webhooks only)
  if (isNew && !preset) {
    return (
      <div className="max-w-2xl">
        <h2 className="text-xl font-semibold mb-1">New webhook</h2>
        <p className="text-muted-foreground text-sm mb-6">Choose what should start your agents.</p>
        <div className="grid grid-cols-2 gap-3">
          {Object.entries(WEBHOOK_PRESETS).map(([key, p]) => (
            <button
              key={key}
              onClick={() => applyPreset(key)}
              className="text-left border border-border rounded-xl p-5 hover:border-accent/50 hover:bg-muted/30 transition-colors"
            >
              <div className="font-semibold mb-1">{p.label}</div>
              <div className="text-sm text-muted-foreground">{p.description}</div>
            </button>
          ))}
        </div>
      </div>
    );
  }

  const warnings = [];
  if (spec.filters && !spec.filters.some((f) => {
    const p = (f.path || "").toLowerCase();
    return p.includes("sender.login") || p.includes("user.login") || p.includes("author") || p.includes("user.username");
  })) {
    warnings.push("No author filter is configured; requests from any sender matching the other filters can start work.");
  }

  const targetAgent = spec.target.agent;
  const targetTemplate = spec.target.template;

  return (
    <div className="grid grid-cols-1 xl:grid-cols-2 gap-6">
      {/* Form column */}
      <div className="space-y-6">
        <div className="flex items-center gap-3">
          <h2 className="text-xl font-semibold">{isNew ? "New webhook" : `Edit: ${spec.name}`}</h2>
        </div>

        {error && (
          <div className="p-3 rounded-lg border border-red-900/50 bg-red-950/30 text-red-300 text-sm">{error}</div>
        )}

        {warnings.map((w, i) => (
          <div key={i} className="p-3 rounded-lg border border-amber-900/50 bg-amber-950/30 text-amber-300 text-sm flex items-center justify-between gap-3">
            <span>{w}</span>
            <Button type="button" size="sm" variant="outline" onClick={() => setSpec((prev) => ({ ...prev, filters: addWebhookAuthorFilter(prev.filters || [], preset, WEBHOOK_PRESETS) }))}>Add author filter</Button>
          </div>
        ))}

        {/* Name */}
        <Field label="Name">
          <Input
            value={spec.name}
            onChange={(e) => updateField("name", e.target.value)}
            placeholder="issue-review"
            maxLength={54}
          />
          <div className="text-xs text-muted-foreground mt-1">Lowercase letters, digits and dashes. Max 54 characters.</div>
        </Field>

        <Field label="Description">
          <Input
            value={spec.description}
            onChange={(e) => updateField("description", e.target.value)}
            placeholder="Starts an agent when I label an issue"
          />
        </Field>

        {/* Sender (Auth) */}
        <div className="border border-border rounded-xl p-4">
          <h3 className="font-semibold text-sm mb-3">Sender</h3>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Auth type">
              <OptionSelect value={spec.auth.type} onChange={(v) => updateAuth("type", v)} options={AUTH_TYPES} />
            </Field>
            {spec.auth.type !== "standard-webhooks" && (
              <Field label="Header">
                <Input
                  value={spec.auth.header}
                  onChange={(e) => updateAuth("header", e.target.value)}
                  placeholder="X-Hub-Signature-256"
                />
              </Field>
            )}
            {spec.auth.type === "token" && (
              <Field label="Prefix">
                <Input
                  value={spec.auth.prefix}
                  onChange={(e) => updateAuth("prefix", e.target.value)}
                  placeholder="Bearer "
                />
              </Field>
            )}
            {spec.auth.type === "hmac-sha256" && (
              <Field label="Encoding">
                <OptionSelect value={spec.auth.encoding || "hex"} onChange={(v) => updateAuth("encoding", v)} options={[{ value: "hex", label: "Hex" }, { value: "base64", label: "Base64" }]} />
              </Field>
            )}
          </div>

          {/* Secret */}
          <div className="mt-3">
            <div className="flex gap-2 mb-2">
              <Button
                variant={secretMode === "generate" ? "default" : "outline"}
                size="sm"
                onClick={() => setSecretMode("generate")}
              >
                Generate
              </Button>
              <Button
                variant={secretMode === "paste" ? "default" : "outline"}
                size="sm"
                onClick={() => setSecretMode("paste")}
              >
                Paste
              </Button>
            </div>
            {secretMode === "paste" && (
              <Input
                type="password"
                value={pasteSecret}
                onChange={(e) => setPasteSecret(e.target.value)}
                placeholder="Paste the secret…"
              />
            )}
          </div>
        </div>

        {/* Filters */}
        <div className="border border-border rounded-xl p-4">
          <div className="flex items-center justify-between mb-3">
            <h3 className="font-semibold text-sm">Filters</h3>
            <Button variant="outline" size="sm" onClick={addFilter}>
              <Plus className="h-3.5 w-3.5" /> Add
            </Button>
          </div>
          {spec.filters.map((f, i) => (
            <div key={i} className="flex gap-2 mb-2 items-start">
              <div className="flex-1 grid grid-cols-2 gap-2">
                <Input
                  placeholder="Header or path"
                  value={f.header || f.path}
                  onChange={(e) => {
                    const v = e.target.value;
                    updateFilter(i, f.header ? "header" : "path", v);
                  }}
                />
                <div className="flex gap-1">
                  <Input
                    placeholder="in: values"
                    value={(f.in || []).join(", ")}
                    onChange={(e) => updateFilter(i, "in", e.target.value.split(",").map(s => s.trim()).filter(Boolean))}
                  />
                </div>
              </div>
              <Button variant="ghost" size="sm" onClick={() => removeFilter(i)} className="text-muted-foreground">
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
          {spec.filters.length === 0 && <div className="text-sm text-muted-foreground">No filters — all authenticated requests will pass through.</div>}
        </div>

        {/* Variables */}
        <div className="border border-border rounded-xl p-4">
          <div className="flex items-center justify-between mb-3">
            <h3 className="font-semibold text-sm">Variables</h3>
            <Button variant="outline" size="sm" onClick={addVariable}>
              <Plus className="h-3.5 w-3.5" /> Add
            </Button>
          </div>
          {Object.entries(spec.variables).map(([name, v]) => (
            <div key={name} className="mb-3 grid min-w-0 grid-cols-1 items-start gap-2 sm:grid-cols-[minmax(0,1fr)_auto]">
              <div className="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-3">
                <VariableNameInput name={name} onRename={renameVariable} />
                <Input
                  placeholder="Path"
                  value={v.path}
                  onChange={(e) => updateVariable(name, "path", e.target.value)}
                />
                <OptionSelect value={v.type} onChange={(val) => updateVariable(name, "type", val)} options={VAR_TYPES} />
              </div>
              {v.type === "choice" && (
                <Input
                  className="min-w-0 sm:col-start-1"
                  placeholder="Allowed values"
                  value={(v.values || []).join(", ")}
                  onChange={(e) => updateVariable(name, "values", e.target.value.split(",").map(s => s.trim()).filter(Boolean))}
                />
              )}
              {v.type === "pattern" && (
                <Input
                  className="min-w-0 sm:col-start-1"
                  placeholder="Regex pattern"
                  value={v.pattern}
                  onChange={(e) => updateVariable(name, "pattern", e.target.value)}
                />
              )}
              <Button variant="ghost" size="sm" onClick={() => removeVariable(name)} className="text-muted-foreground sm:row-start-1 sm:col-start-2">
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
        </div>

        {/* Prompt */}
        <Field label="Prompt">
          <Textarea
            value={spec.prompt}
            onChange={(e) => updateField("prompt", e.target.value)}
            placeholder="Investigate issue #{{issue}}…"
            rows={4}
          />
        </Field>

        {/* Target */}
        <div className="border border-border rounded-xl p-4">
          <h3 className="font-semibold text-sm mb-3">Runs</h3>
          <div className="flex gap-2 mb-3">
            {TARGET_TYPES.map((t) => (
              <Button
                key={t.value}
                variant={targetType === t.value ? "default" : "outline"}
                size="sm"
                onClick={() => setTarget(t.value, "")}
              >
                {t.label}
              </Button>
            ))}
          </div>

          {targetType === "agent" && (
            <Field label="Agent">
              <OptionSelect
                value={targetAgent?.id || ""}
                onChange={(v) => setTarget("agent", v)}
                options={[{ value: "", label: "Select an agent…" }, ...agents.map((a) => ({ value: a.spec.id, label: a.spec.name }))]}
              />
            </Field>
          )}

          {targetType === "template" && (
            <Field label="Template">
              <OptionSelect
                value={targetTemplate?.id || ""}
                onChange={(v) => setTarget("template", v)}
                options={[{ value: "", label: "Select a template…" }, ...templates.map((t) => ({ value: t.id, label: t.name }))]}
              />
            </Field>
          )}
        </div>

        {/* Limits */}
        <div className="border border-border rounded-xl p-4">
          <h3 className="font-semibold text-sm mb-3">Limits</h3>
          <Field label="Max per hour">
            <Input
              type="number"
              min={1}
              max={120}
              value={spec.maxPerHour}
              onChange={(e) => updateField("maxPerHour", parseInt(e.target.value) || 20)}
            />
          </Field>
        </div>

        {/* Duplicates */}
        {spec.duplicates && (
          <div className="border border-border rounded-xl p-4">
            <h3 className="font-semibold text-sm mb-2">Duplicate prevention</h3>
            <div className="text-sm text-muted-foreground">
              {spec.duplicates.header
                ? `Header: ${spec.duplicates.header}, window: ${spec.duplicates.window}`
                : `Path: ${spec.duplicates.path}, window: ${spec.duplicates.window}`}
            </div>
          </div>
        )}

        <div className="flex gap-3">
          <Button onClick={handleSave} disabled={saving || !spec.name}>
            {saving && <Loader2 className="h-4 w-4 animate-spin" />}
            {isNew ? "Create" : "Save"}
          </Button>
          <Button variant="outline" onClick={() => onNavigate({ type: "webhooks" })}>
            Cancel
          </Button>
        </div>
      </div>

      {/* Try it panel */}
      <div className="space-y-4">
        <h3 className="font-semibold text-sm flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-accent" /> Try it
        </h3>

        <Field label="Sample payload">
          <Textarea
            value={tryItPayload}
            onChange={(e) => setTryItPayload(e.target.value)}
            rows={8}
            className="font-mono text-xs"
            placeholder='{"action": "labeled", "issue": {"number": 42}}'
          />
        </Field>

        <Field label="Headers (JSON)">
          <Textarea
            value={tryItHeaders}
            onChange={(e) => setTryItHeaders(e.target.value)}
            rows={3}
            className="font-mono text-xs"
            placeholder='{"X-GitHub-Event": "issues"}'
          />
        </Field>

        {tryItLoading && (
          <div className="text-sm text-muted-foreground flex items-center gap-2">
            <Loader2 className="h-3.5 w-3.5 animate-spin" /> Evaluating…
          </div>
        )}

        {tryItError && (
          <div className="p-3 rounded-lg border border-red-900/50 bg-red-950/30 text-red-300 text-sm">{tryItError}</div>
        )}

        {tryItResult && (
          <div className="space-y-3">
            <div className={cn(
              "p-3 rounded-lg border text-sm",
              tryItResult.matched
                ? "border-emerald-900/50 bg-emerald-950/30 text-emerald-300"
                : "border-amber-900/50 bg-amber-950/30 text-amber-300"
            )}>
              {tryItResult.matched ? "All filters matched ✓" : "Filters did not match"}
            </div>

            {tryItResult.outcomes && (
              <div>
                <div className="text-xs font-medium text-muted-foreground mb-1">Filter results</div>
                {tryItResult.outcomes.map((o, i) => (
                  <div key={i} className="text-xs font-mono text-muted-foreground">
                    Filter {o.index}: {o.matched ? "✓" : "✗"} {o.reason}
                    {o.value && ` (${o.value})`}
                  </div>
                ))}
              </div>
            )}

            {tryItResult.values && (
              <div>
                <div className="text-xs font-medium text-muted-foreground mb-1">Variables</div>
                <div className="text-xs font-mono text-muted-foreground">
                  {Object.entries(tryItResult.values).map(([k, v]) => `${k} = ${v}`).join(", ")}
                </div>
              </div>
            )}

            {tryItResult.prompt && (
              <div>
                <div className="text-xs font-medium text-muted-foreground mb-1">The agent gets</div>
                <pre className="text-xs bg-muted/30 border border-border rounded-lg p-3 whitespace-pre-wrap max-h-48 overflow-auto">
                  {tryItResult.prompt}
                </pre>
              </div>
            )}

            {tryItResult.warnings && tryItResult.warnings.length > 0 && (
              <div className="text-xs text-amber-400">
                {tryItResult.warnings.join(" ")}
              </div>
            )}
          </div>
        )}
      </div>
      {secret && (
      <WebhookSecretDialog
        secret={secret}
        webhookId={secretWebhookId}
        onClose={() => setSecret(null)}
      />
    )}
    </div>
  );
}

function VariableNameInput({ name, onRename }) {
  const [draft, setDraft] = useState(name);
  const [error, setError] = useState("");
  useEffect(() => { setDraft(name); setError(""); }, [name]);
  const commit = () => {
    if (draft === name) return;
    const err = onRename(name, draft);
    if (err) setError(err);
  };
  return (
    <div className="min-w-0">
      <Input
        aria-label="Variable name"
        placeholder="Name"
        value={draft}
        onChange={(e) => { setDraft(e.target.value); setError(""); }}
        onBlur={commit}
        onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); commit(); } }}
        className={cn(error && "border-destructive")}
      />
      {error && <p className="mt-1 text-xs text-destructive">{error}</p>}
    </div>
  );
}
