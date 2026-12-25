import React, { useMemo, useRef, useState } from "react";
import { api } from "../../lib/api";
import { ownerLabel } from "../../lib/owner";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { OpencodeUpgradeWarning } from "../OpencodeUpgradeWarning.jsx";
import { agentCountLabel, selectedAgentImageWarnings, toolboxAgentSelectable, toolboxAgentSkipReason, toolboxMoveResultText, toolboxMoveSummary, toolboxMoveTargetState } from "./toolboxMoveLogic.js";

export function MoveToolboxImageDialog({ agents, images, initialTarget, sourceReference, prompt, onClose, onMoved }) {
  const [selected, setSelected] = useState(() => new Set(agents.filter(toolboxAgentSelectable).map((agent) => agent.spec.id)));
  const targetState = toolboxMoveTargetState(images, sourceReference, initialTarget);
  const [target, setTarget] = useState(targetState.target);
  const [restart, setRestart] = useState(false);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState([]);
  const [notMoved, setNotMoved] = useState(0);
  const [current, setCurrent] = useState("");
  const cancelAfterCurrent = useRef(false);
  const byID = useMemo(() => new Map(agents.map((agent) => [agent.spec.id, agent])), [agents]);
  const imageWarnings = selectedAgentImageWarnings(agents, selected);

  async function move() {
    setBusy(true);
    setResults([]);
    setNotMoved(0);
    const ids = [...selected];
    let processed = 0;
    for (const id of ids) {
      const agent = byID.get(id);
      setCurrent(agent?.spec?.name || id);
      try {
        const response = await api.moveToolboxImage({ ids: [id], image: target, restart });
        const result = response.results?.[0] || { id, error: "No result returned" };
        setResults((previous) => [...previous, result]);
      } catch (error) {
        setResults((previous) => [...previous, { id, name: agent?.spec?.name || id, error: error.message }]);
      }
      processed++;
      if (cancelAfterCurrent.current) break;
    }
    setNotMoved(ids.length - processed);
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
      <DialogHeader title="Move agents to another toolbox image" description={[prompt, "Moved agents follow the selected image: later changes to it show as Update available.", "Moving an agent also applies waiting chart and Harness settings changes. Restarting ends its live terminal session."].filter(Boolean).join(" ")} />
      <DialogBody className="space-y-4">
        {results.length === 0 && imageWarnings.length > 0 && <div className="space-y-2">
          {imageWarnings.map(({ key, change, names }) => <div key={key} className="space-y-1">
            <p className="text-sm font-semibold">Affects {agentCountLabel(names.length)}: {names.join(", ")}</p>
            <OpencodeUpgradeWarning change={change} />
            <p className="text-xs text-muted-foreground">Without restarting now, this happens at the agent's next start.</p>
          </div>)}
        </div>}
        {results.length > 0 && <p className="text-sm font-semibold">{toolboxMoveSummary(results, notMoved)}</p>}
        {results.length === 0 ? <div className="max-h-64 space-y-2 overflow-auto">
          {agents.map((agent) => {
            const id = agent.spec.id;
            const disabled = !toolboxAgentSelectable(agent);
            const reason = toolboxAgentSkipReason(agent);
            return <label key={id} className="flex items-center gap-2 text-sm">
              <Checkbox checked={selected.has(id)} disabled={disabled || busy} onCheckedChange={(checked) => setSelected((previous) => {
                const next = new Set(previous);
                if (checked) next.add(id); else next.delete(id);
                return next;
              })} />
              <span className="min-w-0 flex-1 truncate">{agent.spec.name}</span>
              <span className="text-xs text-muted-foreground">{ownerLabel(agent.spec.owner)} · {agent.phase || "Unknown"}{reason ? ` · ${reason}` : ""}</span>
            </label>;
          })}
        </div> : <div className="space-y-2 text-sm">
          {results.map((result, index) => <p key={`${result.id}-${index}`} className={result.error && !result.updated ? "text-destructive" : "text-muted-foreground"}>{result.name || result.id}: {toolboxMoveResultText(result, byID.get(result.id))}</p>)}
        </div>}
        {current && <p role="status" className="text-sm text-muted-foreground">Moving {current}…</p>}
        {results.length === 0 && <>
          <label className="block space-y-1 text-sm font-medium"><span>Target image</span><select className="h-9 w-full min-w-0 rounded-md border border-input bg-background px-3" value={target} onChange={(event) => setTarget(event.target.value)} disabled={busy}><option value="">Choose an image</option>{targetState.options.map((image) => <option key={image.name} value={image.name}>{image.name} · {image.repository}:{image.tag}</option>)}</select></label>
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
