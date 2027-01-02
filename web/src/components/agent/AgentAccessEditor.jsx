import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { EgressProxyFields } from "../network/EgressProxyFields.jsx";
import { hasNoInternet, noProxyError } from "../network/egressProxyFields.js";
import { Button } from "../ui/button";
import { accessChange, accessPreview, savedAccess } from "./agentAccess.js";

// Edits how the agent connects: the egress proxy, the names that skip it and
// its egress presets. onPreview gets the diagrams for the draft, or an error
// text; nothing is saved until Save. onSaved gets the draft and a message.
export function AgentAccessEditor({ instance, network, presets, onPreview, onCancel, onSaved }) {
  const proxy = network.egressProxy;
  const mode = proxy?.mode || "off";
  const restricted = network.mode === "restricted";
  const stopped = !!instance.spec.stopped;
  // Kept from when the editor opened: the page reads the agent again while it's open.
  const [saved] = useState(() => savedAccess(instance.spec, proxy));
  const [draft, setDraft] = useState(saved);
  const [model, setModel] = useState(proxy?.model);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const id = instance.spec.id;
  const invalid = draft.proxyOn && !!noProxyError(draft.noProxy);
  const { payload, changed, restart, note } = accessChange({ saved, draft, applied: proxy?.applied, mode, presets, restricted, stopped });

  useEffect(() => {
    if (invalid) return undefined;
    let active = true;
    onPreview({ loading: true });
    const timer = setTimeout(() => {
      api.previewInstanceNetwork(id, accessPreview(draft, mode))
        .then((result) => {
          if (!active) return;
          setModel(result.egressProxy?.model);
          onPreview({ diagrams: result.diagrams, error: "", loading: false });
        })
        .catch((e) => { if (active) onPreview({ error: `The preview failed. ${e.message}`, loading: false }); });
    }, 300);
    return () => { active = false; clearTimeout(timer); };
  }, [id, draft, mode, invalid, onPreview]);

  async function save(andRestart) {
    setBusy("Saving…");
    setError("");
    let accepted;
    try { accepted = await api.updateInstance(id, payload); }
    catch (e) { setError(e.message); setBusy(""); return; }
    if (!andRestart) {
      onSaved(draft, restart ? "Saved. Restart the agent to apply it." : "");
      return;
    }
    // The restart must find the new settings, so wait until they're applied.
    setBusy("Restarting…");
    try {
      if (accepted?.requestId) await api.waitForRequest(id, accepted.requestId);
      await api.restartInstance(id);
      onSaved(draft, "Saved. The agent is restarting.");
    } catch (e) { onSaved(draft, `Saved, but the restart failed. ${e.message}`); }
  }

  return (
    <section className="rounded-lg border border-border bg-card p-4 sm:p-5" aria-label="Edit access">
      <EgressProxyFields mode={mode} proxyOn={draft.proxyOn} noProxy={draft.noProxy} presets={presets} selected={draft.presets} model={model} disabled={!!busy}
        showPresets={restricted || draft.proxyOn}
        noInternet={hasNoInternet({ restricted, proxyOn: draft.proxyOn, presets, selected: draft.presets })}
        onChange={(change) => setDraft((current) => ({ ...current, ...change }))} />
      <div className="mt-4 flex flex-wrap items-center justify-end gap-2">
        {error ? <p role="alert" className="mr-auto min-w-0 flex-1 basis-60 break-words text-sm text-destructive">{error}</p> : <p role="status" className="mr-auto min-w-0 flex-1 basis-60 text-xs text-muted-foreground">{busy || note}</p>}
        <Button type="button" variant="secondary" disabled={!!busy} onClick={onCancel}>Cancel</Button>
        {restart && <Button type="button" variant="secondary" disabled={!!busy || invalid} onClick={() => save(false)}>Save, restart later</Button>}
        <Button type="button" disabled={!!busy || invalid || !changed} onClick={() => save(restart)}>{restart ? "Save and restart" : "Save"}</Button>
      </div>
    </section>
  );
}
