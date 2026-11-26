import React, { useEffect, useMemo, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Field } from "../ui/label";
import { Textarea } from "../ui/input";
import { specToYaml, validateYaml, yamlToSpec } from "./yamlSpec.js";

const SECTIONS = [
  ["basics", "Basics"],
  ["compatibility", "Compatibility"],
  ["settings", "Instance settings"],
  ["fleetSettings", "Fleet settings"],
  ["secrets", "Generated secrets"],
  ["chart", "Helm chart"],
  ["namespace", "Capability namespace"],
  ["agent", "Agent side"],
];

function JsonValue({ value }) {
  if (value === undefined || value === null || value === "") return <span className="text-muted-foreground">None</span>;
  if (typeof value === "boolean") return <span>{value ? "Yes" : "No"}</span>;
  if (typeof value === "string" || typeof value === "number") return <span className="break-words">{String(value)}</span>;
  return <pre className="overflow-x-auto whitespace-pre-wrap break-words rounded-md bg-muted/40 p-3 font-mono text-xs">{JSON.stringify(value, null, 2)}</pre>;
}

function Section({ title, children, open = false }) {
  return (
    <details open={open} className="rounded-md border border-border">
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">{title}</summary>
      <div className="space-y-3 border-t border-border px-4 py-4">{children}</div>
    </details>
  );
}

function fieldRows(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return [];
  return Object.entries(value);
}

function FormField({ label, value, onChange, multiline = false, disabled = false }) {
  return (
    <Field label={label}>
      {multiline ? (
        <Textarea rows={3} value={value ?? ""} disabled={disabled} onChange={(event) => onChange(event.target.value)} />
      ) : (
        <input className="h-9 w-full rounded-md border border-border bg-transparent px-3 text-sm disabled:opacity-50" value={value ?? ""} disabled={disabled} onChange={(event) => onChange(event.target.value)} />
      )}
    </Field>
  );
}

function editableSection(section, onChange, disabled) {
  const update = (key, value) => onChange({ ...section, [key]: value });
  return Object.entries(section || {}).map(([key, value]) => {
    const scalar = value === null || ["string", "number", "boolean"].includes(typeof value);
    return (
      <FormField key={key} label={key} value={scalar ? value : JSON.stringify(value, null, 2)} disabled={disabled} multiline={!scalar} onChange={(next) => {
        if (!scalar) {
          try { update(key, JSON.parse(next)); } catch { update(key, next); }
        } else if (typeof value === "boolean") update(key, next === "true");
        else if (typeof value === "number") update(key, Number(next));
        else update(key, next);
      }} />
    );
  });
}

export function DefinitionTab({ id }) {
  const [capability, setCapability] = useState(null);
  const [draft, setDraft] = useState(null);
  const [yamlMode, setYamlMode] = useState(false);
  const [yamlText, setYamlText] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [validation, setValidation] = useState(null);
  const [validating, setValidating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const yamlError = useMemo(() => validateYaml(yamlText), [yamlText]);

  useEffect(() => {
    let current = true;
    setLoading(true);
    setError("");
    api.getCapability(id)
      .then((data) => {
        if (!current) return;
        setCapability(data);
        if (data.spec) {
          setDraft(data.spec);
          setYamlText(specToYaml(data.spec));
        }
      })
      .catch((err) => { if (current) setError(err.message); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [id]);

  if (loading) return <p className="py-5 text-sm text-muted-foreground">Loading definition…</p>;
  if (error) return <p className="text-sm text-destructive">Failed to load definition: {error}</p>;
  if (!capability) return null;

  const spec = draft || capability.spec || {};
  const basics = {
    id: capability.id,
    displayName: spec.displayName ?? capability.displayName,
    shortName: spec.shortName,
    category: spec.category ?? capability.category,
    hiveLabel: spec.hiveLabel ?? capability.hiveLabel,
    summary: spec.summary ?? capability.summary,
    description: spec.description ?? capability.description,
    requires: spec.requires ?? capability.requires,
  };
  const sections = {
    basics,
    compatibility: spec.compatibility ?? capability.compatibility,
    settings: spec.settings ?? capability.settings,
    fleetSettings: spec.fleetSettings ?? capability.fleetSettings,
    secrets: spec.secrets,
    chart: spec.chart,
    namespace: spec.namespace,
    agent: spec.agent,
  };
  const hasCompleteSpec = Boolean(capability.spec);

  function updateSpec(path, value) {
    setDraft((current) => {
      const next = { ...current };
      if (path.length === 1) next[path[0]] = value;
      else next[path[0]] = { ...next[path[0]], [path[1]]: value };
      setYamlText(specToYaml(next));
      return next;
    });
    setSaved(false);
    setValidation(null);
  }

  function updateSection(key, value) {
    setDraft((current) => {
      const next = { ...current, [key]: value };
      setYamlText(specToYaml(next));
      return next;
    });
    setSaved(false);
    setValidation(null);
  }

  function changeYaml(text) {
    setYamlText(text);
    setSaved(false);
    setValidation(null);
    const parsed = yamlToSpec(text);
    if (!parsed.error && parsed.spec && typeof parsed.spec === "object" && !Array.isArray(parsed.spec)) setDraft(parsed.spec);
  }

  async function dryRun() {
    setValidation(null);
    setValidating(true);
    try {
      if (yamlMode && yamlError) {
        setValidation({ valid: false, errors: [`line ${yamlError.line || "?"}${yamlError.column ? `, column ${yamlError.column}` : ""}: ${yamlError.message}`] });
        return;
      }
      const result = await api.validateCapabilityDefinition(id, { spec: draft });
      setValidation(result);
    } catch (err) {
      setValidation({ valid: false, errors: [err.message] });
    } finally {
      setValidating(false);
    }
  }

  async function save() {
    setError("");
    if (yamlError) {
      setError(`Invalid YAML${yamlError.line ? ` at line ${yamlError.line}` : ""}: ${yamlError.message}`);
      return;
    }
    setSaving(true);
    setSaved(false);
    try {
      const updated = await api.putCapabilityDefinition(id, { spec: draft });
      setCapability(updated);
      if (updated.spec) setDraft(updated.spec);
      setValidation(null);
      setSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-4">
      {!hasCompleteSpec && (
        <Card role="status" className="border-amber-500/40 bg-amber-500/10 p-4 text-sm text-amber-800 dark:text-amber-200">
          The capability detail API currently returns catalog fields, not the complete AgentCapability spec. Editing and saving are unavailable to avoid replacing definition fields that were not returned.
        </Card>
      )}
      <div className="flex items-center gap-3">
        <div className="inline-flex rounded-md border border-border p-0.5" aria-label="Definition editor mode">
          <Button type="button" size="sm" variant={!yamlMode ? "default" : "ghost"} onClick={() => setYamlMode(false)}>Form</Button>
          <Button type="button" size="sm" variant={yamlMode ? "default" : "ghost"} onClick={() => setYamlMode(true)}>YAML</Button>
        </div>
        <span className="text-xs text-muted-foreground">Form and YAML edit the same definition draft.</span>
      </div>
      {yamlMode ? (
        <Card className="space-y-2 p-4">
          <Textarea aria-label="Capability definition YAML" aria-invalid={!!yamlError} rows={24} spellCheck={false} className={`resize-y text-xs leading-5 ${yamlError ? "border-destructive" : ""}`} value={yamlText} disabled={!hasCompleteSpec} onChange={(event) => changeYaml(event.target.value)} />
          <p role={yamlError ? "alert" : "status"} className={`text-xs ${yamlError ? "text-destructive" : "text-muted-foreground"}`}>
            {yamlError ? `Invalid YAML${yamlError.line ? ` at line ${yamlError.line}${yamlError.column ? `, column ${yamlError.column}` : ""}` : ""}: ${yamlError.message}` : "Valid YAML"}
          </p>
        </Card>
      ) : (
        <Card className="space-y-3 p-4">
          {SECTIONS.map(([key, title], index) => {
            const value = sections[key];
            const rows = fieldRows(value);
            return (
              <Section key={key} title={title} open={index === 0}>
                {hasCompleteSpec ? key === "basics" ? (
                  <>
                    <FormField label="displayName" value={spec.displayName} disabled={!hasCompleteSpec} onChange={(next) => updateSpec(["displayName"], next)} />
                    <FormField label="shortName" value={spec.shortName} disabled={!hasCompleteSpec} onChange={(next) => updateSpec(["shortName"], next)} />
                    <FormField label="category" value={spec.category} disabled={!hasCompleteSpec} onChange={(next) => updateSpec(["category"], next)} />
                    <FormField label="hiveLabel" value={spec.hiveLabel} disabled={!hasCompleteSpec} onChange={(next) => updateSpec(["hiveLabel"], next)} />
                    <FormField label="summary" value={spec.summary} disabled={!hasCompleteSpec} multiline onChange={(next) => updateSpec(["summary"], next)} />
                    <FormField label="description" value={spec.description} disabled={!hasCompleteSpec} multiline onChange={(next) => updateSpec(["description"], next)} />
                    {editableSection({ requires: spec.requires }, (next) => updateSection("requires", next.requires), false)}
                  </>
                ) : editableSection(spec[key], (next) => updateSection(key, next), false) : rows.length ? rows.map(([name, fieldValue]) => (
                  <div key={name} className="grid gap-1 sm:grid-cols-[minmax(8rem,0.3fr)_1fr] sm:items-start">
                    <span className="text-xs font-medium text-muted-foreground">{name}</span>
                    <JsonValue value={fieldValue} />
                  </div>
                )) : <JsonValue value={value} />}
              </Section>
            );
          })}
        </Card>
      )}
      <Card className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-3">
          <h4 className="mr-auto text-sm font-semibold">Dry run</h4>
          <Button type="button" variant="secondary" onClick={dryRun} disabled={!hasCompleteSpec || validating || (yamlMode && !!yamlError)}>
            {validating ? "Validating…" : "Run validation"}
          </Button>
        </div>
        {!hasCompleteSpec && <p className="text-xs text-muted-foreground">Validation is unavailable until the detail API returns the complete definition spec.</p>}
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {saved && <p role="status" className="text-sm text-emerald-600">Definition saved.</p>}
        <div className="flex justify-end">
          <Button type="button" onClick={save} disabled={!hasCompleteSpec || saving || (yamlMode && !!yamlError)}>{saving ? "Saving…" : "Save definition"}</Button>
        </div>
        {validation && (
          <div role={validation.valid ? "status" : "alert"} className={`rounded-md border p-3 text-sm ${validation.valid ? "border-emerald-500/30 bg-emerald-500/10" : "border-destructive/40 bg-destructive/10"}`}>
            {validation.valid ? <p>Definition is valid.</p> : <>
              <p className="font-medium">Validation failed</p>
              <ul className="mt-2 list-disc space-y-1 pl-5">{(validation.errors || []).map((message, index) => <li key={`${message}-${index}`}>{message}</li>)}</ul>
            </>}
          </div>
        )}
      </Card>
    </div>
  );
}
