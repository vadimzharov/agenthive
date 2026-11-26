import React, { useEffect, useMemo, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Field } from "../ui/label";
import { Textarea } from "../ui/input";
import { specToYaml, validateYaml, yamlToSpec } from "./yamlSpec.js";
import { DefinitionBanners } from "./DefinitionBanners";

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

function FormField({ label, value, onChange, multiline = false, disabled = false, error }) {
  return (
    <Field label={label}>
      {multiline ? (
        <Textarea rows={3} value={value ?? ""} disabled={disabled} className={error ? "border-destructive" : ""} onChange={(event) => onChange(event.target.value)} />
      ) : (
        <input className={`h-9 w-full rounded-md border bg-transparent px-3 text-sm disabled:opacity-50 ${error ? "border-destructive" : "border-border"}`} value={value ?? ""} disabled={disabled} onChange={(event) => onChange(event.target.value)} />
      )}
      {error && <p className="text-xs text-destructive">{error}</p>}
    </Field>
  );
}

function editableSection(section, onChange, disabled, fieldErrors, setFieldError) {
  const update = (key, value) => onChange({ ...section, [key]: value });
  return Object.entries(section || {}).map(([key, value]) => {
    const scalar = value === null || ["string", "number", "boolean"].includes(typeof value);
    const error = fieldErrors?.[key];
    return (
      <FormField key={key} label={key} value={scalar ? value : JSON.stringify(value, null, 2)} disabled={disabled} multiline={!scalar} error={error} onChange={(next) => {
        if (!scalar) {
          try {
            const parsed = JSON.parse(next);
            setFieldError?.(key, null);
            update(key, parsed);
          } catch (e) {
            setFieldError?.(key, e.message);
          }
        } else if (typeof value === "boolean") update(key, next === "true");
        else if (typeof value === "number") update(key, Number(next));
        else update(key, next);
      }} />
    );
  });
}

export function DefinitionTab({ id, onStatusChange }) {
  const [definition, setDefinition] = useState(null);
  const [draft, setDraft] = useState(null);
  const [yamlMode, setYamlMode] = useState(false);
  const [yamlText, setYamlText] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [validation, setValidation] = useState(null);
  const [validating, setValidating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [fieldErrors, setFieldErrors] = useState({});
  const [defStatus, setDefStatus] = useState(null);

  const yamlError = useMemo(() => validateYaml(yamlText), [yamlText]);

  // Derive yamlText from draft when switching to YAML mode (fixes: no setYamlText inside setDraft)
  useEffect(() => {
    if (draft && yamlMode) {
      setYamlText(specToYaml(draft));
    }
  }, [draft, yamlMode]);

  function loadDefinition() {
    let current = true;
    setLoading(true);
    setError("");
    api.getCapabilityDefinition(id)
      .then((data) => {
        if (!current) return;
        setDefinition(data);
        setDefStatus(data.status);
        if (data.spec) {
          setDraft(data.spec);
          if (!yamlMode) setYamlText(specToYaml(data.spec));
        }
        setFieldErrors({});
        onStatusChange?.(data.status);
      })
      .catch((err) => { if (current) setError(err.message); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }

  useEffect(() => {
    return loadDefinition();
  }, [id]);

  if (loading) return <p className="py-5 text-sm text-muted-foreground">Loading definition…</p>;
  if (error) return <p className="text-sm text-destructive">Failed to load definition: {error}</p>;
  if (!definition) return null;

  const spec = draft || definition.spec || {};

  function setFieldError(key, message) {
    setFieldErrors((prev) => {
      const next = { ...prev };
      if (message === null) delete next[key];
      else next[key] = message;
      return next;
    });
  }

  const anyFieldError = Object.keys(fieldErrors).length > 0;

  function updateSpec(path, value) {
    setDraft((current) => {
      const next = { ...current };
      if (path.length === 1) next[path[0]] = value;
      else next[path[0]] = { ...next[path[0]], [path[1]]: value };
      return next;
    });
    setSaved(false);
    setValidation(null);
  }

  function updateSection(key, value) {
    setDraft((current) => {
      const next = { ...current, [key]: value };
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
      await api.putCapabilityDefinition(id, { spec: draft });
      setValidation(null);
      setSaved(true);
      // Reload definition after save
      api.getCapabilityDefinition(id).then((data) => {
        setDefinition(data);
        setDefStatus(data.status);
        if (data.spec) {
          setDraft(data.spec);
          if (!yamlMode) setYamlText(specToYaml(data.spec));
        }
        setFieldErrors({});
        onStatusChange?.(data.status);
      });
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-4">
      {defStatus && <DefinitionBanners status={defStatus} spec={definition.spec} builtIn={definition.builtIn} onReset={async () => {
        try {
          const data = await api.resetCapabilityDefinition(id);
          setDefinition(data);
          setDefStatus(data.status);
          if (data.spec) {
            setDraft(data.spec);
            if (!yamlMode) setYamlText(specToYaml(data.spec));
          }
          setFieldErrors({});
          onStatusChange?.(data.status);
          setSaved(true);
        } catch (err) {
          setError(err.message);
        }
      }} />}
      <div className="flex items-center gap-3">
        <div className="inline-flex rounded-md border border-border p-0.5" aria-label="Definition editor mode">
          <Button type="button" size="sm" variant={!yamlMode ? "default" : "ghost"} onClick={() => setYamlMode(false)}>Form</Button>
          <Button type="button" size="sm" variant={yamlMode ? "default" : "ghost"} onClick={() => setYamlMode(true)}>YAML</Button>
        </div>
        <span className="text-xs text-muted-foreground">Form and YAML edit the same definition draft.</span>
      </div>
      {yamlMode ? (
        <Card className="space-y-2 p-4">
          <Textarea aria-label="Capability definition YAML" aria-invalid={!!yamlError} rows={24} spellCheck={false} className={`resize-y text-xs leading-5 ${yamlError ? "border-destructive" : ""}`} value={yamlText} onChange={(event) => changeYaml(event.target.value)} />
          <p role={yamlError ? "alert" : "status"} className={`text-xs ${yamlError ? "text-destructive" : "text-muted-foreground"}`}>
            {yamlError ? `Invalid YAML${yamlError.line ? ` at line ${yamlError.line}${yamlError.column ? `, column ${yamlError.column}` : ""}` : ""}: ${yamlError.message}` : "Valid YAML"}
          </p>
        </Card>
      ) : (
        <Card className="space-y-3 p-4">
          {SECTIONS.map(([key, title], index) => {
            const specKey = key === "basics" ? null : spec[key];
            const rows = fieldRows(specKey);
            return (
              <Section key={key} title={title} open={index === 0}>
                {key === "basics" ? (
                  <>
                    <FormField label="displayName" value={spec.displayName} onChange={(next) => updateSpec(["displayName"], next)} />
                    <FormField label="shortName" value={spec.shortName} onChange={(next) => updateSpec(["shortName"], next)} />
                    <FormField label="category" value={spec.category} onChange={(next) => updateSpec(["category"], next)} />
                    <FormField label="hiveLabel" value={spec.hiveLabel} onChange={(next) => updateSpec(["hiveLabel"], next)} />
                    <FormField label="summary" value={spec.summary} multiline onChange={(next) => updateSpec(["summary"], next)} />
                    <FormField label="description" value={spec.description} multiline onChange={(next) => updateSpec(["description"], next)} />
                    {editableSection({ requires: spec.requires }, (next) => updateSection("requires", next.requires), false, fieldErrors, setFieldError)}
                  </>
                ) : editableSection(specKey, (next) => updateSection(key, next), false, fieldErrors, setFieldError)}
              </Section>
            );
          })}
        </Card>
      )}
      <Card className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-3">
          <h4 className="mr-auto text-sm font-semibold">Dry run</h4>
          <Button type="button" variant="secondary" onClick={dryRun} disabled={validating || (yamlMode && !!yamlError) || anyFieldError}>
            {validating ? "Validating…" : "Run validation"}
          </Button>
        </div>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {saved && <p role="status" className="text-sm text-emerald-600">Definition saved.</p>}
        <div className="flex justify-end">
          <Button type="button" onClick={save} disabled={saving || (yamlMode && !!yamlError) || anyFieldError}>{saving ? "Saving…" : "Save definition"}</Button>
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
