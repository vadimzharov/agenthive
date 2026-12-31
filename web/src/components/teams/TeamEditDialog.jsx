import React, { useCallback, useEffect, useMemo, useState } from "react";
import { AlertTriangle, X } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogBody, DialogFooter } from "../ui/dialog";
import { Input } from "../ui/input";
import { Field, Hint } from "../ui/label";
import { teamRiskWarnings, isValidRole, candidateStatus } from "../../lib/teams";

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
  const [savingError, setSavingError] = useState("");
  const [hasUnsaved, setHasUnsaved] = useState(false);
  const [closing, setClosing] = useState(false);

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

  // Fetch candidates from the API (only user's own persistent agents)
  const [candidates, setCandidates] = useState([]);
  const [candidatesLoading, setCandidatesLoading] = useState(true);

  useEffect(() => {
    let active = true;
    setCandidatesLoading(true);
    api.getTeamCandidates().then((list) => {
      if (active) setCandidates(list || []);
    }).catch(() => {
      if (active) setCandidates([]);
    }).finally(() => {
      if (active) setCandidatesLoading(false);
    });
    return () => { active = false; };
  }, []);

  // Filter out candidates with a reason (not available) and those already in the agents list
  const availableCandidates = useMemo(() => {
    return candidates
      .filter((c) => !c.reason && !agents.some((a) => a.agentId === c.agentId))
      .sort((a, b) => a.agentName.localeCompare(b.agentName));
  }, [candidates, agents]);

  const handleAdd = useCallback((candidate, needsChat) => {
    setAgents((prev) => [...prev, {
      agentId: candidate.agentId,
      agentName: candidate.agentName,
      role: "",
      description: "",
      addChat: needsChat,
    }]);
    setHasUnsaved(true);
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
    const trimmed = name.trim();
    if (!trimmed) {
      errs.name = "Name is required.";
    } else if (trimmed.length > 63) {
      errs.name = "Name must be at most 63 characters.";
    }
    // Check name uniqueness across teams
    const nameLower = trimmed.toLowerCase();
    const dupTeam = teams.find((t) => t.id !== team?.id && t.name.toLowerCase() === nameLower);
    if (dupTeam) {
      errs.name = `Team "${trimmed}" already exists.`;
    }

    // Max 20 agents
    if (agents.length > 20) {
      errs.maxAgents = "A team can have at most 20 agents.";
    }

    const roles = new Set();
    for (const agent of agents) {
      const key = agent.agentId;
      const agentErrs = {};
      const role = agent.role.trim();
      if (!role) {
        agentErrs.role = "Role is required.";
      } else if (!isValidRole(role)) {
        agentErrs.role = "Role must be lowercase letters, digits and dashes (1–40 chars).";
      } else if (roles.has(role)) {
        agentErrs.role = `Role "${role}" is already used.`;
      } else {
        roles.add(role);
      }
      // Role must not match another agent's name in the team
      if (role && agents.some((a) => a.agentId !== agent.agentId && a.agentName === role)) {
        agentErrs.role = `Role "${role}" matches another agent's name.`;
      }
      // Description length
      if (agent.description.length > 300) {
        agentErrs.description = "Description must be at most 300 characters.";
      }
      if (Object.keys(agentErrs).length > 0) {
        errs[key] = agentErrs;
      }
    }

    setErrors(errs);
    return Object.keys(errs).length === 0;
  }, [name, agents, teams, team]);

  const warnings = useMemo(() => {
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
    const chatAdded = [];
    try {
      // Add Chat capability to agents that need it, reading each fresh
      for (const agent of agents) {
        if (!agent.addChat) continue;
        try {
          const fresh = await api.getInstance(agent.agentId);
          if (fresh?.spec?.capabilities?.chat != null) continue;
          await api.updateInstance(agent.agentId, {
            capabilities: { ...(fresh?.spec?.capabilities || {}), chat: {} },
          });
          chatAdded.push(agent.agentName || agent.agentId);
        } catch (err) {
          setSavingError(`Failed to add Chat to ${agent.agentName || agent.agentId}: ${err.message}`);
          return;
        }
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
      await onSave(payload);
      onClose();
    } catch (err) {
      if (chatAdded.length > 0) {
        setSavingError(`Chat was added to ${chatAdded.join(", ")}, but the team could not be saved: ${err.message}`);
      } else {
        setSavingError(err.message);
      }
    } finally {
      setSaving(false);
    }
  }, [validate, name, agents, onSave, onClose]);

  const handleClose = () => {
    if (hasUnsaved && !closing) {
      if (window.confirm("You have unsaved changes. Discard them?")) {
        setClosing(true);
        onClose();
      }
    } else {
      onClose();
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open) handleClose(); }}>
      <DialogContent className="max-w-[860px] max-h-[90vh] overflow-y-auto">
        <DialogHeader
          title={isNew ? "New team" : `Edit team ${name || team?.name}`}
          description="Agents in this team can ask each other. A question starts a run that doesn't ask for permissions, like a task."
        />

        <DialogBody>
          {/* Name */}
          <Field label="Name">
            <Input
              value={name}
              onChange={(e) => handleNameChange(e.target.value)}
              placeholder="e.g. payments, website"
              aria-invalid={!!errors.name}
            />
            {errors.name && <p className="text-xs text-red-400 mt-0.5">{errors.name}</p>}
          </Field>

          {/* Agents table */}
          <div role="group" aria-labelledby="teams-agents-label" className="block my-3 text-sm">
            <span id="teams-agents-label" className="font-medium text-foreground">Agents</span>
            <div className="border border-border rounded-lg overflow-hidden mt-1">
              {agents.length === 0 ? (
                <p className="px-4 py-3 text-sm text-muted-foreground">No agents added yet.</p>
              ) : (
                <>
                  {/* Desktop: table layout */}
                  <div className="hidden sm:block overflow-x-auto">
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
                                aria-label={`Role of ${agent.agentName || agent.agentId}`}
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
                                aria-label={`Description of ${agent.agentName || agent.agentId}`}
                                className="h-8"
                                aria-invalid={!!errors[agent.agentId]?.description}
                              />
                              {errors[agent.agentId]?.description && (
                                <p className="text-xs text-red-400 mt-0.5">{errors[agent.agentId].description}</p>
                              )}
                            </td>
                            <td className="px-4 py-2 text-right">
                              <Button variant="ghost" size="sm" onClick={() => handleRemove(agent.agentId)} aria-label={`Remove ${agent.agentName || agent.agentId}`} className="min-h-10 min-w-10">
                                <X className="h-4 w-4" />
                              </Button>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                  {/* Phone: block layout */}
                  <div className="sm:hidden divide-y divide-border">
                    {agents.map((agent) => (
                      <div key={agent.agentId} className="px-4 py-3 space-y-2">
                        <div className="flex items-center justify-between">
                          <span className="font-mono text-sm font-medium">{agent.agentName || agent.agentId}</span>
                          <Button variant="ghost" size="sm" onClick={() => handleRemove(agent.agentId)} aria-label={`Remove ${agent.agentName || agent.agentId}`} className="min-h-10 min-w-10">
                            <X className="h-4 w-4" />
                          </Button>
                        </div>
                        <div>
                          <label className="text-xs text-muted-foreground">Role</label>
                          <Input
                            value={agent.role}
                            onChange={(e) => handleRoleChange(agent.agentId, e.target.value)}
                            placeholder="e.g. architect"
                            aria-label={`Role of ${agent.agentName || agent.agentId}`}
                            aria-invalid={!!errors[agent.agentId]?.role}
                          />
                          {errors[agent.agentId]?.role && (
                            <p className="text-xs text-red-400 mt-0.5">{errors[agent.agentId].role}</p>
                          )}
                        </div>
                        <div>
                          <label className="text-xs text-muted-foreground">Description</label>
                          <Input
                            value={agent.description}
                            onChange={(e) => handleDescriptionChange(agent.agentId, e.target.value)}
                            placeholder="What they can do"
                            aria-label={`Description of ${agent.agentName || agent.agentId}`}
                            aria-invalid={!!errors[agent.agentId]?.description}
                          />
                          {errors[agent.agentId]?.description && (
                            <p className="text-xs text-red-400 mt-0.5">{errors[agent.agentId].description}</p>
                          )}
                        </div>
                      </div>
                    ))}
                  </div>
                </>
              )}
            </div>
            <Hint>Lowercase letters, digits and dashes. The others use the role to ask: <code className="rounded bg-muted px-1 py-0.5 text-xs">ah ask architect "..."</code></Hint>
          </div>

          {/* Add agent picker */}
          <div role="group" aria-labelledby="teams-add-label" className="block my-3 text-sm">
            <span id="teams-add-label" className="font-medium text-foreground">Add an agent</span>
            <div className="border border-border rounded-lg overflow-hidden mt-1">
              {candidatesLoading ? (
                <p className="px-4 py-3 text-sm text-muted-foreground">Loading…</p>
              ) : availableCandidates.length === 0 ? (
                <p className="px-4 py-3 text-sm text-muted-foreground">No agents available to add.</p>
              ) : (
                availableCandidates.map((c) => (
                  <CandidateRow key={c.agentId} candidate={c} onAdd={handleAdd} agents={agents} />
                ))
              )}
            </div>
            <Hint>
              Removing an agent closes its conversations with the others. You can still read them. Only persistent agents can be in a team, and no agents that were created by another agent.
            </Hint>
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

          {errors.maxAgents && <p className="text-sm text-red-400 mt-2">{errors.maxAgents}</p>}
          {savingError && <p className="text-sm text-red-400 mt-2">{savingError}</p>}
        </DialogBody>

        <DialogFooter>
          <Button variant="ghost" onClick={handleClose} disabled={saving}>Cancel</Button>
          <Button onClick={handleSave} disabled={saving || agents.length === 0}>
            {saving ? "Saving…" : "Save"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
