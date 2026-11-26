import React, { useEffect, useMemo, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Field } from "../ui/label";
import { Textarea } from "../ui/input";
import { specToYaml, validateYaml, yamlToSpec } from "./yamlSpec.js";
import { parseSectionText, sectionText, setSection } from "./definitionDraft.js";

// Scalar fields edited one by one in "Basics".
const BASIC_FIELDS = [
  ["displayName", false],
  ["shortName", false],
  ["category", false],
  ["hiveLabel", false],
  ["summary", true],
  ["description", true],
];

// Structured sections, each edited as one JSON value (arrays stay arrays).
const SECTIONS = [
  ["requires", "Requirements"],
  ["compatibility", "Compatibility"],
  ["settings", "Instance settings"],
  ["fleetSettings", "Fleet settings"],
  ["secrets", "Generated secrets"],
  ["chart", "Helm chart"],
  ["namespace", "Capability namespace"],
  ["agent", "Agent side"],
];

function Section({ title, children, open = false }) {
  return (
    <details open={open} className="rounded-md border border-border">
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">{title}</summary>
      <div className="space-y-3 border-t border-border px-4 py-4">{children}</div>
    </details>
  );
}

function ScalarField({ label, value, multiline, onChange }) {
  return (
    <Field label={label}>
      {multiline ? (
        <Textarea rows={3} value={value ?? ""} onChange={(event) => onChange(event.target.value)} />
      ) : (
        <input className="h-9 w-full rounded-md border border-border bg-transparent px-3 text-sm" value={value ?? ""} onChange={(event) => onChange(event.target.value)} />
      )}
    </Field>
  );
}

// One structured section as JSON text. The text is local state, so the
// user can type through invalid intermediate states; only a successful
// parse reaches the draft, and the error is reported to the parent so
// Dry run/Save stay disabled while any section is invalid.
function JsonSectionField({ label, value, onChange, onErrorChange }) {
  const [text, setText] = useState(() => sectionText(value));
  const [error, setError] = useState(null);
  return (
    <Field label={label}>
      <Textarea
        aria-label={`${label} (JSON)`}
        aria-invalid={!!error}
        rows={Math.min(16, Math.max(3, text.split("\n").length))}
        spellCheck={false}
        className={`font-mono text-xs leading-5 ${error ? "border-destructive" : ""}`}
        placeholder="Not set. Enter JSON to add this section."
        value={text}
        onChange={(event) => {
          const next = event.target.value;
          setText(next);
          const parsed = parseSectionText(next);
          setError(parsed.error);
          onErrorChange(parsed.error);
          if (!parsed.error) onChange(parsed.value);
        }}
      />
      {error && <p role="alert" className="text-xs text-destructive">Invalid JSON: {error}</p>}
    </Field>
  );
}

function yamlErrorText(yamlError) {
  if (!yamlError) return "";
  const where = yamlError.line ? ` at line ${yamlError.line}${yamlError.column ? `, column ${yamlError.column}` : ""}` : "";
  return `Invalid YAML${where}: ${yamlError.message}`;
}

// The Definition tab of an extension capability. It loads the definition
// itself and reports every loaded or saved definition to the parent
// (onDefinitionChange), which shows the status banners and owns Reset. The
// parent remounts this tab (key) after a reset so the draft reloads.
export function DefinitionTab({ id, onDefinitionChange, onSaved }) {
  const [definition, setDefinition] = useState(null);
  const [draft, setDraft] = useState(null);
  const [yamlMode, setYamlMode] = useState(false);
  const [yamlText, setYamlText] = useState("");
  const [formRevision, setFormRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [validation, setValidation] = useState(null);
  const [validating, setValidating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [sectionErrors, setSectionErrors] = useState({});

  const yamlError = useMemo(() => (yamlMode ? validateYaml(yamlText) : null), [yamlMode, yamlText]);
  const anySectionError = !yamlMode && Object.keys(sectionErrors).length > 0;
  const blocked = (yamlMode && !!yamlError) || anySectionError;

  function applyLoaded(data) {
    setDefinition(data);
    setDraft(data.spec || {});
    setYamlText(specToYaml(data.spec || {}));
    setSectionErrors({});
    setFormRevision((r) => r + 1);
    onDefinitionChange?.(data);
  }

  useEffect(() => {
    let current = true;
    setLoading(true);
    setLoadError("");
    api.getCapabilityDefinition(id)
      .then((data) => { if (current) applyLoaded(data); })
      .catch((err) => { if (current) setLoadError(err.message); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
    // applyLoaded/onDefinitionChange are intentionally not dependencies:
    // the definition is (re)loaded per capability id and on remount.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  if (loading) return <p className="py-5 text-sm text-muted-foreground">Loading definition…</p>;
  if (loadError) return <p className="text-sm text-destructive">Failed to load definition: {loadError}</p>;
  if (!definition) return null;

  function edited(next) {
    setDraft(next);
    setSaved(false);
    setValidation(null);
    setSaveError("");
  }

  function setSectionError(key, message) {
    setSectionErrors((prev) => {
      const next = { ...prev };
      if (message) next[key] = message;
      else delete next[key];
      return next;
    });
  }

  function switchMode(toYaml) {
    if (toYaml === yamlMode) return;
    if (toYaml) {
      // The YAML text starts from the draft; any section that doesn't parse
      // keeps its last valid value there.
      setYamlText(specToYaml(draft));
      setSectionErrors({});
    } else {
      // Remount the form so each section's text starts from the draft.
      setFormRevision((r) => r + 1);
    }
    setYamlMode(toYaml);
  }

  function changeYaml(text) {
    setYamlText(text);
    const parsed = yamlToSpec(text);
    if (!parsed.error && parsed.spec && typeof parsed.spec === "object" && !Array.isArray(parsed.spec)) edited(parsed.spec);
  }

  async function dryRun() {
    setValidation(null);
    setValidating(true);
    try {
      setValidation(await api.validateCapabilityDefinition(id, { spec: draft }));
    } catch (err) {
      setValidation({ valid: false, errors: [err.message] });
    } finally {
      setValidating(false);
    }
  }

  async function save() {
    setSaveError("");
    setSaving(true);
    setSaved(false);
    try {
      await api.putCapabilityDefinition(id, { spec: draft });
      setValidation(null);
      // Reload so the banners and the draft show what the server stored.
      applyLoaded(await api.getCapabilityDefinition(id));
      setSaved(true);
      onSaved?.();
    } catch (err) {
      // Keep the draft: a rejected save never loses the user's edit.
      setSaveError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-3">
        <div className="inline-flex rounded-md border border-border p-0.5" aria-label="Definition editor mode">
          <Button type="button" size="sm" variant={!yamlMode ? "default" : "ghost"} disabled={yamlMode && !!yamlError} title={yamlMode && yamlError ? "Fix the YAML first" : undefined} onClick={() => switchMode(false)}>Form</Button>
          <Button type="button" size="sm" variant={yamlMode ? "default" : "ghost"} onClick={() => switchMode(true)}>YAML</Button>
        </div>
        <span className="text-xs text-muted-foreground">Form and YAML edit the same definition draft.</span>
      </div>
      {yamlMode ? (
        <Card className="space-y-2 p-4">
          <Textarea aria-label="Capability definition YAML" aria-invalid={!!yamlError} rows={24} spellCheck={false} className={`resize-y font-mono text-xs leading-5 ${yamlError ? "border-destructive" : ""}`} value={yamlText} onChange={(event) => changeYaml(event.target.value)} />
          <p role={yamlError ? "alert" : "status"} className={`text-xs ${yamlError ? "text-destructive" : "text-muted-foreground"}`}>
            {yamlError ? yamlErrorText(yamlError) : "Valid YAML"}
          </p>
        </Card>
      ) : (
        <Card key={formRevision} className="space-y-3 p-4">
          <Section title="Basics" open>
            {BASIC_FIELDS.map(([key, multiline]) => (
              <ScalarField key={key} label={key} multiline={multiline} value={draft?.[key]} onChange={(next) => edited(setSection(draft, key, next))} />
            ))}
          </Section>
          {SECTIONS.map(([key, title]) => (
            <Section key={key} title={title} open={!!sectionErrors[key]}>
              <JsonSectionField
                label={key}
                value={draft?.[key]}
                onChange={(next) => edited(setSection(draft, key, next))}
                onErrorChange={(message) => setSectionError(key, message)}
              />
            </Section>
          ))}
        </Card>
      )}
      <Card className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-3">
          <h4 className="mr-auto text-sm font-semibold">Dry run</h4>
          <Button type="button" variant="secondary" onClick={dryRun} disabled={validating || blocked}>
            {validating ? "Validating…" : "Run validation"}
          </Button>
        </div>
        {anySectionError && <p className="text-xs text-destructive">Fix the invalid JSON in: {Object.keys(sectionErrors).join(", ")}.</p>}
        {saveError && <p role="alert" className="text-sm text-destructive">Save failed: {saveError}</p>}
        {saved && <p role="status" className="text-sm text-emerald-600">Definition saved.</p>}
        <div className="flex justify-end">
          <Button type="button" onClick={save} disabled={saving || blocked}>{saving ? "Saving…" : "Save definition"}</Button>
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
