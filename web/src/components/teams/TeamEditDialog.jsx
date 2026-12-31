import React, { useCallback, useMemo, useState } from "react";
import { AlertTriangle, ArrowDownCircle, Plus, X } from "lucide-react";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "../ui/dialog";
import { Input } from "../ui/input";
import { Label } from "../ui/label";
import { teamRiskWarnings, isValidRole, candidateStatus } from "../../lib/teams";

const ROLE_HINT = "Lowercase letters, digits and dashes. The others use the role to ask: <code>ah ask architect \"...\"</code>";

function CandidateRow({ candidate, onAdd, agents }) {
  const status = candidateStatus(candidate);
  const alreadyInTeam = agents.some((a) => a.agentId === candidate.agentId);
  if (alreadyInTeam) return null;

  const isBlocked = !status.ok;
  const needsChat = status.reason === "no-chat";

  return (
    <div className="flex items-center gap-3 px-4 py-2.5 border-b border-border last:border-b-0">
      <span className="font-mono text-sm">{candidate.agentName}</span>
      {!candidate.hasChat && !isBlocked && (
        <span className="text-xs text-muted-foreground">
          Doesn't have Chat. Saving adds it and restarts the agent.
        </span>
      )}
      {isBlocked && (
        <span className="text-xs text-muted-foreground">{status.reason}</span>
      )}
      <div className="ml-auto">
        {!isBlocked && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => onAdd(candidate, needsChat)}
            className="text-accent"
          >
            {needsChat ? "Add with Chat" : "Add"}
          </Button>
        )}
      </div>
    </div>
  );
}

export function TeamEditDialog({ team, instances, teams, user, authMode, onSave, onClose }) {
  const isAdmin = authMode === "none" || user?.role === "admin";
  const isNew = !team?.id;

  const [name, setName] = useState(team?.name || "");
  const [agents, setAgents] = useState(team?.agents || []);
  const [errors, setErrors] = useState({});
  const [saving, setSaving] = useState(false);
  const [savedSteps, setSavedSteps] = useState([]);
  const [savingError, setSavingError] = useState("");
  const [hasUnsaved, setHasUnsaved] = useState(false);

  // Team agent IDs to prevent adding an agent already in another team
  const teamAgentIds = useMemo(() => {
    const ids = new Set();
    for (const t of teams) {
      for (const a of t.agents) {
        ids.add(a.agentId);
      }
    }
    if (team?.id) {
      // Remove agents from the current team so they can be re-added
      for (const a of team.agents) {
        ids.delete(a.agentId);
      }
    }
    return ids;
  }, [teams, team]);

  // Filter to persistent agents with same owner, excluding child agents
  const owner = user?.subject;
  const candidates = useMemo(() => {
    return instances
      .filter((inst) => {
        if (inst.spec.mode === "task") return false;
        if (inst.spec.owner !== owner && !(isAdmin && inst.spec.owner)) return false;
        // Exclude child agents
        if (inst.spec.parentId) return false;
        return true;
      })
      .map((inst) => {
        const inOtherTeam = [...teamAgentIds].includes(inst.spec.id);
        const teamInfo = inOtherTeam
          ? teams.find((t) => t.agents.some((a) => a.agentId === inst.spec.id))
          : null;
        return {
          agentId: inst.spec.id,
          agentName: inst.spec.name,
          agentType: inst.spec.agentType,
          hasChat: inst.spec.capabilities?.some((c) => c.name === "chat"),
          teamId: teamInfo?.id || null,
          teamName: teamInfo?.name || null,
          reason: inst.spec.parentId ? "Child agent" : null,
        };
      })
      .sort((a, b) => a.agentName.localeCompare(b.agentName));
  }, [instances, owner, isAdmin, teamAgentIds, teams]);

  const handleAdd = useCallback((candidate, needsChat) => {
    setAgents((prev) => [...prev, {
      agentId: candidate.agentId,
      role: "",
      description: "",
      addChat: needsChat,
    }]);
  }, []);

  const handleRemove = useCallback((agentId) => {
    setAgents((prev) => prev.filter((a) => a.agentId !== agentId));
    setErrors((prev) => {
      const next = { ...prev };
      delete next[agentId];
      return next;
    });
  }, []);

  const handleRoleChange = useCallback((agentId, value) => {
    setAgents((prev) => prev.map((a) => a.agentId === agentId ? { ...a, role: value } : a));
    setHasUnsaved(true);
  }, []);

  const handleDescriptionChange = useCallback((agentId, value) => {
    setAgents((prev) => prev.map((a) => a.agentId === agentId ? { ...a, description: value } : a));
    setHasUnsaved(true);
  }, []);

  const handleNameChange = useCallback((value) => {
    setName(value);
    setHasUnsaved(true);
  }, []);

  const validate = useCallback(() => {
    const errs = {};
    if (!name.trim()) {
      errs.name = "Name is required.";
    }
    // Check name uniqueness across teams
    const nameLower = name.trim().toLowerCase();
    const dupTeam = teams.find((t) => t.id !== team?.id && t.name.toLowerCase() === nameLower);
    if (dupTeam) {
      errs.name = `Team "${name.trim()}" already exists.`;
    }

    const roles = new Set();
    const agentNames = new Set();
    for (const agent of agents) {
      const key = agent.agentId;
      if (!agent.role.trim()) {
        errs[key] = errs[key] || { role: "Role is required." };
      } else if (!isValidRole(agent.role)) {
        errs[key] = errs[key] || { role: "Role must be lowercase letters, digits and dashes (2+ chars)." };
      } else if (agent.role === "owner") {
        errs[key] = errs[key] || { role: "\"owner\" is a reserved role." };
      } else if (roles.has(agent.role)) {
        errs[key] = errs[key] || { role: `Role "${agent.role}" is already used.` };
      } else {
        roles.add(agent.role);
      }

      // Role must not match another agent's name in the team
      for (const other of agents) {
        if (other.agentId !== agent.agentId && other.role === agent.role) {
          errs[key] = errs[key] || { role: `Role "${agent.role}" matches another agent's role.` };
        }
      }
    }

    setErrors(errs);
    return Object.keys(errs).length === 0;
  }, [name, agents, teams, team]);

  const warnings = useMemo(() => {
    // Get full instance data for agents in this team
    const teamInstances = agents.map((a) => {
      const inst = instances.find((i) => i.spec.id === a.agentId);
      return inst ? { agentId: a.agentId, ...inst.spec } : null;
    }).filter(Boolean);
    return teamRiskWarnings(teamInstances.map((s) => ({ agentId: s.id, spec: s })), instances);
  }, [agents, instances]);

  const handleSave = useCallback(async () => {
    if (!validate()) return;
    setSaving(true);
    setSavingError("");
    setSavedSteps([]);
    try {
      const steps = [];

      // Add Chat capability to agents that need it
      for (const agent of agents) {
        if (!agent.addChat) continue;
        const inst = instances.find((i) => i.spec.id === agent.agentId);
        if (!inst) continue;
        // Check if agent already has chat
        if (inst.spec.capabilities?.some((c) => c.name === "chat")) continue;
        // Add chat capability - this triggers a restart
        await api.updateInstance(inst.spec.id, {
          capabilities: [...(inst.spec.capabilities || []), { name: "chat" }],
        });
        steps.push(`Added Chat to ${inst.spec.name}`);
      }

      // Save the team
      const payload = {
        name: name.trim(),
        agents: agents.map((a) => ({
          agentId: a.agentId,
          role: a.role.trim(),
          description: a.description.trim(),
        })),
      };
      const saved = await onSave(payload);
      steps.push(isNew ? `Team "${saved.name}" created` : `Team "${saved.name}" updated`);
      setSavedSteps(steps);

      if (steps.length > 1) {
        // Show what was done, then close
        setTimeout(onClose, 1500);
      } else {
        onClose();
      }
    } catch (err) {
      setSavingError(err.message);
      if (savedSteps.length > 0) {
        setSavedSteps(savedSteps);
      }
    } finally {
      setSaving(false);
    }
  }, [validate, name, agents, instances, onSave, isNew, onClose, savedSteps]);

  return (
    <Dialog open onOpenChange={(open) => { if (!open && hasUnsaved) { /* handled by leave guard */ } if (!open) onClose(); }}>
      <DialogContent className="max-w-[860px] max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{isNew ? "New team" : `Edit team ${name || team?.name}`}</DialogTitle>
          <p className="text-sm text-muted-foreground">
            Agents in this team can ask each other. A question starts a run that doesn't ask for permissions, like a task.
          </p>
        </DialogHeader>

        {/* Name */}
        <div className="mb-4">
          <Label htmlFor="team-name">Name</Label>
          <Input
            id="team-name"
            value={name}
            onChange={(e) => handleNameChange(e.target.value)}
            placeholder="e.g. payments, website"
            className="mt-1"
            aria-invalid={!!errors.name}
            aria-describedby={errors.name ? "team-name-error" : undefined}
          />
          {errors.name && <p id="team-name-error" className="text-xs text-red-400 mt-1">{errors.name}</p>}
        </div>

        {/* Agents table */}
        <div className="mb-4">
          <Label>Agents</Label>
          <div className="border border-border rounded-lg overflow-hidden mt-1">
            {agents.length === 0 ? (
              <p className="px-4 py-3 text-sm text-muted-foreground">No agents added yet.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full">
                  <thead>
                    <tr className="border-b border-border">
                      <th className="text-left px-4 py-2 text-xs font-medium text-muted-foreground">Agent</th>
                      <th className="text-left px-4 py-2 text-xs font-medium text-muted-foreground w-[150px]">Role</th>
                      <th className="text-left px-4 py-2 text-xs font-medium text-muted-foreground">What the others should know about it</th>
                      <th className="w-[80px]" />
                    </tr>
                  </thead>
                  <tbody>
                    {agents.map((agent) => (
                      <tr key={agent.agentId} className="border-b border-border last:border-b-0">
                        <td className="px-4 py-2 font-mono text-sm">{agent.agentName || agent.agentId}</td>
                        <td className="px-4 py-2">
                          <Input
                            value={agent.role}
                            onChange={(e) => handleRoleChange(agent.agentId, e.target.value)}
                            placeholder="e.g. architect"
                            aria-label={`Role of ${agent.agentId}`}
                            className="h-8"
                            aria-invalid={!!errors[agent.agentId]?.role}
                          />
                          {errors[agent.agentId]?.role && (
                            <p className="text-xs text-red-400 mt-0.5">{errors[agent.agentId].role}</p>
                          )}
                        </td>
                        <td className="px-4 py-2">
                          <Input
                            value={agent.description}
                            onChange={(e) => handleDescriptionChange(agent.agentId, e.target.value)}
                            placeholder="What they can do"
                            aria-label={`Description of ${agent.agentId}`}
                            className="h-8"
                          />
                        </td>
                        <td className="px-4 py-2 text-right">
                          <Button variant="ghost" size="sm" onClick={() => handleRemove(agent.agentId)} aria-label={`Remove ${agent.agentId}`}>
                            <X className="h-4 w-4" />
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
          <p className="text-xs text-muted-foreground mt-1" dangerouslySetInnerHTML={{ __html: ROLE_HINT }} />
        </div>

        {/* Add agent picker */}
        <div className="mb-4">
          <Label>Add an agent</Label>
          <div className="border border-border rounded-lg overflow-hidden mt-1">
            {candidates.map((c) => (
              <CandidateRow key={c.agentId} candidate={c} onAdd={handleAdd} agents={agents} />
            ))}
            {candidates.length === 0 && (
              <p className="px-4 py-3 text-sm text-muted-foreground">No agents available to add.</p>
            )}
          </div>
          <p className="text-xs text-muted-foreground mt-1">
            Removing an agent closes its conversations with the others. You can still read them. Only persistent agents can be in a team, and no agents that were created by another agent.
          </p>
        </div>

        {/* Combined rights warning */}
        {warnings.length > 0 && (
          <div className="flex items-start gap-3 rounded-lg border border-amber-400/50 bg-amber-400/5 px-4 py-3 mb-4">
            <AlertTriangle className="h-4 w-4 text-amber-400 shrink-0 mt-0.5" />
            <div>
              <p className="text-sm font-medium text-amber-400">A team combines the rights of its agents</p>
              <p className="text-xs text-muted-foreground mt-1">
                {warnings.map((w) => `${w.agentName} has ${w.capabilities.join(", ")}`).join("; ")}. The others can ask it to use them. Put agents together only if that's fine.
              </p>
            </div>
          </div>
        )}

        {/* Saved steps info */}
        {savedSteps.length > 0 && (
          <div className="text-xs text-muted-foreground mb-2">
            {savedSteps.map((step, i) => (
              <div key={i}>{step}.</div>
            ))}
          </div>
        )}

        {savingError && <p className="text-sm text-red-400 mb-4">{savingError}</p>}

        <div className="flex justify-end gap-3 mt-6">
          <Button variant="ghost" onClick={onClose} disabled={saving}>Cancel</Button>
          <Button onClick={handleSave} disabled={saving || agents.length === 0}>
            {saving ? "Saving…" : "Save"}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
