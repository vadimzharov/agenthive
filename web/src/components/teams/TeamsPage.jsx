import React, { useCallback, useEffect, useRef, useState } from "react";
import { ArrowUpCircle, MessageSquare, Plus, Trash2, Users } from "lucide-react";
import { api } from "../../lib/api";
import { cn } from "../../lib/utils";
import { DOCS } from "../../lib/docsLinks";
import { agentStatusLabel, namesText } from "../../lib/teams";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { ConfirmDialog } from "../ui/confirm-dialog.jsx";
import { PageHeader } from "../ui/PageHeader";
import { Table, Thead, Tbody, Tr, Th, Td } from "../ui/table";
import { AskHelperControl } from "../helper/AskHelperControl";
import { TeamEditDialog } from "./TeamEditDialog";

const POLL_MS = 10000;

const STATUS_STYLES = {
  running: "border-emerald-400/45 text-emerald-400",
  busy: "border-sky-400/45 text-sky-400",
  starting: "border-amber-400/45 text-amber-400",
};

function StatusTag({ status }) {
  return (
    <span className={cn("inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs font-medium", STATUS_STYLES[status] || "border-border text-muted-foreground")}>
      {agentStatusLabel(status)}
    </span>
  );
}

function AgentLink({ agent, onNavigate }) {
  return (
    <button type="button" onClick={() => onNavigate({ type: "agent", id: agent.agentId, tab: "terminal" })} className="font-mono text-sm text-accent hover:underline">
      {agent.agentName}
    </button>
  );
}

// What the others know about an agent, and why it can't talk to them yet.
function About({ agent, onNavigate }) {
  return (
    <div className="space-y-1 text-sm text-muted-foreground [overflow-wrap:anywhere]">
      {agent.description && <p>{agent.description}</p>}
      {agent.hasChat && agent.needsUpdate && agent.status !== "starting" && (
        <p className="flex flex-wrap items-center gap-1.5 text-xs text-amber-400">
          <ArrowUpCircle className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          Update this agent, then it can talk to its team.
          <button type="button" onClick={() => onNavigate({ type: "agent", id: agent.agentId, tab: "status" })} className="underline">Open agent</button>
        </p>
      )}
      {!agent.hasChat && <p className="text-xs text-amber-400">This agent doesn&apos;t have Chat, so it can&apos;t talk to its team.</p>}
    </div>
  );
}

function TeamCard({ team, onNavigate, onEdit, onDelete }) {
  return (
    <Card className="mb-4">
      <header className="flex items-center gap-3 px-4 py-3">
        <h2 className="min-w-0 truncate font-semibold">{team.name}</h2>
        <div className="ml-auto flex shrink-0 items-center gap-1.5">
          <Button variant="secondary" className="min-h-10 gap-1.5 px-3" onClick={() => onNavigate({ type: "chat", team: team.id })} aria-label={`Conversations of ${team.name}`}>
            <MessageSquare className="h-4 w-4" />
            <span className="hidden sm:inline">Conversations</span>
          </Button>
          <Button variant="secondary" className="min-h-10 px-3" onClick={onEdit}>Edit</Button>
          <Button variant="ghost" className="min-h-10 min-w-10 px-0" onClick={onDelete} aria-label={`Delete ${team.name}`}><Trash2 className="h-4 w-4" /></Button>
        </div>
      </header>
      {team.agents.length === 0 && <p className="border-t border-border px-4 py-3 text-sm text-muted-foreground">No agents in this team.</p>}
      {team.agents.length > 0 && <div className="hidden overflow-x-auto sm:block">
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
                <Td><AgentLink agent={agent} onNavigate={onNavigate} /></Td>
                <Td><StatusTag status={agent.status} /></Td>
                <Td><About agent={agent} onNavigate={onNavigate} /></Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      </div>}
      <ul className="divide-y divide-border border-t border-border sm:hidden">
        {team.agents.map((agent) => (
          <li key={agent.agentId} className="space-y-1 px-4 py-3">
            <div className="flex items-center justify-between gap-3">
              <span className="min-w-0 truncate font-medium">{agent.role}</span>
              <StatusTag status={agent.status} />
            </div>
            <AgentLink agent={agent} onNavigate={onNavigate} />
            <About agent={agent} onNavigate={onNavigate} />
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Notice({ title, action, children }) {
  return (
    <div className="mx-auto max-w-md px-4 py-16 text-center">
      <Users className="mx-auto mb-4 h-10 w-10 text-muted-foreground" aria-hidden="true" />
      <h2 className="mb-2 text-lg font-semibold">{title}</h2>
      <div className="space-y-2 text-sm text-muted-foreground">{children}</div>
      {action && <div className="mt-5">{action}</div>}
    </div>
  );
}

export function TeamsPage({ instances, user, authMode, onNavigate, chatStatus, onCreateHelper }) {
  const isAdmin = authMode === "none" || user?.role === "admin";
  const available = !!chatStatus?.enabled && !!chatStatus?.available;
  const [teams, setTeams] = useState(null); // null until the first answer
  const [candidates, setCandidates] = useState([]);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const latest = useRef(0);

  // A failed request keeps the last list, and only the newest answer counts.
  const refresh = useCallback(async () => {
    const mine = ++latest.current;
    try {
      const [list, free] = await Promise.all([api.listTeams(), api.getTeamCandidates()]);
      if (mine !== latest.current) return;
      setTeams(list);
      setCandidates(free);
      setError("");
    } catch (err) {
      if (mine === latest.current) setError(err.message);
    }
  }, []);

  useEffect(() => {
    if (!available) return undefined;
    refresh();
    const timer = setInterval(() => { if (document.visibilityState === "visible") refresh(); }, POLL_MS);
    return () => { clearInterval(timer); latest.current += 1; };
  }, [available, refresh]);

  const newTeam = <Button onClick={() => setEditing({ name: "", agents: [] })} className="min-h-10 gap-1.5"><Plus className="h-4 w-4" />New team</Button>;
  const alone = candidates.filter((c) => c.hasChat && !c.teamId && !c.reason).map((c) => c.agentName);

  let body;
  if (!chatStatus) {
    body = <p className="py-16 text-center text-sm text-muted-foreground">Loading…</p>;
  } else if (!chatStatus.enabled) {
    body = (
      <Notice title="Teams needs Chat">
        <p>{isAdmin ? <>Turn it on with <code className="rounded bg-muted px-1 py-0.5 text-xs">chat.enabled</code> in the Helm chart, with sign-in on.</> : "Ask an administrator to turn Chat on."} Teams you already have are kept.</p>
        <p><a href={DOCS.chatSettings} target="_blank" rel="noopener" className="text-accent underline">Set up Chat</a></p>
      </Notice>
    );
  } else if (!chatStatus.available) {
    body = <Notice title="Chat isn't available right now"><p>{chatStatus.reason} Your teams appear when it&apos;s back.</p></Notice>;
  } else {
    body = (
      <>
        {error && (
          <div role="alert" className="mb-4 flex flex-wrap items-center gap-3 rounded-md border border-destructive/50 px-3 py-2 text-sm text-destructive">
            <span className="min-w-0 [overflow-wrap:anywhere]">{error}</span>
            <Button variant="secondary" size="sm" className="ml-auto min-h-10" onClick={refresh}>Try again</Button>
          </div>
        )}
        {!teams && !error && <p className="py-16 text-center text-sm text-muted-foreground">Loading…</p>}
        {teams?.length === 0 && (
          <Notice title="No teams yet" action={newTeam}>
            <p>Put agents in a team and give each a role, such as architect, developer or reviewer. They can then ask each other instead of you. You can read along in Chat.</p>
          </Notice>
        )}
        {teams?.map((team) => <TeamCard key={team.id} team={team} onNavigate={onNavigate} onEdit={() => setEditing(team)} onDelete={() => setDeleting(team)} />)}
        {teams?.length > 0 && alone.length > 0 && <p className="text-xs text-muted-foreground">Not in a team: {alone.join(", ")}. You can still chat with them.</p>}
      </>
    );
  }

  return (
    <div className="flex flex-col">
      <PageHeader
        title="Teams"
        subtitle={<>Agents in a team can ask each other questions and hand over work. <a href={DOCS.teamsPage} target="_blank" rel="noopener" className="text-accent hover:underline">Documentation</a></>}
        actions={<>
          <AskHelperControl compact isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="teams/list" conversationKey="teams-page" values={{ teamCount: teams?.length || 0, agentCount: candidates.length, message: error }} />
          {available && newTeam}
        </>}
      />
      {body}
      {editing && (
        <TeamEditDialog
          team={editing}
          teams={teams || []}
          instances={instances}
          onSave={async (payload) => {
            await (editing.id ? api.updateTeam(editing.id, payload) : api.createTeam(payload));
            setEditing(null);
            refresh();
          }}
          onClose={() => setEditing(null)}
        />
      )}
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={deleting ? `Delete team ${deleting.name}?` : ""}
        description={deleting && <>
          Its agents aren&apos;t deleted, and your own conversations with them go on.
          {deleting.agents.length > 1 && <span className="mt-2 block">{namesText(deleting.agents.map((a) => a.agentName))} can&apos;t ask each other anymore. Conversations between them are closed. You can still read them.</span>}
        </>}
        confirmLabel="Delete team"
        onConfirm={async () => { await api.deleteTeam(deleting.id); refresh(); }}
      />
    </div>
  );
}
