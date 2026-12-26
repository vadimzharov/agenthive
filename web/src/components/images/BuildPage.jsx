import React, { useEffect, useRef, useState } from "react";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { api } from "../../lib/api";
import { agentOverridePayload, buildDigestReference, buildOwnerLabel, buildTagReference, dockerfileLineFromError, formatBuildDuration } from "./buildLogic.js";
import { followBuildLogs } from "./buildLogs.js";
import { AskHelperPanel, HelperPanelBoundary } from "../helper/AskHelperPanel.jsx";

const ACTIVE = new Set(["Pending", "Running"]);

export function BuildPage({ id, onBack, onBuildAgain, onOpenRecipe, onAddToCatalog }) {
  const [build, setBuild] = useState(null);
  const [logs, setLogs] = useState("");
  const [logMessage, setLogMessage] = useState("");
  const [cancelOpen, setCancelOpen] = useState(false);
  const [error, setError] = useState("");
  const [definition, setDefinition] = useState(null);
  const [overrideBusy, setOverrideBusy] = useState(false);
  const [helperAvailability, setHelperAvailability] = useState(null);
  const [helperRecipe, setHelperRecipe] = useState(null);
  const [helperOpen, setHelperOpen] = useState(false);
  const logBox = useRef(null);
  const helperButtonRef = useRef(null);
  const pinnedToBottom = useRef(true);
  const buildStatus = useRef("");
  async function openHelper() {
    try {
      const current = await api.getHelper();
      setHelperAvailability(current);
      if (current.available || current.reason === "helper_stopped") setHelperOpen(true);
    } catch { setHelperAvailability(null); }
  }

  useEffect(() => {
    let disposed = false;
    let controller;
    buildStatus.current = "Pending";
    async function refreshBuild() {
      try {
        const next = await api.getImageBuild(id);
        if (!disposed) {
          buildStatus.current = next.status;
          setBuild(next);
        }
      } catch (err) { if (!disposed) setError(err.message); }
    }
    refreshBuild();
    const poll = setInterval(refreshBuild, 2000);
    controller = new AbortController();
    followBuildLogs({
      id,
      isActive: () => ACTIVE.has(buildStatus.current),
      onLogs: setLogs,
      onMessage: setLogMessage,
      signal: controller.signal,
    });
    return () => { disposed = true; clearInterval(poll); controller?.abort(); };
  }, [id]);

  useEffect(() => { api.getHelper().then(setHelperAvailability).catch(() => setHelperAvailability(null)); }, []);
  useEffect(() => {
    if (build?.status !== "Failed") return;
    api.getImageRecipe(build.recipe).then(setHelperRecipe).catch(() => setHelperRecipe(null));
  }, [build?.recipe, build?.status]);

  useEffect(() => {
    if (!build?.definitionID) return;
    api.getAgentDefinition(build.definitionID).then((result) => setDefinition(result.definition)).catch(() => setDefinition(null));
  }, [build?.definitionID]);

  useEffect(() => {
    if (pinnedToBottom.current && logBox.current) logBox.current.scrollTop = logBox.current.scrollHeight;
  }, [logs]);

  if (!build) return <div className="space-y-3"><Button variant="ghost" onClick={onBack}>Back to builds</Button><p>{error || "Loading build…"}</p></div>;
  const digestRef = buildDigestReference(build.reference);
  const tagRef = buildTagReference(build.reference);
  const line = dockerfileLineFromError(build.error);
  const openRecipe = () => onOpenRecipe(build.recipe, line);
  const copy = async (value) => { try { await navigator.clipboard.writeText(value); } catch { setError("Clipboard access was denied."); } };
  async function useAsOverride() {
    const payload = agentOverridePayload(build);
    if (!payload) return;
    setOverrideBusy(true);
    try {
      await api.putAgentImageOverride(build.definitionID, payload);
      setLogMessage(`Image override saved for ${build.definitionID}.`);
    } catch (err) { setError(err.message); }
    finally { setOverrideBusy(false); }
  }
  const builtVersion = build.cliVersion || build.CLIVersion;
  const pinnedVersion = definition?.spec?.install?.npm?.version;

  return (
    <div className={helperOpen ? "flex flex-col gap-4 lg:flex-row" : "space-y-4"}>
    <main className={helperOpen ? "min-w-0 flex-1 space-y-4" : "space-y-4"}>
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" onClick={onBack}>← Builds</Button>
        <h3 className="text-lg font-semibold">{build.recipe} · {build.tag}</h3>
        <span className="ml-auto text-xs text-muted-foreground">{buildOwnerLabel(build.startedBy)} · {formatBuildDuration(build.startedAt, build.finishedAt)}</span>
        {build.status === "Failed" && helperAvailability && (helperAvailability.available || helperAvailability.reason === "helper_stopped") && <Button ref={helperButtonRef} variant="secondary" onClick={() => void openHelper()}>Ask helper</Button>}
      </div>
      <Card className="space-y-3 p-4">
        <p>Status: <strong>{build.status}</strong>{build.cancelledBy && ` · cancelled by ${build.cancelledBy}`}</p>
        <p className="break-all font-mono text-xs">{tagRef}</p>
        {build.status === "Succeeded" && digestRef && (
          <p className="break-all font-mono text-xs">{digestRef}</p>
        )}
        {build.error && <div className="rounded border border-destructive/40 bg-destructive/5 p-3 text-sm">
          <p>{build.error}</p>{line && <p className="mt-1 text-xs">Dockerfile line {line}</p>}
        </div>}
        <div className="flex flex-wrap gap-2">
          {ACTIVE.has(build.status) && <Button variant="danger" onClick={() => setCancelOpen(true)}>Cancel build</Button>}
          {!ACTIVE.has(build.status) && <Button onClick={() => onBuildAgain(build.recipe)}>Build again</Button>}
          {!ACTIVE.has(build.status) && <Button variant="secondary" onClick={openRecipe}>Open recipe{line ? ` at line ${line}` : ""}</Button>}
          {build.status === "Succeeded" && <>
            <Button variant="secondary" onClick={() => copy(tagRef)}>Copy tag reference</Button>
            {digestRef && <Button variant="secondary" onClick={() => copy(digestRef)}>Copy digest reference</Button>}
            <Button variant="secondary" onClick={() => onAddToCatalog(build)}>Add to toolbox images</Button>
            {build.definitionID && build.reference?.includes("@sha256:") && <Button onClick={useAsOverride} disabled={overrideBusy}>{overrideBusy ? "Saving…" : `Use for ${build.definitionID}`}</Button>}
          </>}
        </div>
        {build.definitionID && builtVersion && pinnedVersion && builtVersion !== pinnedVersion && <p role="alert" className="text-sm text-amber-700">This image contains CLI {builtVersion}, while the definition currently pins {pinnedVersion}.</p>}
        {build.definitionID && !builtVersion && <p className="text-sm text-muted-foreground">CLI version unknown.</p>}
      </Card>
      <Card className="overflow-hidden">
        <div className="border-b border-border px-4 py-2 text-xs font-semibold">Build logs</div>
        {logMessage && <p className="p-3 text-sm text-muted-foreground">{logMessage}</p>}
        <pre ref={logBox} onScroll={(event) => { const e = event.currentTarget; pinnedToBottom.current = e.scrollHeight - e.scrollTop - e.clientHeight < 24; }} className="max-h-[60vh] min-h-48 overflow-auto whitespace-pre-wrap p-4 font-mono text-xs">{logs || "Waiting for build logs…"}</pre>
      </Card>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      <ConfirmDialog open={cancelOpen} onOpenChange={setCancelOpen} title="Cancel this build?" description="The running build job will be stopped." confirmLabel="Cancel build" onConfirm={async () => { const next = await api.cancelImageBuild(build.id); setBuild(next); }} />
    </main>
    {helperOpen && helperAvailability && build.status === "Failed" && <HelperPanelBoundary key="images-failed-build-helper" onClose={() => setHelperOpen(false)}><AskHelperPanel placeID="images/failed-build" conversationKey={id} values={{ recipeName: build.recipe, dockerfile: helperRecipe?.dockerfile || "", error: [build.error, logMessage, logs].filter(Boolean).join("\n") }} availability={helperAvailability} onClose={() => setHelperOpen(false)} returnFocusRef={helperButtonRef} /></HelperPanelBoundary>}
    </div>
  );
}
