import React, { useEffect, useState } from "react";
import { cn } from "../../lib/utils.js";
import { betweenDeliveryText, chatEntryAuthor, deliveryTone, otherPeer } from "../../lib/chatBetween.js";
import { channelLabel, deliveryLabel } from "../../lib/chat.js";
import { duration, entryTime, initials, messageStateText } from "../../lib/chatConversation.js";
import { ownerLabel } from "../../lib/owner.js";
import { Button } from "../ui/button.jsx";
import { Tag } from "./ChatList.jsx";

export function PlainText({ children, className }) {
  return <div className={cn("whitespace-pre-wrap text-sm leading-relaxed [overflow-wrap:anywhere]", className)}>{typeof children === "string" ? children.trim() : children}</div>;
}

export function LinkButton({ className, ...props }) {
  return <button type="button" className={cn("inline-flex min-h-10 items-center underline underline-offset-2 hover:text-foreground disabled:opacity-50 md:min-h-6", className)} {...props} />;
}

// A box with something the user has to know, and what can be done about it.
export function Bar({ title, children, actions, danger }) {
  return (
    <div className={cn("flex flex-wrap items-center gap-3 rounded-lg border bg-card p-4", danger ? "border-red-500/50" : "border-border")}>
      <div className="min-w-0 flex-1 basis-64">
        <strong className="text-sm">{title}</strong>
        {children && <div className="mt-1 text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">{children}</div>}
      </div>
      {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
    </div>
  );
}

// One entry: who, when, and what they wrote.
function Row({ name, me, at, aside, foot, children }) {
  return (
    <article className="grid grid-cols-[30px_minmax(0,1fr)] gap-x-3" aria-label={at ? `${name}, ${entryTime(at)}` : name}>
      <div aria-hidden="true" className={cn("grid h-[30px] w-[30px] place-items-center rounded-lg text-xs font-semibold", me ? "bg-accent/15 text-accent" : "bg-muted text-muted-foreground")}>{me ? "You" : initials(name)}</div>
      <div className="min-w-0">
        <div className="flex min-h-[30px] flex-wrap items-center gap-x-2.5 gap-y-1 text-sm">
          <strong className="[overflow-wrap:anywhere]">{name}</strong>
          {at && <time className="text-xs text-muted-foreground" dateTime={at} title={new Date(at).toLocaleString()}>{entryTime(at)}</time>}
          {aside}
        </div>
        {children}
        {foot && <div className="mt-1.5 flex flex-wrap items-center gap-x-4 text-xs text-muted-foreground">{foot}</div>}
      </div>
    </article>
  );
}

const Log = ({ children }) => <pre className="mt-2 max-h-72 overflow-auto whitespace-pre-wrap rounded-md border border-border bg-card p-3 font-mono text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">{children}</pre>;

const person = (by, me) => (!by || by === me ? "You" : ownerLabel(by));

function Elapsed({ since }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <>{duration(since, now)}</>;
}

function WorkingRow({ agentName, run, asking, output, busy, onStop }) {
  return (
    <Row
      name={agentName}
      aside={<>
        {asking ? <Tag tone="accent">Waiting for your answer</Tag> : <Tag tone="info"><i className="h-1.5 w-1.5 animate-pulse rounded-full bg-sky-400" aria-hidden="true" />{run.startedAt ? <>Working, <Elapsed since={run.startedAt} /></> : "Starting"}</Tag>}
        <LinkButton className="text-xs text-muted-foreground" onClick={() => onStop(run.id)} disabled={busy}>Stop</LinkButton>
      </>}
    >
      {output?.text && <LiveLog text={output.text} />}
    </Row>
  );
}

// Shows the end of the log, unless the user scrolled up in it.
function LiveLog({ text }) {
  const ref = React.useRef(null);
  const atEnd = React.useRef(true);
  React.useLayoutEffect(() => { if (atEnd.current && ref.current) ref.current.scrollTop = ref.current.scrollHeight; }, [text]);
  return <pre ref={ref} onScroll={(e) => { const p = e.currentTarget; atEnd.current = p.scrollHeight - p.scrollTop - p.clientHeight < 24; }} className="mt-2 max-h-72 overflow-auto whitespace-pre-wrap rounded-md border border-border bg-card p-3 font-mono text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">{text}</pre>;
}

export function QuestionBox({ label = "Question for you", children }) {
  return (
    <div className="mt-1.5 rounded-lg border border-amber-500/50 bg-amber-500/5 px-3.5 py-2.5">
      <p className="mb-0.5 text-xs font-semibold text-accent">{label}</p>
      <PlainText>{children}</PlainText>
    </div>
  );
}

// The answer to a question, and whether it reached the agent. `retry` is
// shown when it didn't.
export function AnswerRow({ question, me, retry, busy }) {
  const { status, answer, delivery, detail } = question;
  if (status === "closed") return <p className="pl-[42px] text-xs text-muted-foreground">Dismissed. The agent didn&apos;t get an answer.</p>;
  if (status !== "answered" || !answer) return null;
  if (answer.failed) return <Bar danger title="The teammate couldn't answer">{answer.text || "The teammate's run failed without a reply."}</Bar>;
  const who = question.to ? question.to.agentName : person(answer.by, me);
  const label = delivery && delivery !== "none" ? deliveryLabel(delivery, detail) : "";
  return (
    <Row
      name={who}
      me={!question.to && who === "You"}
      at={answer.at}
      aside={question.to && <span className="text-xs text-muted-foreground">{question.to.role}</span>}
      foot={(answer.channel !== "web" || label) && <>
        {answer.channel !== "web" && !question.to && <span>From {channelLabel(answer.channel)}</span>}
        {label && <span className={delivery === "failed" ? "text-destructive" : delivery === "delivered" ? "text-emerald-400" : "text-amber-400"}>{label}</span>}
        {delivery === "failed" && retry && <LinkButton onClick={retry} disabled={busy}>Try again</LinkButton>}
      </>}
    >
      <PlainText>{answer.text}</PlainText>
    </Row>
  );
}

// A question or note that isn't part of a conversation.
export function TerminalEntry({ question, me, busy, onRedeliver }) {
  const note = question.kind === "note";
  return (
    <>
      <Row
        name={question.agentName}
        at={question.createdAt}
        foot={note ? <span>Note, no answer needed</span> : question.status === "open" && question.waiting && <span className="text-amber-400">The agent is waiting for your answer</span>}
      >
        {note ? <PlainText>{question.text}</PlainText> : <QuestionBox>{question.text}</QuestionBox>}
      </Row>
      <AnswerRow question={question} me={me} busy={busy} retry={() => onRedeliver(question.id)} />
    </>
  );
}

const DELIVERY_TONES = { success: "text-emerald-400", danger: "text-destructive", accent: "text-amber-400" };

// One entry of a conversation.
export function ChatEntry({ item, agentName, me, busy, isLastOfRun, output, actions, isBetween = false, between }) {
  const { kind, run } = item;
  if (kind === "working") return <WorkingRow agentName={agentName} run={run} asking={item.asking} output={output} busy={busy} onStop={actions.stopRun || actions.stop} />;

  const author = chatEntryAuthor(item, me, isBetween ? between : null, agentName);
  const { name: who, role } = author;
  const recipient = isBetween && (kind === "message" || kind === "reply") ? otherPeer(between, item.agentId) : null;
  const toText = recipient ? `To ${recipient.agentName}` : "";
  const asked = isBetween && kind === "reply" ? item.deliveryItem : null;
  const deliveryText = betweenDeliveryText(asked, recipient?.agentName);

  if (kind === "message") {
    const state = messageStateText(item);
    const telegram = item.channel && item.channel !== "web" && item.channel !== "agent";
    return (
      <Row name={who} me={author.me} at={item.at} aside={role && <span className="text-xs text-muted-foreground">{role}</span>} foot={(state || telegram || item.canResend || toText) && <>
        {toText && <span>{toText}</span>}
        {telegram && <span>From {channelLabel(item.channel)}</span>}
        {state && <span className={item.state === "rejected" ? "text-destructive" : undefined}>{state}</span>}
        {item.state === "waiting" && <LinkButton onClick={() => actions.cancel(item.id)} disabled={busy}>Cancel message</LinkButton>}
        {item.canResend && <LinkButton onClick={() => actions.resend(item.id)} disabled={busy}>Send again</LinkButton>}
      </>}>
        <PlainText>{item.text}</PlainText>
      </Row>
    );
  }

  const foot = <>
    {kind === "note" && <span>Note, no answer needed</span>}
    {toText && <span>{toText}</span>}
    {isBetween && kind === "reply" && !between?.fromConversationId && item.agentId === between?.from?.agentId && <span>It answers in a separate session, which doesn&apos;t know that work.</span>}
    {isLastOfRun && <>
      {run.startedAt && <span>Took {duration(run.startedAt, run.endedAt)}</span>}
      <LinkButton onClick={() => actions.output(run.id)} aria-expanded={!!output?.open}>{output?.loading ? "Loading…" : output?.open ? "Hide output" : "Show output"}</LinkButton>
    </>}
    {deliveryText && <span className={DELIVERY_TONES[deliveryTone(asked)]}>{deliveryText}</span>}
    {asked?.question.delivery === "failed" && <LinkButton onClick={() => actions.redeliver(asked.question.id)} disabled={busy}>Try again</LinkButton>}
  </>;
  const question = kind === "question" ? item.question : null;
  return (
    <>
      <Row name={who} me={author.me} at={item.at} aside={role && <span className="text-xs text-muted-foreground">{role}</span>} foot={foot}>
        {kind === "failure" ? (
          <div className="mt-1.5">
            <Bar
              danger
              title={item.detail?.startsWith("You stopped it") ? "Stopped, there's no answer" : "The run failed, there's no answer"}
              actions={item.canResend && <>
                <Button type="button" variant="secondary" className="min-h-10" onClick={() => actions.resend(item.id)} disabled={busy}>Send again</Button>
                <Button type="button" variant="secondary" className="min-h-10" onClick={() => actions.startNew()}>New conversation</Button>
              </>}
            >{item.detail}</Bar>
          </div>
        ) : question ? <>
          {question.to && <p className="mb-1 text-xs text-muted-foreground">{agentName} asked {question.to.agentName}, the {question.to.role}</p>}
          <QuestionBox label={question.to ? `Question to ${question.to.role}` : undefined}>{question.text}</QuestionBox>
          {question.to && question.betweenId && <div className="mt-1.5 text-xs text-muted-foreground"><LinkButton onClick={() => actions.openBetween(question.betweenId)}>Open their conversation</LinkButton></div>}
        </>
          : <PlainText>{kind === "note" ? item.question?.text ?? item.text : item.text}</PlainText>}
        {isLastOfRun && output?.open && <Log>{output.error || output.text || "The run wrote no output."}</Log>}
      </Row>
      {question && <AnswerRow question={question} me={me} busy={busy} retry={item.canResend ? () => actions.resend(item.id) : null} />}
    </>
  );
}
