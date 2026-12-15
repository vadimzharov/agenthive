import React, { useCallback, useEffect, useMemo, useState } from "react";
import { parse, stringify } from "yaml";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { api } from "../lib/api";
import { PullCredentialSelect } from "./PullCredentialSelect";
import { agentOverrideVersionWarning } from "./images/buildLogic.js";
import { extraPathText, yamlWithExtraPath } from "./agentDefinitionPath.js";

const freshDefinition = (id) => ({
  apiVersion: "agenthive.io/v1alpha1",
  kind: "AgentDefinition",
  metadata: { name: id },
  spec: {
    displayName: "New agent", summary: "Custom coding agent definition.", install: { image: "node:22-alpine" },
    user: { name: "agent", home: "/home/agent" }, paths: { config: "/home/agent/.config", data: "/home/agent/.local/share", uploads: "/home/agent/.cache/agenthive-uploads" },
    interactive: { terminal: { command: ["agent"] } }, modes: ["persistent"],
  },
});

function yamlFor(value) { return stringify(value, { lineWidth: 0 }); }

export function AgentDefinitionsSection({ instances = [], onDirtyChange, onNavigate }) {
  const [definitions, setDefinitions] = useState([]);
  const [selectedId, setSelectedId] = useState("");
  const [document, setDocument] = useState("");
  const [extraPathDraft, setExtraPathDraft] = useState(null);
  useEffect(() => setExtraPathDraft(null), [selectedId]);
  const [baseline, setBaseline] = useState("");
  const [errors, setErrors] = useState([]);
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [isNew, setIsNew] = useState(false);
  const [imageOverride, setImageOverride] = useState(null);

  const reload = useCallback(async (select = selectedId) => {
    const items = await api.getAdminAgentDefinitions();
    setDefinitions(items);
    if (select && items.some((item) => item.definition?.metadata?.name === select)) await openDefinition(select, false, items);
    else if (!select) { setSelectedId(""); setDocument(""); setBaseline(""); }
  }, [selectedId]);

  const openDefinition = useCallback(async (id, guard = true, knownItems = definitions) => {
    if (guard && document !== baseline && !window.confirm("Discard your unsaved changes?")) return;
    setBusy(true); setNotice(""); setErrors([]);
    try {
      const response = await api.getAgentDefinition(id);
      const item = (knownItems || []).find((entry) => entry.definition?.metadata?.name === id);
      const value = response.definition;
      const text = yamlFor({
        apiVersion: value.apiVersion,
        kind: value.kind,
        metadata: { name: value.metadata.name },
        spec: value.spec,
      });
      setSelectedId(id); setDocument(text); setBaseline(text); setIsNew(false);
      setNotice(item?.reason || "");
    } catch (error) { setNotice(error.message); }
    finally { setBusy(false); }
  }, [baseline, definitions, document]);

  useEffect(() => { reload("").catch((error) => setNotice(`Could not load definitions: ${error.message}`)); }, []);
  useEffect(() => {
    const warn = (event) => { if (document !== baseline) { event.preventDefault(); event.returnValue = ""; } };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [document, baseline]);

  const agentCounts = useMemo(() => instances.reduce((counts, instance) => {
    const id = instance.spec?.agentType;
    if (id) counts[id] = (counts[id] || 0) + 1;
    return counts;
  }, {}), [instances]);

  function parseEditor() {
    try { return { value: parse(document), error: null }; }
    catch (error) { return { value: null, error: { path: "YAML", message: error.message } }; }
  }

  function updateInstallPullCredential(pullCredential) {
    const parsed = parseEditor();
    if (!parsed.value) return;
    parsed.value.spec.install = { ...parsed.value.spec.install, pullCredential: pullCredential || undefined };
    if (!pullCredential) delete parsed.value.spec.install.pullCredential;
    setDocument(yamlFor(parsed.value));
    setErrors([]);
  }

  function updateInstallExtraPath(value) {
    setExtraPathDraft(value);
    try { setDocument(yamlWithExtraPath(document, value)); }
    catch { return; }
    setErrors([]);
  }

  async function validate() {
    const parsed = parseEditor();
    if (parsed.error) { setErrors([parsed.error]); return; }
    try {
      const result = await api.validateAgentDefinition(parsed.value);
      setErrors(result.errors || []);
      setNotice(result.valid ? "Definition is valid." : "Fix the errors below and validate again.");
    } catch (error) { setErrors(error.fields || [{ path: "", message: error.message }]); }
  }

  async function save() {
    const parsed = parseEditor();
    if (parsed.error) { setErrors([parsed.error]); return; }
    setBusy(true); setNotice("");
    try {
      const result = isNew
        ? await api.createAgentDefinition(parsed.value)
        : await api.updateAgentDefinition(selectedId, parsed.value.spec);
      const id = result.definition.metadata.name;
      setNotice("Saved."); setIsNew(false);
      await reload(id);
    } catch (error) { setErrors(error.fields || []); setNotice(error.message); }
    finally { setBusy(false); }
  }

  async function createNew() {
    if (document !== baseline && !window.confirm("Discard your unsaved changes?")) return;
    const id = `custom-agent-${Date.now().toString(36)}`;
    const text = yamlFor(freshDefinition(id));
    setSelectedId(id); setDocument(text); setBaseline(""); setIsNew(true); setNotice(""); setErrors([]);
  }

  async function reset() {
    if (!window.confirm("Reset this definition to the current built-in version?")) return;
    try { await api.resetAgentDefinition(selectedId); await reload(selectedId); setNotice("Reset to built-in."); }
    catch (error) { setNotice(error.message); }
  }

  async function useBuiltInVersion() {
    const parsed = parseEditor();
    if (!parsed.value || !current?.builtIn) return;
    if (!window.confirm("Use the built-in package or image version and keep the other edits?")) return;
    const spec = { ...parsed.value.spec, install: current.builtIn.install };
    try {
      await api.updateAgentDefinition(selectedId, spec);
      await reload(selectedId);
      setNotice("Using the built-in version.");
    } catch (error) { setNotice(error.message); }
  }

  async function remove() {
    if (!window.confirm(`Delete ${selectedId}? This cannot be undone.`)) return;
    try { await api.deleteAgentDefinition(selectedId); setSelectedId(""); setDocument(""); setBaseline(""); await reload(""); }
    catch (error) {
      const agents = error.body?.agents || [];
      if (agents.length) window.alert(`This definition is used by:\n${agents.map((agent) => `${agent.name} (${agent.id}, ${agent.namespace})`).join("\n")}`);
      else setNotice(error.message);
    }
  }

  const current = definitions.find((item) => item.definition?.metadata?.name === selectedId);
  useEffect(() => {
    if (!selectedId) { setImageOverride(null); return; }
    api.getAgentImageOverrides().then((all) => setImageOverride(all?.[selectedId] || null)).catch(() => setImageOverride(null));
  }, [selectedId]);
  async function removeImageOverride() {
    try { await api.deleteAgentImageOverride(selectedId); setImageOverride(null); setNotice("Image override removed."); }
    catch (error) { setNotice(error.message); }
  }
  const dirty = document !== baseline;
  useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);
  const parsed = parseEditor();
  const editorSpec = parsed.value?.spec;
  const imageVersionWarning = agentOverrideVersionWarning(imageOverride, editorSpec?.install?.npm?.version);
  const specText = editorSpec ? yamlFor(editorSpec) : "";
  const builtInText = current?.builtIn ? yamlFor(current.builtIn) : "";

  return (
    <div className="grid gap-5 xl:grid-cols-[minmax(250px,0.8fr)_minmax(0,2fr)]">
      <Card className="p-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <h3 className="font-semibold">Agent definitions</h3>
          <Button type="button" size="sm" onClick={createNew}>New agent</Button>
        </div>
        <ul className="space-y-1" aria-label="Agent definitions">
          {definitions.map((item) => {
            const id = item.definition?.metadata?.name;
            const valid = item.valid !== false;
            return <li key={id}><button type="button" onClick={() => openDefinition(id)} className={`w-full rounded-md border p-3 text-left hover:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent ${selectedId === id ? "border-accent bg-muted/40" : "border-border"}`} aria-current={selectedId === id ? "page" : undefined}>
              <span className="flex items-center justify-between gap-2 text-sm font-medium"><span>{item.definition?.spec?.displayName || id}</span><span className="text-xs text-muted-foreground">{agentCounts[id] || 0} agents</span></span>
              <span className={`mt-1 flex flex-wrap gap-1 text-[11px] ${valid ? "text-muted-foreground" : "text-destructive"}`}>
                <span>{valid ? "Valid" : `Invalid: ${item.reason || "validation failed"}`}</span><span>· {item.origin || "custom"}</span>
                {item.edited && <span>· Edited</span>}{item.versionPinned && <span>· Version pinned</span>}{item.newerBuiltInAvailable && <span>· Newer built-in available</span>}
              </span>
            </button></li>;
          })}
          {!definitions.length && <li className="py-4 text-sm text-muted-foreground">Loading definitions…</li>}
        </ul>
      </Card>

      <div className="space-y-3">
        <p className="rounded-md border border-amber-500/40 bg-amber-500/5 p-3 text-sm">Trust note: images, packages and commands in a definition run in every agent pod that uses it.</p>
        {selectedId ? <>
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="mr-auto font-semibold">{isNew ? "New definition" : selectedId}</h3>
            <Button type="button" variant="outline" onClick={validate} disabled={busy}>Validate</Button>
            <Button type="button" onClick={save} disabled={busy || !dirty}>Save</Button>
            {current?.origin === "built-in" && <>
              {(current.edited || current.versionPinned) && <Button type="button" variant="outline" onClick={reset} disabled={busy}>Reset to built-in</Button>}
              {current.versionPinned && !current.edited && <Button type="button" variant="outline" onClick={useBuiltInVersion} disabled={busy}>Use built-in version</Button>}
            </>}
            {(!current || current.origin === "custom") && !isNew && <Button type="button" variant="destructive" onClick={remove} disabled={busy}>Delete</Button>}
          </div>
          {imageOverride && <div className="rounded-md border border-border p-3 text-sm">
            <p className="font-medium">Agent image override</p>
            <p className="mt-1 break-all font-mono text-xs">{imageOverride.reference}</p>
            {imageVersionWarning && <p className="mt-1 text-amber-700">{imageVersionWarning}</p>}
            <Button type="button" variant="outline" className="mt-2" onClick={removeImageOverride}>Remove</Button>
          </div>}
          {editorSpec?.install?.image && <PullCredentialSelect value={editorSpec.install.pullCredential || ""} onChange={updateInstallPullCredential} onCreateClick={onNavigate} />}
          {(editorSpec?.install?.image || (editorSpec?.install?.npm && editorSpec.install.extraPath?.length)) && <div className="space-y-1">
            <label htmlFor="agent-definition-extra-path" className="block text-sm font-medium">Extra PATH entries</label>
            <textarea id="agent-definition-extra-path" aria-label="Extra PATH entries" value={extraPathText(extraPathDraft, editorSpec.install.extraPath || [])} onChange={(event) => updateInstallExtraPath(event.target.value)} rows={3} placeholder="/opt/hermes/bin" className="w-full rounded-md border border-border bg-background p-2 font-mono text-sm" />
            <p className="text-xs text-muted-foreground">One directory per line, where the image installs its CLI if they are not in a standard location such as /usr/local/bin. AgentHive sets PATH for the agent, so the image's own ENV PATH is not used. Example: /opt/hermes/bin. <a className="underline" href="/docs/admin/create-your-own-agent/" target="_blank" rel="noreferrer">Learn more</a></p>
          </div>}
          <label htmlFor="agent-definition-yaml" className="block text-sm font-medium">Definition YAML</label>
          <textarea id="agent-definition-yaml" aria-label="Agent definition YAML" spellCheck="false" value={document} onChange={(event) => { setDocument(event.target.value); setErrors([]); }} className="min-h-[32rem] w-full rounded-md border border-border bg-background p-3 font-mono text-xs leading-5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent" />
          {errors.length > 0 && <ul className="space-y-1 rounded-md border border-destructive/50 p-3 text-sm text-destructive" aria-live="polite">{errors.map((error, index) => <li key={`${error.path}-${index}`}><code>{error.path || "definition"}</code>: {error.message}</li>)}</ul>}
          {notice && <p role="status" className="text-sm text-muted-foreground">{notice}</p>}
          {current?.origin === "built-in" && builtInText && <details className="rounded-md border border-border p-3"><summary className="cursor-pointer text-sm font-medium">Diff against built-in</summary><pre className="mt-3 max-h-80 overflow-auto whitespace-pre-wrap font-mono text-xs"><strong>Built-in baseline</strong>{"\n"}{builtInText}{"\n\n"}<strong>Current definition</strong>{"\n"}{specText}</pre></details>}
        </> : <p className="rounded-md border border-border p-5 text-sm text-muted-foreground">Choose a definition or create a new agent definition.</p>}
      </div>
    </div>
  );
}
