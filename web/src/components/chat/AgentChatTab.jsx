import React, { useState } from "react";
import { effectiveOwner } from "../../lib/owner.js";
import { ChatPanel } from "./ChatPanel.jsx";

const Message = ({ children }) => <p className="px-4 py-20 text-center text-sm text-muted-foreground">{children}</p>;

// The Chat tab of an agent: its part of the Chat page, without the filter.
export function AgentChatTab({ instance, instances, user, authMode, status, onChanged, onNavigate }) {
  const [entry, setEntry] = useState({});
  if (!status) return <Message>Loading…</Message>;
  if (!status.enabled) return <Message>Chat is off on this install.</Message>;
  if (authMode !== "none" && effectiveOwner(instance.spec.owner) !== effectiveOwner(user?.subject)) {
    return <Message>Only the owner of this agent can use Chat with it.</Message>;
  }
  return (
    <ChatPanel
      single agent={instance.spec.id} {...entry} onOpen={setEntry} instances={instances} user={user} authMode={authMode}
      available={!!status.available} reason={status.reason} onChanged={onChanged} onNavigate={onNavigate}
      empty={<p>Nothing here yet. Use <strong>New</strong> to give this agent something to do. Its questions and notes appear here too.</p>}
    />
  );
}
