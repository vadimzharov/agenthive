import React, { useEffect, useState } from "react";
import { AlertTriangle, X } from "lucide-react";
import { api } from "../../lib/api";
import { candidateOffer, namesText, risksText, teamProblems, teamRiskWarnings } from "../../lib/teams";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogBody, DialogFooter } from "../ui/dialog";
import { Input } from "../ui/input";
import { Field, Hint } from "../ui/label";

const Problem = ({ children }) => (children ? <p role="alert" className="mt-1 text-xs text-destructive">{children}</p> : null);

// One agent of the team. On a phone the fields are below each other.
function AgentRow({ agent, problems = {}, onChange, onRemove }) {
  return (
    <div className="grid grid-cols-[1fr_auto] items-start gap-x-3 gap-y-2 px-4 py-3 sm:grid-cols-[150px_150px_1fr_auto]">
      <span className="min-w-0 self-center font-mono text-sm [overflow-wrap:anywhere] sm:self-start sm:pt-2">{agent.agentName}</span>
      <div className="order-3 col-span-2 sm:order-none sm:col-span-1">
        <Input value={agent.role} onChange={(e) => onChange({ role: e.target.value })} placeholder="Role, e.g. architect" aria-label={`Role of ${agent.agentName}`} aria-invalid={!!problems.role} autoCapitalize="none" />
        <Problem>{problems.role}</Problem>
      </div>
      <div className="order-4 col-span-2 sm:order-none sm:col-span-1">
        <Input value={agent.description || ""} onChange={(e) => onChange({ description: e.target.value })} placeholder="What the others should know about it" aria-label={`What the others should know about ${agent.agentName}`} aria-invalid={!!problems.description} />
        <Problem>{problems.description}</Problem>
        {agent.addChat && <p className="mt-1 text-xs text-muted-foreground">Saving adds Chat and restarts this agent.</p>}
      </div>
      <Button type="button" variant="ghost" className="min-h-10 min-w-10 px-0 sm:-mt-0.5" onClick={onRemove} aria-label={`Remove ${agent.agentName}`}><X className="h-4 w-4" /></Button>
    </div>
  );
}

function CandidateRow({ candidate, onAdd }) {
  const { offer, reason } = candidateOffer(candidate);
  return (
    <div className="flex min-h-12 items-center gap-3 px-4 py-1.5">
      <div className={`min-w-0 flex-1 sm:flex sm:items-baseline sm:gap-3 ${offer === "blocked" ? "opacity-60" : ""}`}>
        <span className="font-mono text-sm [overflow-wrap:anywhere]">{candidate.agentName}</span>
        {(reason || offer === "add-chat") && <p className="text-xs text-muted-foreground">{reason || "Doesn't have Chat. Saving adds it and restarts the agent."}</p>}
      </div>
      {offer !== "blocked" && <Button type="button" variant="secondary" className="min-h-10 shrink-0 px-3" onClick={() => onAdd(offer === "add-chat")} aria-label={`Add ${candidate.agentName}`}>{offer === "add-chat" ? "Add with Chat" : "Add"}</Button>}
    </div>
  );
}

// Creates a team (`team` without an id) or changes one.
export function TeamEditDialog({ team, teams, instances, onSave, onClose }) {
  const isNew = !team.id;
  const [name, setName] = useState(team.name);
  const [agents, setAgents] = useState(team.agents);
  const [changed, setChanged] = useState(false);
  const [checked, setChecked] = useState(false); // problems show after the first Save
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [candidates, setCandidates] = useState(null);
  const [candidatesError, setCandidatesError] = useState("");

  useEffect(() => {
    let active = true;
    api.getTeamCandidates()
      .then((list) => { if (active) setCandidates(list); })
      .catch((err) => { if (active) setCandidatesError(err.message); });
    return () => { active = false; };
  }, []);

  const change = (update) => { setChanged(true); setAgents(update); };
  const problems = checked ? teamProblems({ id: team.id, name, agents }, teams) : null;
  const risks = teamRiskWarnings(agents, instances);
  // Children never fit. An agent that was just removed from this team does.
  const offered = candidates?.filter((c) => !c.reason && !agents.some((a) => a.agentId === c.agentId))
    .map((c) => (c.teamId === team.id ? { ...c, teamId: "" } : c));

  const close = () => {
    if (saving || (changed && !window.confirm("Discard your unsaved changes?"))) return;
    onClose();
  };

  async function save() {
    setChecked(true);
    setError("");
    if (teamProblems({ id: team.id, name, agents }, teams)) return;
    setSaving(true);
    const withChat = [];
    try {
      for (const agent of agents.filter((a) => a.addChat)) {
        // The map replaces the agent's capabilities, so read them just before.
        const { spec } = await api.getInstance(agent.agentId);
        if (!spec.capabilities?.chat) await api.updateInstance(agent.agentId, { capabilities: { ...spec.capabilities, chat: {} } });
        withChat.push(agent.agentName);
      }
      await onSave({ name: name.trim(), agents: agents.map((a) => ({ agentId: a.agentId, role: a.role.trim(), description: (a.description || "").trim() })) });
    } catch (err) {
      setError(withChat.length ? `The team isn't saved, but Chat was added to ${namesText(withChat)}. ${err.message}` : err.message);
      setSaving(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent size="xl">
        <DialogHeader
          title={isNew ? "New team" : `Edit team ${team.name}`}
          description="Agents in this team can ask each other. A question starts a run that doesn't ask for permissions, like a task."
        />
        <DialogBody>
          <Field label="Name">
            <Input value={name} onChange={(e) => { setChanged(true); setName(e.target.value); }} placeholder="e.g. payments" aria-invalid={!!problems?.name} />
            <Problem>{problems?.name}</Problem>
          </Field>

          <div role="group" aria-labelledby="team-agents" className="my-4 text-sm">
            <h3 id="team-agents" className="font-medium">Agents</h3>
            <div className="mb-1.5 mt-1 divide-y divide-border rounded-lg border border-border">
              {agents.length === 0 && <p className="px-4 py-3 text-muted-foreground">No agents yet. Add them below.</p>}
              {agents.map((agent) => (
                <AgentRow
                  key={agent.agentId}
                  agent={agent}
                  problems={problems?.byAgent[agent.agentId]}
                  onChange={(update) => change((all) => all.map((a) => (a.agentId === agent.agentId ? { ...a, ...update } : a)))}
                  onRemove={() => change((all) => all.filter((a) => a.agentId !== agent.agentId))}
                />
              ))}
            </div>
            <Problem>{problems?.agents}</Problem>
            <Hint>The others use the role to ask: <code className="rounded bg-muted px-1 py-0.5">ah ask architect &quot;…&quot;</code>. Use lowercase letters, digits and dashes.</Hint>
          </div>

          <div role="group" aria-labelledby="team-add" className="my-4 text-sm">
            <h3 id="team-add" className="font-medium">Add an agent</h3>
            <div className="mb-1.5 mt-1 max-h-60 divide-y divide-border overflow-y-auto rounded-lg border border-border scrollbar-thin">
              {candidatesError && <p role="alert" className="px-4 py-3 text-destructive">Your agents couldn&apos;t be loaded. {candidatesError}</p>}
              {!offered && !candidatesError && <p className="px-4 py-3 text-muted-foreground">Loading…</p>}
              {offered?.length === 0 && <p className="px-4 py-3 text-muted-foreground">You have no other agents to add.</p>}
              {offered?.map((c) => (
                <CandidateRow key={c.agentId} candidate={c} onAdd={(addChat) => change((all) => [...all, { agentId: c.agentId, agentName: c.agentName, role: "", description: "", addChat }])} />
              ))}
            </div>
            <Hint>Removing an agent closes its conversations with the others. You can still read them. Only persistent agents can be in a team, and no agents that were created by another agent.</Hint>
          </div>

          {risks.length > 0 && (
            <div className="flex items-start gap-3 rounded-lg border border-amber-400/50 bg-amber-400/5 px-4 py-3 text-sm">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-400" aria-hidden="true" />
              <div>
                <p className="font-medium">A team combines the rights of its agents</p>
                <p className="mt-1 text-xs text-muted-foreground">{risksText(risks)} The others can ask them to use that. Put agents together only if that&apos;s fine.</p>
              </div>
            </div>
          )}
          {error && <p role="alert" className="mt-3 text-sm text-destructive [overflow-wrap:anywhere]">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="secondary" onClick={close} disabled={saving}>Cancel</Button>
          <Button type="button" onClick={save} disabled={saving || (isNew && agents.length === 0)}>{saving ? "Saving…" : "Save"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
