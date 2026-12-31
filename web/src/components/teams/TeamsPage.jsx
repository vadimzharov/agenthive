import React, { useCallback, useEffect, useState } from "react";
import { MessageSquare, Plus, Trash2, Users } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { PageHeader } from "../ui/PageHeader";
import { Card } from "../ui/card";
import { Table, Thead, Tbody, Tr, Th, Td } from "../ui/table";
import { DOCS } from "../../lib/docsLinks";
import { AskHelperControl } from "../helper/AskHelperControl";
import { TeamEditDialog } from "./TeamEditDialog";
import { TeamDeleteDialog } from "./TeamDeleteDialog";

const Docs = () => <a href={DOCS.teamsPage} target="_blank" rel="noopener" className="text-accent hover:underline">Documentation</a>;

function StatusTag({ status }) {
  const cls = status === "running" ? "text-emerald-400 border-emerald-400/45"
    : status === "busy" ? "text-sky-400 border-sky-400/45"
    : status === "starting" ? "text-amber-400 border-amber-400/45"
    : "text-muted-foreground border-border";
  return (
    <span className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium ${cls}`}>
      {status === "starting" && <span className="h-1.5 w-1.5 rounded-full bg-amber-400 animate-pulse" />}
      {status === "running" ? "Running" : status === "busy" ? "Busy" : status === "starting" ? "Starting" : "Stopped"}
    </span>
  );
}

function TeamCard({ team, instances, onNavigate, onOpenChat, onEdit, onDelete, user, authMode, onUpdate }) {
  const isAdmin = authMode === "none" || user?.role === "admin";
  const canManage = isAdmin || team.owner === user?.subject;

  return (
    <Card className="mb-4">
      <header className="flex items-center gap-3 px-5 py-4">
        <div className="min-w-0">
          <h3 className="font-semibold truncate">{team.name}</h3>
          {team.owner !== user?.subject && (
            <p className="text-xs text-muted-foreground">Owner: {team.owner}</p>
          )}
        </div>
        <div className="ml-auto flex items-center gap-2 shrink-0">
          <Button variant="ghost" size="sm" onClick={() => onOpenChat(team.id)} title="Open conversations in Chat">
            <MessageSquare className="h-4 w-4" />
            <span className="hidden sm:inline">Conversations</span>
          </Button>
          {canManage && (
            <>
              <Button variant="ghost" size="sm" onClick={() => onEdit(team)} className="min-h-10">
                Edit
              </Button>
              <Button variant="ghost" size="sm" onClick={() => onDelete(team)} aria-label={`Delete team ${team.name}`} className="min-h-10 min-w-10">
                <Trash2 className="h-4 w-4" />
              </Button>
            </>
          )}
        </div>
      </header>
      <div className="overflow-x-auto">
        {/* Desktop: table layout */}
        <div className="hidden sm:block">
          <Table>
            <Thead>
              <Tr>
                <Th className="w-[130px]">Role</Th>
                <Th className="w-[150px]">Agent</Th>
                <Th className="w-[120px]">Status</Th>
                <Th>What the others know about it</Th>
              </Tr>
            </Thead>
            <Tbody>
              {team.agents.map((agent) => (
                <Tr key={agent.agentId}>
                  <Td className="font-medium">{agent.role}</Td>
                  <Td className="font-mono text-sm">
                    <button
                      type="button"
                      onClick={() => onNavigate({ type: "agent", id: agent.agentId, tab: "terminal" })}
                      className="text-accent hover:underline"
                    >
                      {agent.agentName}
                    </button>
                  </Td>
                  <Td>
                    <StatusTag status={agent.status} />
                  </Td>
                  <Td className="text-sm text-muted-foreground max-w-[300px]">
                  {agent.description}
                  {agent.needsUpdate && (
                    <div className="mt-1 flex items-center gap-1.5 text-amber-400 text-xs">
                      <svg className="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                        <circle cx="12" cy="12" r="10" />
                        <path d="m16 12-4-4-4 4M12 16V8" />
                      </svg>
                      Update this agent, then it can talk to its team.{" "}
                      <button type="button" onClick={() => { const inst = instances.find(i => i.spec.id === agent.agentId); if (inst && onUpdate) onUpdate(inst); else onNavigate({ type: "agent", id: agent.agentId, tab: "status" }); }} className="underline">
                        Update
                      </button>
                    </div>
                  )}
                  {!agent.hasChat && (
                    <div className="mt-1 text-xs text-muted-foreground">
                      This agent doesn't have Chat.
                    </div>
                  )}
                </Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
        </div>
        {/* Phone: block layout */}
        <div className="sm:hidden divide-y divide-border">
          {team.agents.map((agent) => (
            <div key={agent.agentId} className="px-4 py-3 space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="font-medium">{agent.role}</span>
                <StatusTag status={agent.status} />
              </div>
              <div className="flex items-center justify-between">
                <button
                  type="button"
                  onClick={() => onNavigate({ type: "agent", id: agent.agentId, tab: "terminal" })}
                  className="font-mono text-sm text-accent hover:underline"
                >
                  {agent.agentName}
                </button>
              </div>
              {agent.description && (
                <p className="text-sm text-muted-foreground">{agent.description}</p>
              )}
              {agent.needsUpdate && (
                <p className="text-xs text-amber-400">
                  Update this agent, then it can talk to its team.{" "}
                  <button type="button" onClick={() => { const inst = instances.find(i => i.spec.id === agent.agentId); if (inst && onUpdate) onUpdate(inst); else onNavigate({ type: "agent", id: agent.agentId, tab: "status" }); }} className="underline">
                    Update
                  </button>
                </p>
              )}
              {!agent.hasChat && (
                <p className="text-xs text-muted-foreground">This agent doesn't have Chat.</p>
              )}
            </div>
          ))}
        </div>
      </div>
    </Card>
  );
}

function EmptyState({ onCreateTeam }) {
  return (
    <div className="flex flex-1 items-center justify-center px-4 py-12">
      <div className="text-center max-w-md">
        <Users className="mx-auto h-10 w-10 text-muted-foreground mb-4" aria-hidden="true" />
        <h3 className="text-lg font-semibold mb-2">No teams yet</h3>
        <p className="text-sm text-muted-foreground mb-1">
          Put agents in a team and give each a role, such as architect, developer or reviewer. They can then ask each other instead of you.
        </p>
        <p className="text-sm text-muted-foreground mb-5">
          You can read along in Chat.
        </p>
        <Button onClick={onCreateTeam} className="min-h-10">
          <Plus className="h-4 w-4" />
          New team
        </Button>
      </div>
    </div>
  );
}

// Notice shown when chat is off or unavailable.
function Notice({ title, children }) {
  return (
    <div className="flex flex-1 items-center justify-center px-4 py-12">
      <div className="text-center max-w-md">
        <Users className="mx-auto h-10 w-10 text-muted-foreground mb-4" aria-hidden="true" />
        <h3 className="text-lg font-semibold mb-2">{title}</h3>
        <div className="space-y-2 text-sm text-muted-foreground">{children}</div>
      </div>
    </div>
  );
}

export function TeamsPage({ instances, user, authMode, onNavigate, chatStatus, onCreateHelper, onUpdate }) {
  const isAdmin = authMode === "none" || user?.role === "admin";
  const [teams, setTeams] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const enabled = !!chatStatus?.enabled;

  const [lastTeams, setLastTeams] = useState([]);

  const refresh = useCallback(async () => {
    try {
      const data = await api.listTeams();
      setTeams(data);
      setLastTeams(data);
      setError("");
    } catch (err) {
      setError(err.message);
      // Keep the last known list so the page isn't blank
      setTeams(lastTeams);
    } finally {
      // Only show loading the first time
      setLoading(false);
    }
  }, [lastTeams]);

  useEffect(() => { refresh(); }, [refresh]);

  // Poll for updates every 10s (like the instances poll), but don't refresh
  // while the edit dialog is open
  useEffect(() => {
    if (editing) return;
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") refresh();
    }, 10000);
    return () => clearInterval(timer);
  }, [editing, refresh]);

  const notInTeam = instances
    .filter((inst) => {
      if (inst.spec.mode === "task") return false;
      // Check if this agent is in any team
      const inTeam = teams.some((t) => t.agents.some((a) => a.agentId === inst.spec.id));
      return !inTeam;
    })
    .map((inst) => inst.spec.name);

  const help = (
    <AskHelperControl compact isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="teams/list" conversationKey="teams-page" values={{
      teamCount: teams.length,
      agentCount: instances.filter((i) => i.spec.mode !== "task").length,
      message: error || "",
    }} />
  );

  // Chat status unknown: show loading
  if (chatStatus === null || chatStatus === undefined) {
    return (
      <div className="flex flex-col">
        <PageHeader
          title="Teams"
          subtitle={<>Agents in a team can ask each other questions and hand over work. <Docs /></>}
          actions={help}
        />
        <p className="flex-1 py-20 text-center text-sm text-muted-foreground">Loading…</p>
      </div>
    );
  }

  // Chat unavailable (enabled but service down)
  if (enabled && !chatStatus?.available) {
    return (
      <div className="flex flex-col">
        <PageHeader
          title="Teams"
          subtitle={<>Agents in a team can ask each other questions and hand over work. <Docs /></>}
          actions={help}
        />
        <Notice title="Chat isn't available right now">
          <p>{chatStatus?.reason || "The Chat service is temporarily unavailable."}</p>
          <p>Teams will appear when Chat is back.</p>
        </Notice>
      </div>
    );
  }

  // Chat off
  if (!enabled) {
    return (
      <div className="flex flex-col">
        <PageHeader
          title="Teams"
          subtitle={<>Agents in a team can ask each other questions and hand over work. <Docs /></>}
          actions={help}
        />
        <Notice title="Teams needs Chat">
          <p>Teams requires the Chat service to be enabled. An administrator turns it on with <code className="rounded bg-muted px-1 py-0.5 text-xs">chat.enabled</code> in the Helm chart, with sign-in on.</p>
          <p>Existing teams are kept when Chat is turned off.</p>
        </Notice>
      </div>
    );
  }

  return (
    <div className="flex flex-col">
      <PageHeader
        title="Teams"
        subtitle={<>Agents in a team can ask each other questions and hand over work. <Docs /></>}
        actions={<>
          {help}
          <Button onClick={() => setEditing({ name: "", agents: [] })} className="min-h-10">
            <Plus className="h-4 w-4" />
            New team
          </Button>
        </>}
      />

      {loading ? (
        <p className="flex-1 py-20 text-center text-sm text-muted-foreground">Loading…</p>
      ) : error ? (
        <div className="flex flex-1 items-center justify-center px-4 py-12">
          <div className="text-center max-w-md">
            <p className="text-sm text-red-400 mb-3">{error}</p>
            <Button variant="ghost" onClick={refresh}>Try again</Button>
          </div>
        </div>
      ) : teams.length === 0 ? (
        <EmptyState onCreateTeam={() => setEditing({ name: "", agents: [] })} />
      ) : (
        <>
          {teams.map((team) => (
            <TeamCard
              key={team.id}
              team={team}
              instances={instances}
              onNavigate={onNavigate}
              onOpenChat={(teamId) => onNavigate({ type: "chat", team: teamId })}
              onEdit={setEditing}
              onDelete={setDeleting}
              user={user}
              authMode={authMode}
              onUpdate={onUpdate}
            />
          ))}
          {notInTeam.length > 0 && (
            <p className="text-xs text-muted-foreground mt-2">
              Not in a team: {notInTeam.join(", ")}. You can still chat with them.
            </p>
          )}
        </>
      )}

      {editing && (
        <TeamEditDialog
          team={editing}
          instances={instances}
          teams={teams}
          user={user}
          authMode={authMode}
          onSave={async (team) => {
            try {
              const saved = editing.id ? await api.updateTeam(editing.id, team) : await api.createTeam(team);
              setTeams((prev) => editing.id
                ? prev.map((t) => t.id === saved.id ? saved : t)
                : [saved, ...prev]
              );
              setEditing(null);
            } catch (err) {
              throw err;
            }
          }}
          onClose={() => setEditing(null)}
        />
      )}

      {deleting && (
        <TeamDeleteDialog
          team={deleting}
          onConfirm={async () => {
            try {
              await api.deleteTeam(deleting.id);
              setTeams((prev) => prev.filter((t) => t.id !== deleting.id));
              setDeleting(null);
            } catch (err) {
              throw err;
            }
          }}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  );
}
