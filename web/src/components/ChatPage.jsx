import React, { useEffect, useState } from "react";
import { MessageSquare } from "lucide-react";
import { api } from "../lib/api.js";
import { telegramOffer } from "../lib/chat.js";
import { chatAgents } from "../lib/chatConversation.js";
import { buttonLabel, telegramChannel } from "../lib/chatTelegram.js";
import { DOCS } from "../lib/docsLinks.js";
import { Button } from "./ui/button.jsx";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { TelegramConnectDialog } from "./TelegramConnectDialog.jsx";
import { ChatPanel } from "./chat/ChatPanel.jsx";
import { LinkButton } from "./chat/ChatEntry.jsx";

const Docs = () => <a href={DOCS.chatPage} target="_blank" rel="noopener" className="text-accent hover:underline">Documentation</a>;

function Notice({ title, help, children, actions }) {
  return (
    <div className="flex flex-1 flex-col overflow-y-auto">
      <header className="flex items-start gap-3 px-4 py-4 md:px-8 md:py-8">
        <div className="mr-auto"><h2 className="text-lg font-semibold">Chat</h2><p className="mt-0.5 text-sm text-muted-foreground">Your agents ask you here, and you can give them work. <Docs /></p></div>
        {help}
      </header>
      <div className="mx-auto flex max-w-lg flex-col items-center px-4 py-12 text-center">
        <MessageSquare className="mb-4 h-12 w-12 text-muted-foreground" aria-hidden="true" />
        <h3 className="mb-2 text-lg font-medium">{title}</h3>
        <div className="space-y-2 text-sm text-muted-foreground">{children}</div>
        {actions && <div className="mt-5 flex flex-wrap justify-center gap-3">{actions}</div>}
      </div>
    </div>
  );
}

// `agent`, `conversation` and `question` come from the URL. `status` is
// GET /api/chat, polled once in App.jsx; onChanged refreshes it.
export function ChatPage({ agent = "", team = "", conversation = "", question = "", instances, instancesLoading, status, onChanged, onNavigate, isAdmin, onCreateHelper, user, authMode }) {
  const [telegram, setTelegram] = useState(null); // the channel, null without a bot
  const [telegramLoaded, setTelegramLoaded] = useState(false);
  const [telegramOpen, setTelegramOpen] = useState(false);
  const [hasHistory, setHasHistory] = useState(null);
  const enabled = !!status?.enabled;
  const available = enabled && !!status.available;

  useEffect(() => {
    if (!available) return undefined;
    let active = true;
    // No button if this fails: Chat works without Telegram.
    api.getChatChannels().then((r) => { if (active) { setTelegram(telegramChannel(r)); setTelegramLoaded(true); } }).catch(() => {});
    api.getChatThreads({ limit: 1 }).then((p) => active && setHasHistory(p.waiting.length + p.recent.length > 0)).catch(() => active && setHasHistory(true));
    return () => { active = false; };
  }, [available]);

  const agents = chatAgents(instances, [], user, authMode);
  const withChat = agents.filter((a) => a.hasChat).length;
  const help = (
    <AskHelperControl compact isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="chat/page" conversationKey="chat-page" values={{
      chatState: !enabled ? "off" : available ? "on" : "unavailable",
      telegramBot: !telegramLoaded ? "unknown" : telegram ? "configured" : "not configured",
      telegramAccount: telegram?.blocked ? "blocked" : telegram?.linked ? "linked" : "not linked",
      openQuestions: status?.openQuestions, agentsWithChat: withChat, agentCount: agents.length,
    }} />
  );
  const offer = available ? telegramOffer({ channel: telegram, loaded: telegramLoaded, isAdmin }) : "";
  const setUpTelegram = () => onNavigate({ type: "settings", group: "chat" });
  const dialog = telegram && telegramOpen && <TelegramConnectDialog channel={telegram} onChannel={setTelegram} onClose={() => setTelegramOpen(false)} />;

  let content;
  if (!status || (available && (instancesLoading || hasHistory === null))) {
    content = <p className="flex-1 py-20 text-center text-sm text-muted-foreground">Loading…</p>;
  } else if (!enabled) {
    content = <Notice title="Chat is off" help={help}><p>An administrator turns it on with <code className="rounded bg-muted px-1 py-0.5 text-xs">chat.enabled</code> in the Helm chart.</p></Notice>;
  } else if (!available && hasHistory === null) {
    content = <Notice title="Chat isn't available right now" help={help}><p>{status.reason}</p><p>This page tries again by itself.</p></Notice>;
  } else if (!withChat && !hasHistory && !conversation && !question) {
    content = (
      <Notice title="No agent can use Chat yet" help={help} actions={<>
        <Button type="button" className="min-h-10" onClick={() => onNavigate({ type: "agents" })}>Go to Agents</Button>
        {offer === "account" && <Button type="button" variant="secondary" className="min-h-10" onClick={() => setTelegramOpen(true)}>{buttonLabel(telegram)}</Button>}
        {offer === "setup" && <Button type="button" variant="secondary" className="min-h-10" onClick={setUpTelegram}>Set up Telegram</Button>}
      </>}>
        <p>With Chat, an agent can ask you something and continue with your answer. You can also send it work from here or from Telegram.</p>
        <p>Add the <strong>Chat</strong> capability with <strong>Edit</strong> on an agent.</p>
      </Notice>
    );
  } else {
    content = (
      <ChatPanel
        agent={agent} team={team} conversation={conversation} question={question} instances={instances} user={user} authMode={authMode}
        available={available} reason={status.reason} onChanged={onChanged} onNavigate={onNavigate} help={help}
        onOpen={(entry) => onNavigate({ type: "chat", ...(agent ? { agent } : {}), ...(team ? { team } : {}), ...entry })}
        onAgentChange={(id) => onNavigate({ type: "chat", ...(id ? { agent: id } : {}), ...(team ? { team } : {}) })}
        onTeamClear={() => onNavigate({ type: "chat", ...(agent ? { agent } : {}) })}
        empty={<>
          <p>Nothing here yet.</p>
          <p>Use <strong>New</strong> to give an agent something to do. To try a question, open the terminal of an agent with Chat and enter:</p>
          <p><code className="select-all rounded bg-muted px-1 py-0.5">Ask me a question with ah ask owner, then tell me my answer.</code></p>
        </>}
        footer={<div className="flex min-h-10 flex-wrap items-center gap-x-4">
          {offer === "account" && <LinkButton onClick={() => setTelegramOpen(true)}>{buttonLabel(telegram)}</LinkButton>}
          {offer === "setup" && <LinkButton onClick={setUpTelegram}>Set up Telegram</LinkButton>}
          {offer === "ask-admin" && <span className="flex-1">To use Chat in Telegram, ask an administrator to add a bot in Settings, Chat.</span>}
          <span className="ml-auto"><Docs /></span>
        </div>}
      />
    );
  }
  return <div className="chat-page flex flex-col">{content}{dialog}</div>;
}
