import React, { useMemo, useRef, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { toolboxMoveSummary, toolboxMoveTargetState } from "./toolboxMoveLogic.js";

export function MoveToolboxImageDialog({ agents, images, initialTarget, sourceReference, prompt, onClose, onMoved }) {
  const [selected, setSelected] = useState(() => new Set(agents.filter((agent) => agent.spec.mode !== "task" && !agent.spec.provisioning && !agent.spec.deleting).map((agent) => agent.spec.id)));
  const targetState = toolboxMoveTargetState(images, sourceReference, initialTarget);
  const [target, setTarget] = useState(targetState.target);
  const [restart, setRestart] = useState(false);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState([]);
  const [current, setCurrent] = useState("");
  const cancelAfterCurrent = useRef(false);
  const byID = useMemo(() => new Map(agents.map((agent) => [agent.spec.id, agent])), [agents]);

  async function move() {
    setBusy(true);
    setResults([]);
    for (const id of selected) {
      const agent = byID.get(id);
      setCurrent(agent?.spec?.name || id);
      try {
        const response = await api.moveToolboxImage({ ids: [id], image: target, restart });
        const result = response.results?.[0] || { id, error: "No result returned" };
        setResults((previous) => [...previous, result]);
      } catch (error) {
        setResults((previous) => [...previous, { id, name: agent?.spec?.name || id, error: error.message }]);
      }
      if (cancelAfterCurrent.current) break;
    }
    setCurrent("");
    setBusy(false);
    onMoved();
  }

  function requestClose() {
    if (busy) {
      cancelAfterCurrent.current = true;
      return;
    }
    onClose();
  }

  return <Dialog open onOpenChange={(open) => !open && requestClose()}>
    <DialogContent size="lg">
      <DialogHeader title="Move agents to another toolbox image" description={[prompt, "Moving an agent also applies waiting chart and Harness settings changes. Restarting ends its live terminal session."].filter(Boolean).join(" ")} />
      <DialogBody className="space-y-4">
        {results.length > 0 && <p className="text-sm font-semibold">{toolboxMoveSummary(results)}</p>}
        {results.length === 0 ? <div className="max-h-64 space-y-2 overflow-auto">
          {agents.map((agent) => {
            const id = agent.spec.id;
            const disabled = agent.spec.mode === "task" || agent.spec.provisioning || agent.spec.deleting;
            const reason = agent.spec.mode === "task" ? "Task mode" : agent.spec.provisioning ? "Provisioning" : agent.spec.deleting ? "Deleting" : "";
            return <label key={id} className="flex items-center gap-2 text-sm">
              <Checkbox checked={selected.has(id)} disabled={disabled || busy} onCheckedChange={(checked) => setSelected((previous) => {
                const next = new Set(previous);
                if (checked) next.add(id); else next.delete(id);
                return next;
              })} />
              <span className="min-w-0 flex-1 truncate">{agent.spec.name}</span>
              <span className="text-xs text-muted-foreground">{agent.spec.owner || "Unowned"} · {agent.phase || "Unknown"}{reason ? ` · ${reason}` : ""}</span>
            </label>;
          })}
        </div> : <div className="space-y-2 text-sm">
          {results.map((result, index) => <p key={`${result.id}-${index}`} className={result.error ? "text-destructive" : "text-muted-foreground"}>{result.name || result.id}: {result.error || (result.skipped ? `Skipped (${result.reason})` : result.restarted ? "Moved and restarted" : "Moved; restart pending")}</p>)}
        </div>}
        {current && <p role="status" className="text-sm text-muted-foreground">Moving {current}…</p>}
        {results.length === 0 && <>
          <label className="grid gap-1 text-sm font-medium">Target image<select className="h-9 rounded-md border border-input bg-background px-3" value={target} onChange={(event) => setTarget(event.target.value)} disabled={busy}><option value="">Choose an image</option>{targetState.options.map((image) => <option key={image.name} value={image.name}>{image.name} · {image.repository}:{image.tag}</option>)}</select></label>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={restart} onCheckedChange={setRestart} disabled={busy} /> Restart now</label>
        </>}
      </DialogBody>
      <DialogFooter>
        <Button variant="secondary" onClick={requestClose}>{busy ? "Stop after current" : results.length ? "Close" : "Cancel"}</Button>
        {results.length === 0 && <Button onClick={move} disabled={busy || selected.size === 0 || !target}>{busy ? "Moving…" : `Move ${selected.size} agent${selected.size === 1 ? "" : "s"}`}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}
