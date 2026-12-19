import React, { useState } from "react";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { Button } from "../ui/button";
import { Input, Textarea } from "../ui/input";
import { validateCustomEnvRows } from "./customEnv.js";
import { parseEnvPaste, formatEnvLines, firstMultiLineKey } from "../../lib/credentialEnv.js";

export function CustomEnvStep({ rows = [], onChange, isCreate }) {
  const [mode, setMode] = useState("fields"); // "fields" | "bulk"
  const [bulkText, setBulkText] = useState("");
  const [bulkError, setBulkError] = useState("");

  const validation = validateCustomEnvRows(rows);
  const update = (index, field, value) => onChange(rows.map((row, i) => i === index ? { ...row, [field]: value } : row));
  const move = (index, offset) => {
    const target = index + offset;
    if (target < 0 || target >= rows.length) return;
    const next = [...rows];
    [next[index], next[target]] = [next[target], next[index]];
    onChange(next);
  };

  function switchToBulk() {
    const mlKey = firstMultiLineKey(rows);
    if (mlKey) { setBulkError(`${mlKey} has a multi-line value; use Fields`); return; }
    setBulkError("");
    // Map {name, value} → {key, value} for formatEnvLines
    const mapped = rows.map(({ name, value }) => ({ key: name, value }));
    setBulkText(formatEnvLines(mapped));
    setMode("bulk");
  }

  // The bulk text is the form's value while Bulk is shown: every edit that
  // parses replaces the rows, so Next/Create never miss what was typed. A
  // parse error is kept as an invalid row (see validateCustomEnvRows), which
  // blocks Create until the text is fixed.
  function applyBulkText(text) {
    setBulkText(text);
    try {
      const parsed = parseEnvPaste(text);
      onChange(parsed.map(({ key, value }) => ({ name: key, value })));
      setBulkError("");
    } catch (err) {
      onChange([{ name: "", value: "", bulkError: err.message }]);
      setBulkError(err.message);
    }
  }

  function switchToFields() {
    try {
      const parsed = parseEnvPaste(bulkText);
      // Map {key, value} → {name, value}
      onChange(parsed.map(({ key, value }) => ({ name: key, value })));
      setBulkError("");
      setMode("fields");
    } catch (err) {
      setBulkError(err.message);
    }
  }

  return (
    <section className="mt-6 border-t border-border pt-5" aria-label="Environment variables">
      <div className="mb-2 flex items-center justify-between gap-3">
        <b className="text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">Environment variables · {rows.length}</b>
        <div className="flex items-center gap-2">
          {isCreate && (
            <div className="inline-flex rounded-md border border-border p-0.5" role="radiogroup" aria-label="Input mode">
              <button type="button" role="radio" aria-checked={mode === "fields"} onClick={() => {
                if (mode === "bulk") switchToFields();
                else setMode("fields");
              }} className={`px-2 py-0.5 text-xs font-medium cursor-pointer rounded ${mode === "fields" ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>Fields</button>
              <button type="button" role="radio" aria-checked={mode === "bulk"} onClick={switchToBulk} className={`px-2 py-0.5 text-xs font-medium cursor-pointer rounded ${mode === "bulk" ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>Bulk</button>
            </div>
          )}
          {mode !== "bulk" && <Button type="button" variant="secondary" size="sm" onClick={() => onChange([...rows, { name: "", value: "" }])}>
            <Plus className="mr-1 h-3.5 w-3.5" /> Add variable
          </Button>}
        </div>
      </div>
      {mode === "bulk" && isCreate ? (
        <>
          <p className="mb-2 text-xs text-muted-foreground">Set plain environment variables on the agent. Don't put secrets here, use an env credential. One KEY=VALUE per line. Blank lines and # comments are ignored.</p>
          <Textarea
            aria-label="Bulk environment variables"
            rows={6}
            placeholder={"# One KEY=VALUE per line\nMY_VAR=hello\nexport ANOTHER=world"}
            className="font-mono"
            value={bulkText}
            onChange={(e) => applyBulkText(e.target.value)}
          />
          {bulkError && <p role="alert" className="mt-1 text-xs text-destructive">{bulkError}</p>}
          <div className="mt-2 flex items-center gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={switchToFields}>Switch to Fields</Button>
          </div>
        </>
      ) : (
        <>
          <p className="mb-3 text-xs text-muted-foreground">Set plain environment variables on the agent. Don't put secrets here, use an env credential.</p>
          {rows.length === 0 ? (
            <p className="rounded-[10px] border border-dashed border-border px-4 py-4 text-center text-[13px] text-muted-foreground">No custom environment variables.</p>
          ) : (
            <div className="space-y-2">
              {rows.map((row, index) => (
                <div className="flex flex-wrap items-center gap-2" key={`env-${index}`}>
                  <Input aria-label={`Variable ${index + 1} name`} placeholder="NAME" value={row.name} onChange={(event) => update(index, "name", event.target.value)} className="min-w-[120px] flex-1 font-mono" />
                  <Input aria-label={`Variable ${index + 1} value`} placeholder="Value" value={row.value} onChange={(event) => update(index, "value", event.target.value)} className="min-w-[160px] flex-[2] font-mono" />
                  <div className="flex gap-1">
                    <Button type="button" variant="secondary" size="sm" aria-label={`Move ${row.name || `variable ${index + 1}`} up`} disabled={index === 0} onClick={() => move(index, -1)}><ArrowUp className="h-3.5 w-3.5" /></Button>
                    <Button type="button" variant="secondary" size="sm" aria-label={`Move ${row.name || `variable ${index + 1}`} down`} disabled={index === rows.length - 1} onClick={() => move(index, 1)}><ArrowDown className="h-3.5 w-3.5" /></Button>
                    <Button type="button" variant="secondary" size="sm" aria-label={`Remove ${row.name || `variable ${index + 1}`}`} onClick={() => onChange(rows.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </>
      )}
      {validation && <p role="alert" className="mt-2 text-xs text-destructive">{validation}</p>}
      <p className="mt-2 text-[11px] text-muted-foreground">Up to 10 variables; names use letters, digits, and underscores, and each value is limited to 4 KiB.</p>
    </section>
  );
}
