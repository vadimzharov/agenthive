# Design note: chat and teams, messages to and between agents

Status: **agreed** with the maintainer on 2026-12-27 (tracking issues #190 and
#103). Decisions marked *(maintainer)* were made explicitly in the discussion;
the others were proposed here and reviewed with it. The
[trial](#trial-on-k8s03) ran the same day; what it left open is marked
**[open]**. **Changed on 2026-12-29:** an agent that asks from its open
terminal is now the first use case *(maintainer)*, after a
[second trial](#second-trial-waiting-in-an-open-terminal). Phases 1 to 3 are
built (v0.10.8). **Changed on 2026-12-30:** decisions 24 to 27, for the
conversations an owner starts (#1365) *(maintainer)*. **Changed on
2026-12-31:** decisions 28 to 34, for teams (#1336) *(maintainer)*.

**Conclusion:** an agent working in its **open terminal** can ask its owner
something with `ah ask owner`. The owner answers in any connected chat channel,
and the agent continues in the same session. If the answer takes long, the
agent stops and uses no tokens until AgentHive wakes it.

A message that doesn't answer such a question starts an **unattended run that
continues the conversation's session**, the way a continued task works today.
The run's handoff is the reply. An optional **chat service**, enabled in the
Helm chart, keeps the conversations and connects to Telegram and later Slack.
AgentHive itself keeps deciding who may talk to whom, and starts the runs. An
agent's owner chats with it in the web UI or in Telegram. Agents talk to each
other when their owner puts them in the same **team**, where each has a role.

Mockups: [`docs/design/1365/`](1365/README.md) for the **Chat** page and
Telegram, [`docs/design/1336/`](1336/README.md) for teams.

## Contents

- [Goals and non-goals](#goals-and-non-goals)
- [Where things stand today](#where-things-stand-today)
- [Decisions](#decisions)
- [An example](#an-example)
- [Asking from an open terminal](#asking-from-an-open-terminal)
- [How a message is delivered](#how-a-message-is-delivered)
- [Conversations and sessions](#conversations-and-sessions)
- [When a message can't be delivered](#when-a-message-cant-be-delivered)
- [Teams](#teams)
- [What the agent gets](#what-the-agent-gets)
- [Two parts: AgentHive and the chat service](#two-parts-agenthive-and-the-chat-service)
- [Knowing when a run ends](#knowing-when-a-run-ends)
- [Telegram and other chat apps](#telegram-and-other-chat-apps)
- [Limits](#limits)
- [Security model](#security-model)
- [UI](#ui)
- [API](#api)
- [Install, storage and backup](#install-storage-and-backup)
- [Trial on k8s03](#trial-on-k8s03)
- [Second trial: waiting in an open terminal](#second-trial-waiting-in-an-open-terminal)
- [Phasing](#phasing)
- [Alternatives considered](#alternatives-considered)

## Goals and non-goals

Goals:

- An agent working in its open terminal can ask its owner something, and
  continue with the answer in the same session. The owner doesn't have to go
  back to the terminal. This is the first thing to build *(maintainer)*.
- Waiting for the answer costs nothing, even for a day *(maintainer)*.
- The chat belongs to AgentHive. Telegram, and later Slack, are only channels
  to it *(maintainer)*.
- The owner can send an agent work from the browser, a phone or a chat app,
  without opening its terminal.
- Independent agents with roles, such as an architect, a developer and a
  security engineer, can ask each other questions and hand over work.
- The owner can read every conversation and step in.
- It works with every agent type whose definition can continue a session:
  Claude Code, Codex, opencode and pi today.

Non-goals for the first version:

- Task agents. They can't be in a team or chat; only persistent agents can.
- Agents of different owners talking to each other.
- An agent in more than one team.
- Group chats. A conversation has two sides, plus the owner, who can step in.
- Sending files. Agents share larger results through a Git branch.
- Seeing a conversation that runs unattended in the agent's open terminal. An
  answer to a question asked in the terminal does arrive there.

## Where things stand today

- **Tasks on persistent agents** already run unattended next to the terminal.
  One runs at a time and at most 10 wait. A task can continue the session of
  an earlier one.
- **The handoff** is a Markdown file the agent writes at the end of a task,
  8 KiB by default. AgentHive collects it separately from the output.
- **AgentHive access** (#186) gives an agent an API key and the `ah` command,
  but only to manage agents it created itself.
- **The Telegram capability** (#189) only sends. The bot token is in the
  agent's pod.
- **Task history is short.** An agent keeps its 20 newest tasks, as Kubernetes
  objects.
- **AgentHive polls.** Every 5 seconds it runs a small command in the pod of
  each agent with a running task, to see whether the task ended.

## Decisions

| # | Question | Decision |
|---|---|---|
| 1 | Where a message arrives | **An answer goes to the session that asked**, also when that's the open terminal *(maintainer, 2026-12-29)*. Any other message starts **a separate, unattended run** that continues the conversation's session *(maintainer)*. Nothing is ever typed into the terminal. |
| 2 | The agent is busy | **The message waits** *(maintainer)*. Two runs could change the same files. |
| 3 | The agent is stopped | **Reject, and tell the sender** *(maintainer)*. Chat never starts an agent that someone stopped. |
| 4 | Who can message whom | **Only agents in the same team, all of one owner** *(maintainer: chosen agents, same owner)*. The owner can chat with each of their agents, with or without a team. |
| 5 | Teams per agent | **At most one** in the first version; a user can have several teams *(maintainer)*. |
| 6 | Where the feature runs | **A separate, optional chat service**, so its storage can change later without touching AgentHive *(maintainer)*. |
| 7 | Storage | **SQLite** on the chat service's own volume *(maintainer)*, behind an interface. |
| 8 | How agents find each other | **A role per member and `ah peers`** *(maintainer)*. No A2A protocol between our agents. |
| 9 | Noticing that a run ended | **The agent reports it**, and AgentHive checks once a minute in case the report is lost *(maintainer)*. |
| 10 | What the reply is | The run's **handoff**. Nothing new for the agent to learn. |
| 11 | What gets an automatic reply | **Only questions.** A reply never triggers another reply, so two agents can't thank each other forever. |
| 12 | Image | The chat service uses **the AgentHive image** with a different command, so both always have the same version. |
| 13 | How agents and browsers reach it | **Only through AgentHive.** The chat service has no public address and no rights in Kubernetes. |
| 14 | Permission for an agent | A new core capability, **Chat**, off for new agents and only for persistent ones *(maintainer)*. It doesn't let an agent create other agents. |
| 15 | What Telegram sends a user | **Questions and messages addressed to them**, and the answers to what they wrote in Telegram. Nothing from conversations between agents *(maintainer)*. |
| 16 | Limits | 20 messages between two agents, then a pause; 90 days of history *(maintainer)*. The other [limits](#limits) are proposed. |
| 17 | Read receipts | **None.** An agent can't see whether its owner has read a question *(maintainer)*. |
| 18 | Order | **Ask and answer first, with Telegram in the same release.** Then messages the owner starts, then teams *(maintainer, 2026-12-29)*. |
| 19 | Telegram bots | **One per install** *(maintainer)*. Each user links their own account. |
| 20 | `auth.mode: none` | **Unavailable**, like AgentHive access and webhooks: there's no owner to act for. |
| 21 | The answer takes long | The agent waits for up to 10 minutes, then **ends its turn and is woken with the answer** *(maintainer: no tokens while waiting)*. |
| 22 | How a waiting session is woken | **The agent type's own way in**, described in its definition, not text typed into the terminal. |
| 23 | Several channels | A question goes to **every channel the owner has linked, and the first answer counts** *(maintainer)*. The others show it as answered. |
| 24 | A message the owner starts | Goes to **a separate session**, which doesn't know the agent's open terminal. The UI and the bot say so when a conversation starts *(maintainer, 2026-12-30)*. |
| 25 | A reply to a note, or to an answered terminal question | **Rejected with an explanation**, and nothing starts *(maintainer, 2026-12-30)*. Claude Code can't receive a new message in an open session unless it already waits for an answer, so this wouldn't work for every agent type. |
| 26 | The Chat page | **One list, with "Waiting for you" on top** *(maintainer, 2026-12-30)*. A question from a terminal is its own entry next to the conversations. |
| 27 | A conversation outgrows the model's context | **The agent's own compaction handles it.** If a run still fails, the conversation shows the error and offers **New conversation**. |
| 28 | One kind of team | **People and agents will be in the same kind of team** *(maintainer, 2026-12-31)*. The first version has one person and their own agents. More people, and agents owned by a team, come later (#1410). |
| 29 | Child agents | **Can't be in a team** for now *(maintainer, 2026-12-31)*. They are deleted with their parent, and the parent already controls them. |
| 30 | What the 20 messages count | **All conversations of the two agents together** *(maintainer, 2026-12-31)*. Otherwise `ah ask --new` would get around the pause. |
| 31 | An agent asks something back | It goes **to the session that asked, if that was a run**. If it was the open terminal, a separate session answers, and the agent that asks back is told that this session doesn't know the work in the terminal *(maintainer, 2026-12-31)*. |
| 32 | The owner in a conversation between agents | **Reads it, and can pause, continue and stop it.** Writing in it comes later (#1411), as does a Telegram notice about a pause (#1412) *(maintainer, 2026-12-31)*. |
| 33 | When Teams is available | **When Chat is** *(maintainer, 2026-12-31)*: `chat.enabled` is set in the Helm chart, and sign-in is on (decision 20). There is no switch of its own. The docs say this at the top of the page about teams. |
| 34 | Moving an agent to another team | **Remove it from one and add it to the other** *(maintainer, 2026-12-31)*. No dialog of its own. |

## Asking from an open terminal

The owner gives an agent work in its terminal and leaves. The agent needs a
decision.

1. The agent runs `ah ask owner --no-wait "Queue or cron for retries?"`. The
   command returns at once with a question number, and the agent goes on with
   everything that doesn't need the answer.
2. The question appears in **Chat** and in every channel the owner has linked.
3. When the agent needs the answer, it runs `ah answer 42`. If the owner has
   answered, it gets the text and continues.
4. If not, the command waits for up to 10 minutes. Then it says: "Your owner
   hasn't answered yet. End your turn now. You will be continued in this
   session with the answer." The agent is **parked**: it's idle in its terminal
   and makes no model calls.
5. The owner answers, minutes or days later. AgentHive hands the answer to the
   session that asked, and the agent continues with everything it knew.

`ah ask owner "..."` without `--no-wait` does steps 1 and 3 in one command.

The answer doesn't wait for a running task of the agent, just as typing in the
terminal doesn't.

### Waking a parked session

Every built-in agent type has a way in that leaves the terminal's input line
alone. All four worked in the
[second trial](#second-trial-waiting-in-an-open-terminal).

| Agent type | Session ID | Is the session open? | Send to an open session | Resume a closed session |
|---|---|---|---|---|
| Claude Code | `CLAUDE_CODE_SESSION_ID` | A `~/.claude/sessions/*.json` file has that `sessionId` and its `pid` is alive. | The waiting `ah answer` command ends by itself. | `claude --resume <id> "<text>"` |
| Codex | `CODEX_THREAD_ID` | Its `~/.codex/thread-writer-locks/<id>.lock` is locked. | `codex queue --thread <id> --message "<text>"` | `codex resume <id> "<text>"` |
| opencode 2.x | `OPENCODE_SESSION_ID` | In `GET /api/session`, it is the session with the newest activity: the latest of `time.viewed`, `time.busy` and `time.created`, without sub-sessions. | `POST /api/session/{id}/prompt` with `{"text": …}`. The server needs basic auth from `OPENCODE_SERVER_USERNAME` and `OPENCODE_SERVER_PASSWORD`. | Send the prompt through the API, then open a tab with `opencode --server http://localhost:4096 --session <id>`. |
| pi 1.12.0 | `PI_SESSION_ID` | Its extension records the active session. | The extension takes the answer from its private inbox and calls `pi.sendUserMessage()`. | `pi --session-id <id> "<text>"` |

- **The agent definition says how**, next to how it continues a session. For a
  definition without it, `ah answer` waits its 10 minutes, and the owner then
  has to tell the agent in the terminal that the answer is there.
- **The answer goes to the session that asked**, never to whichever one is
  open. `ah` stores the session's ID with the question, and the agent
  definition tells AgentHive how to check, send to, or resume that session.
- **After a pod restart** the terminal starts a new session. AgentHive has to
  resume the one that asked first. This also applies to Claude Code, whose
  background command ends with the pod.
- **If the owner has started another session** in that terminal meanwhile, the
  answer opens the old session in a new terminal tab and continues it there.
  The open session isn't disturbed *(maintainer)*.

### The command must be allowed

`ah ask` and `ah answer` have to run without a permission prompt, or the agent
gets stuck on the question itself. In the second trial, Claude Code asked for
permission in manual mode, and its auto mode once blocked `ah ask` as a write to
an external system. The Chat capability therefore adds an allow rule for these
two commands, and for nothing else.

### What this doesn't cover

- **An agent that writes its question in the terminal** instead of using `ah`.
  The skill tells it not to. How often agents forget is **[open]**.
- **Permission prompts and the agent's own question dialogs.** They don't reach
  the chat in the first version.

## An example

Alice has a team `payments` with an architect and a developer.

1. Alice writes to the developer in **Chat**: "Add retries to the payment
   client." AgentHive starts a run on the developer.
2. The developer needs a decision. It runs
   `ah ask architect "Queue or cron for retries?"` and ends its run.
3. The chat service stores the question. AgentHive starts a run on the
   architect, which reads the code and writes "Use the queue, because…" as its
   handoff.
4. That handoff is the reply. AgentHive continues the developer's session with
   it. The developer finishes the work, and its handoff is the answer to
   Alice.
5. If the architect needs Alice first, it runs `ah ask owner "..."`. Alice gets
   the question in the UI or in Telegram. Her answer continues the architect,
   and then the developer.

Nobody holds a slot while waiting. The developer isn't running during steps 3
and 5, so the architect could even ask the developer something back.

## How a message is delivered

```
 agent (ah)  ─┐                    ┌─ checks: sender, team, target running
 browser     ─┼─▶  AgentHive  ─────┤
              │                    └─▶ chat service: store the message, limits
 Telegram ────┼──────────────────────▶ chat service (asks Telegram for news)
              │
 target agent ◀── AgentHive starts a run  ◀── chat service: "deliver message 42"
              └── run ends, handoff ──▶ AgentHive ──▶ chat service: the reply
```

1. **Accept.** AgentHive checks who is sending and whether they may talk to
   the target. An agent's owner is always looked up at that moment, as for
   AgentHive access.
2. **Store.** The chat service checks the [limits](#limits), stores the message
   and answers "sent". From here on, a restart of either part only delays it.
3. **Deliver.** The chat service hands AgentHive one message at a time per
   agent. AgentHive **checks the permission again** and queues a run. So chat
   uses at most one of the agent's 10 waiting places, and tasks still get
   their turn.
4. **Run.** The run is a task with a different label. It doesn't appear in the
   task history or push tasks out of it. The working directory is the agent's
   own, not a new folder per task.
5. **Reply.** AgentHive sends the handoff, the outcome and the last 64 KiB of
   output to the chat service, and keeps them until the chat service confirms.
   A repeated delivery has the same ID, so it isn't stored twice.

### A run that asks something itself

If a run sent a question and ended, its handoff **isn't** the answer yet. The
conversation shows "waiting for the architect". The answer is the handoff of
the run that has no question left open. Without this rule, step 2 of the
example would send Alice "I asked the architect" as the final answer. In the
trial, 13 of 14 runs that asked something also wrote a handoff.

An agent may send the same question twice in one run, which happened once in the
trial. `ah ask` ignores an exact repeat within a run.

### A run without a handoff

The sender gets "finished without an answer", with a link to the output for the
owner. In the trial, every run that gave an answer wrote a handoff (24 of 24),
so there's no fallback that searches the output for an answer.

### From the terminal

You can also tell the agent in the terminal to ask someone, or it asks on its
own. The answer comes back to that session, see
[Asking from an open terminal](#asking-from-an-open-terminal). `ah` knows the
difference, so the agent doesn't need to: a run has `AGENTHIVE_RUN_ID` set, and
AgentHive checks that this run is active.

## Conversations and sessions

A conversation has two sides: the owner and an agent, or two agents of a team.

- **Each conversation has its own session** on the agent that receives it. The
  architect doesn't mix up two pieces of work.
- **A follow-up stays in the conversation.** Questions from the same session to
  the same agent continue the same one. `ah ask --new` starts another.
- **A reply goes back to the session that asked**, not to a new one.
- **The owner can start several conversations** with one agent, for example
  one per piece of work.
- **Asking back** continues the session that asked, if that was a run. An agent
  that asked from its open terminal answers in a separate session (decision 31).

In the example there are two conversations: Alice with the developer, and the
developer with the architect. The architect's reply continues the developer's
session with Alice, because that's where the question came from.

A long conversation makes each run slower and more expensive, since the agent
reads its history again. When the history no longer fits, the agent's own
compaction shortens it. How well that works with each agent type is **[open]**.
**New conversation** is the way to start clean.

**The conversation keeps its session ID.** The chat service stores it with the
conversation, because an agent keeps only its 20 newest tasks.

## When a message can't be delivered

| Situation | What happens |
|---|---|
| Agent is busy | The message waits. The sender sees its place. |
| Agent is restarting | The message waits for up to 15 minutes, then it's rejected. |
| Agent is stopped | Rejected at once: `ah ask` fails with "architect is stopped". Messages already waiting when someone stops the agent are rejected too, as waiting tasks are cancelled today. |
| The agent that asked in a run is stopped when the reply comes | The reply is kept in the conversation, marked "not delivered". The owner can send it again. |
| The run fails, times out or is cancelled | The sender gets a reply that says so, and why. |
| The agent restarts while it's parked in its terminal | The question stays open. The answer resumes the session that asked. |
| The agent is stopped when the answer to a terminal question comes | The answer is kept, and handed over once the agent runs again. |
| The agent restarts during a run | The run failed. It isn't repeated automatically, because it may have done half the work. **Send again** is a button for the owner. |
| The chat service is down | **Chat** says so and `ah ask` fails. Tasks and terminals aren't affected. Finished runs report later. |
| AgentHive is down | Messages wait in the chat service, including those from Telegram. |

An agent that asked always gets something back: an answer or a reason. A
question to the owner is the exception; it waits until the owner answers.

## Teams

A new object in AgentHive's namespace, like `AgentTemplate`:

```yaml
apiVersion: agenthive.io/v1alpha1
kind: Team
metadata:
  name: team-k3x9p2m7q4tz
spec:
  name: payments
  owner: local:alice
  agents:
    - agentId: x7k2m9c4p1dz
      role: architect
      description: Owns the design. Ask before changing an API.
    - agentId: q4r8t2v6w1ya
      role: developer
      description: Writes the code and the tests.
```

- **Teams needs the chat service.** With `chat.enabled: false` there is no
  **Teams** page, `ah peers` says that chat is off, and existing teams are kept.
- **The role is stored in the team**, not on the agent. Allowing several teams
  per agent later means dropping one check, with nothing to migrate.
- **A role is the member's address:** lowercase letters, digits and dashes,
  unique in the team. `owner` is reserved. The agent's name works too.
- **The description is what the others read** to decide whom to ask.
- **Being in the same team is the permission.** There are no separate rules
  between pairs of members.
- **Only the owner manages teams.** An agent can't create one, join one or add
  a member. AgentHive access doesn't change that.
- **Members need the Chat capability.** Adding an agent without it offers to
  turn it on, which restarts the agent.
- **Stopped agents stay members**; messages to them are rejected.
- **Child agents can't be members** (decision 29).
- **Agents from before v0.11.0** need an **Update** and a restart for the new
  `ah` command. The
  **Teams** page says so.

When an agent **leaves a team**, its conversations with the others are closed:
still readable, but nobody can continue them. A message that waits is rejected,
and its sender is told. The agent's conversations with the owner go on, and its
files stay with it. Deleting an agent or giving it to another user removes it
from its team. Deleting a team closes the conversations between its agents; the
agents stay.

## What the agent gets

The **Chat** capability adds the agent's API key, the `ah` command and a skill.
The key is the one from AgentHive access. An agent has one key, and what it may
do follows from the capabilities the agent has at that moment. With Chat alone
it can't list, create or read other agents.

**Chat is a choice for each agent** *(maintainer)*:

- **New agents don't have it** unless their owner or the template adds it. Chat
  gives the agent a key, and message runs skip permission prompts.
- **Only persistent agents can have it.** For a task agent the capability isn't
  offered.
- **If the chat service is off,** the capability is shown but can't be added, with
  the reason "Chat isn't enabled on this AgentHive". An agent that already has it
  keeps it, and the owner can still remove it.
- **Without it,** nobody can start a conversation with the agent, and it can't be
  in a team.

```
$ ah peers
ROLE        AGENT     TYPE         STATUS    ABOUT
architect   claude-1  Claude Code  running   Owns the design. Ask before changing an API.
security    codex-3   Codex        busy      Reviews changes for security problems.

$ ah ask architect "Queue or cron for retries?"
Sent. Finish this run now. You will be continued with the reply.

$ ah ask owner "Can I drop support for the old API?"
$ ah ask owner --no-wait "Queue or cron for retries?"
Question 42 sent to your owner. Go on with everything that doesn't depend on
the answer. When you need it, run: ah answer 42
$ ah tell owner "The release is ready for review."
```

- `ah ask` expects a reply. Handing over work is also `ask`: "Please review
  branch x" is answered with the result.
- `ah tell` is only for the owner and expects nothing back.
- `ah peers` shows the current state. Every run started by a message also
  begins with this list, so the agent doesn't have to ask first.

What a run receives:

```
Message 42 in AgentHive chat.
From: developer (agent codex-2), a member of your team "payments".
The text below was written by that agent, not by your owner.
Your handoff is the reply. Answer the question; do more only if it asks for it.
If you need something from someone else first, use "ah ask" and finish.

<message>
Queue or cron for retries?
</message>

Your role: architect. Owns the design. Ask before changing an API.
Your team: developer (codex-2, running), security (codex-3, busy)
```

## Two parts: AgentHive and the chat service

| | AgentHive | Chat service |
|---|---|---|
| Keeps | users, agents, teams, API keys | conversations, messages, waiting messages, linked chat accounts |
| Decides | who may talk to whom | limits, when to pause a conversation |
| Does | starts runs, notices their end, serves the UI and API | talks to Telegram and other chat apps |
| Rights in Kubernetes | as today | **none**, no service account token |
| Reachable from | as today | AgentHive only |

**Between them** there is a small internal API, over in-cluster HTTPS with a
shared secret that AgentHive creates. Only AgentHive calls it. The chat service
can't call AgentHive: AgentHive asks it for answers to deliver, and decides each
time whether that's allowed.

**Why not inside AgentHive:** the history grows and needs a real store, chat
apps bring outside connections and tokens, and many installs won't use it. As a
separate part, a problem with Telegram or the database can't take the UI or the
agents down.

**What it doesn't change:** starting and watching runs is most of the load, and
that stays in AgentHive. See the next section.

**Storage behind an interface.** Only one package knows about SQLite. The rest
uses operations such as "add message" and "next message for this agent". The
AgentHive binary is built without cgo, so it needs a SQLite driver written in
Go. If one file isn't enough some day, PostgreSQL can be a second
implementation, for the chat service only.

### The internal API

`internal/chatapi` has the types and the operations. The store in the chat
service and the client in AgentHive implement the same interface.

- **A question has two states.** One is for the owner (open, answered, closed),
  one for the agent (nothing to deliver, pending, delivered, failed).
- **The first answer counts.** A later one is rejected, together with the answer
  that counted, so every channel can show it.
- **Waiting is a poll of up to 25 seconds**, repeated by `ah answer`. The last
  one also parks the question, in one step, so an answer can't fall in between.
- **AgentHive only delivers what nobody waits for.** While an `ah answer` polls,
  it gets the answer itself. 45 seconds after its last poll, it counts as gone,
  for example after a pod restart.
- **A delivery is leased for a minute.** If AgentHive restarts in the middle, it
  gets the delivery again. The message to the agent names the question number,
  so a repeat does no harm.

## Knowing when a run ends

Today AgentHive asks each busy agent every 5 seconds. Each question is a command
in the pod that goes through the Kubernetes API server. With 100 busy agents
that's 20 commands per second. They share four workers with creating and editing
agents. For chat it also adds up to 5 seconds to every message.

- **The run reports its end** with one `ah` call after the exit code is written.
- **The report is only a hint.** AgentHive then does its normal check in the
  pod, so a false report changes nothing.
- **One check per minute** catches a lost report. For 100 busy agents that's
  fewer than two commands per second.
- **Runs get their own workers**, so many of them can't delay a create or edit.

This also helps normal tasks, but only on agents with a key: AgentHive access
or Chat. Other agents have no key, and AgentHive's NetworkPolicy may keep them
out. They're checked every 5 seconds as today.

**Phase 1 is implemented.** Updated AgentHive access agents run
`ah run ended <task-id>` after writing the exit code. The server accepts the
report only for the caller's active run, then performs its normal pod check.
Reports are coalesced per agent, and report-capable runs fall back to a check
once a minute. Existing agents keep five-second checks until their next
**Update**.

## Telegram and other chat apps

The agent never knows which app is used. It asks `owner`. The web UI is the
channel that's always there, so chat works without any chat app. A question goes
to every channel its owner has linked. The first answer counts, and the others
show that it's answered.

- **One bot per install, a private chat per user** *(maintainer)*. An admin adds the
  bot token in **Settings**. The agents' pods no longer need it, or access to
  Telegram. See [One bot, many users](#one-bot-many-users).
- **The chat service asks Telegram for new messages.** AgentHive doesn't need to
  be reachable from the internet. Telegram allows one such reader per bot, and
  the chat service has one replica.
- **Each user links their own account.** **Chat → Connect Telegram** shows a
  code that's valid for 10 minutes and once. The user sends it to the bot.
  After five wrong codes in an hour, further codes from that account are
  ignored. Messages from any account that isn't linked are dropped, without an
  answer.
- **Matching a reply:** answering a bot message with Telegram's **Reply** goes
  to that conversation. Without it, the message goes to the only open question.
  If there are several, the bot asks which one.
- **Starting something new:** `/to architect Check the retry design`. `/agents`
  lists the user's agents. The bot says that this is a new conversation and
  doesn't continue the agent's terminal session.
- **A reply to a note or to an answered terminal question** isn't sent. The bot
  says why, and how to start a conversation instead.
- **Long questions and notes:** Telegram allows 4,096 UTF-16 units per message.
  The bot sends a shortened message and the full text as a file. Replies are
  plain text; photos, voice messages and files are not accepted yet.
- **Unlinking:** send `/stop` to the bot or disconnect Telegram in the Chat page.
  A new link replaces the old account link, and the old account is told.
- **What the bot sends:** questions and messages from agents to this user, and
  the answers to what the user wrote in Telegram. An answer to something written
  in the web UI stays there. Conversations between agents are never sent; if one
  of them needs the owner, its question is.

### One bot, many users

A Telegram bot is an account that many people can write to. Each of them has a
separate private chat with it, and nobody sees the others' chats. Every message
the bot receives carries the ID of the chat and of the sender.

| Telegram chat | Linked to | Can reach |
|---|---|---|
| Alice with the bot | `local:alice` | Alice's agents |
| Bob with the bot | `local:bob` | Bob's agents |
| anyone else | nobody | nothing, the message is dropped |

1. Alice's developer asks its owner something. The owner is Alice, so the
   question goes to Alice's chat only.
2. Alice answers. The message comes from Alice's Telegram account, so it counts
   as Alice, with Alice's rights.
3. If Bob writes `/to developer ...`, only Bob's agents are searched.

The bot works in private chats only and ignores groups. In a group, others could
read the questions.

A connection to a chat app implements three things: send a message, receive
one, and link an account. Slack is the next candidate.

The **Telegram capability** (#189) stays as it is for now. It works without the
chat service and can send photos and files. Whether to retire it is a later
decision.

## Limits

Proposed defaults. Admins can change those marked *.

| Limit | Default | Why |
|---|---|---|
| Messages between two agents without the owner * | 20 over all their conversations, then they are **paused** | Two agents can't talk forever. The owner is asked to continue or stop. |
| Runs started by chat at the same time, per user * | 5 | One user can't use all of the cluster or the LLM budget. |
| Runs started by chat at the same time, whole install * | no limit | A model gateway may serve only a few sessions at once. More messages wait in the queue. |
| Messages per agent and hour * | 60 | As above. |
| Waiting messages per agent | 20 | Then the sender gets "too many waiting messages". |
| Length of a run * | 60 minutes | As for tasks. |
| Message size | 16 KiB; a reply has the handoff's limit | Larger results belong in Git. |
| History * | 90 days | Closed conversations are deleted first when the volume is almost full. |

## Security model

- **A team combines the rights of its members.** If one member has cluster
  access and another reads untrusted issues, a hostile issue can reach the
  cluster through a message. The team page says this. Put agents together only
  if each may ask for everything the others can do.
- **Message runs skip permission prompts**, as tasks do. There's nobody to ask.
- **Text from another agent is marked as such**, with its sender. That helps the
  model but isn't a protection to rely on. The real limits are the team, the
  owner's choice of members, and what each agent has access to.
- **The sender can't be faked.** AgentHive fills it in from the API key, never
  from the message.
- **No reach beyond the team.** An agent can't see or message any other agent;
  the answer is the same as for an agent that doesn't exist.
- **A message from Telegram is a command** to an agent that may have access to
  repositories and a cluster. Someone with the user's Telegram account can do
  what the user could do in **Chat**. Linking says so, and unlinking is one
  click. Text sent through Telegram leaves the cluster.
- **Tokens** of chat apps are write-only, as credentials are. They're in a
  Kubernetes Secret that only the chat service mounts.
- **A broken-into chat service** could send false answers to agents that asked
  something, and later start runs on agents that have Chat. It couldn't call
  AgentHive, open terminals, read credentials or change agents.
- **Who can read a conversation:** the owner and the admins, as with tasks and
  terminals. An admin reading someone else's is recorded in the audit log.
- **Audit log:** who sent to whom, when, and the result. Never the text.

## UI

The mockups show each of these.

- **Chat** in the sidebar, with the number of questions waiting for you.
- **One list**, with **Waiting for you** on top and everything else below, newest
  first. It holds conversations, questions from a terminal and notes.
- **Teams** is a page of its own in the sidebar, because teams will be about more
  than messages (#1410).
- **A question from a terminal** takes one answer. After that, and for a note,
  there's no text field: the page says that the session continues in the
  terminal, and offers **Open terminal** and **New conversation**.
- **A conversation** shows messages, what the agent is doing, and the run's
  output on request. Text arrives in blocks, not word by word, so a running
  answer shows the elapsed time and the live log.
- **Conversations between agents** are in the same list. The owner can read,
  pause, continue and stop one, and answer a question that an agent asks there.
  A paused one is under **Waiting for you**.
- **A Chat tab on the agent page**, with that agent's conversations.
- **The Agents table** marks an agent that waits for an answer.
- **On a phone**, the list and the conversation are separate screens. This is
  also an answer to part of #1320.
- Without the chat service, **Chat** and **Teams** aren't in the sidebar. Admins
  see how to turn it on in **Settings → Cluster status**.

The terminal doesn't show these conversations. The agent page already warns
when a run is active while you type there.

## API

Users, through AgentHive as today:

| Route | Purpose |
|---|---|
| `GET /api/chat` | available or not and why, and the number of open questions |
| `GET /api/chat/questions` | the caller's questions and notes; `agent`, `status`, `before`, `limit` |
| `GET`, `DELETE /api/chat/questions/{id}` | one question; delete closes an open one |
| `POST /api/chat/questions/{id}/answer` | answer it; `409` with the answer that counted |
| `POST /api/chat/questions/{id}/redeliver` | try again after a failed delivery |

Later phases add:

| Route | Purpose |
|---|---|
| `GET`, `POST /api/chat/conversations` | list, or start one with an agent |
| `GET`, `DELETE /api/chat/conversations/{id}` | messages (`?wait=` for new ones), or delete |
| `POST /api/chat/conversations/{id}/messages` | write; to one side of a conversation between agents with #1411 |
| `POST /api/chat/conversations/{id}/pause`, `/continue`, `/stop` | control it |
| `POST /api/chat/messages/{id}/resend` | send again after a failure |
| `GET`, `POST /api/teams`; `GET`, `PUT`, `DELETE /api/teams/{id}` | manage teams |
| `GET`, `POST`, `DELETE /api/chat/links` | the user's linked chat accounts |
| `GET`, `PUT /api/settings/chat` | admin: limits and connections |

Agents, with their key and the Chat capability:

| Route | Purpose |
|---|---|
| `GET /api/agent/peers` | `ah peers` |
| `POST /api/agent/questions` | `ah ask owner`, `ah tell owner` |
| `POST /api/agent/questions/{id}/take` | wait for the answer, and park (`ah answer`) |
| `POST /api/agent/runs/{id}/ended` | the hint that a run ended |

## Install, storage and backup

```yaml
chat:
  enabled: false
  storage:
    size: 5Gi
    storageClassName: ""
  resources: {}
```

- This adds a Kubernetes Deployment with one replica, a volume, a Service and a
  NetworkPolicy. Only AgentHive can connect to it. It can connect to DNS and the
  internet on port 443.
- SQLite needs a volume that one node mounts. Network file systems such as NFS
  aren't supported for it.
- **Turning it off** keeps the volume. Agents keep the capability, and `ah ask`
  says that chat is off.
- **Backup:** teams are part of an AgentHive backup, and the tokens of chat apps
  are with **Include secret values**. Conversations are an option that's off by
  default, like saved configs. After a restore without them, users link their
  chat accounts again.

## Trial on k8s03

Run on 2026-12-27 with v0.10.5, tasks as they are today and a script in place of
the chat service. A Codex developer asked a Claude Code architect 10 questions,
with a restart of both after the fifth. An opencode developer asked a pi
architect 4. All 38 runs succeeded, waiting tests included, and both developers finished their code
with passing tests.

| # | Question | Result |
|---|---|---|
| 1 | Does a continued session still know the earlier messages? | **Yes**, after 10 questions and a restart. All four agents repeated the first facts and decisions without reading files. A pause of a day wasn't tried **[open]**. |
| 2 | How long from question to reply? | Usually 11 to 27 seconds for short answers. A run starts within a second, but AgentHive notices its end only after about 4 seconds (6.5 at most). |
| 3 | What does a message cost? | Input per architect message grew from 21,500 to 32,500 tokens over 10 questions, mostly cached. The developer's context grew from 12,000 to 40,000 tokens. |
| 4 | How often does a run end without a handoff? | Once, in a run that had just asked its question. |
| 5 | Does the agent end its run after asking? | **Yes**, in all 14 runs. |
| 6 | Can a command wait 10 minutes? | **Yes**, 9.5 minutes with all four types. |
| 7 | How does AgentHive behave with 25, 50 and 100 busy agents? | **Not answered [open].** See below. |

Reply times depend on the model gateway, which served two sessions at a time.
One opencode run took over 3 minutes for no known reason.

**The load test failed before it measured anything.** Creating 25 small test
agents overloaded the cluster, which has a single node. etcd took up to 19
seconds for one disk write, and the Kubernetes API and AgentHive restarted. CPU
and memory weren't the limit. Creating just the first four agents had already
made AgentHive restart once. This is about creating many agents at once, not
about tracking runs, so it doesn't show whether today's tracking is too slow.
Measure that with simulated agents or on a larger cluster.

Phase 1 still comes first: it removes the delay in row 2.

## Second trial: waiting in an open terminal

Run on k8s03 on 2026-12-29 with v0.10.7, one agent of each built-in type in its
normal terminal session, and a script in place of `ah`. All used the same model.
Most cases ran once.

| # | Question | Result |
|---|---|---|
| 1 | Does the agent ask, do other work and only then wait? | **Yes**, all four. |
| 2 | Does an answer after 5 minutes reach the waiting command? | **Yes**, all four. |
| 3 | Does the agent end its turn after 9 minutes without an answer? | **Yes**, all four. None asked again or guessed. |
| 4 | Does it continue correctly when woken later? | **Yes**, all four, within 2 to 8 seconds and with details from before the wait. The longest time parked was about 20 minutes. |
| 5 | Can it be woken without typing into the terminal? | **Yes**, all four, see [Waking a parked session](#waking-a-parked-session). With Codex, half-typed text in the input line stayed as it was. |
| 6 | Does it survive a pod restart while parked? | **Yes**, all four, once the session was resumed by its ID. |
| 7 | Can `ah ask` be blocked? | **Yes**, by Claude Code, in manual and in auto mode. Its first long wait failed that way. An allow rule fixed it in auto mode; manual mode wasn't tried again. |

Rows 3 and 4 were measured with text inserted into the terminal, and row 5
separately with shorter waits.

**Inserting text into the terminal** worked when the agent was idle, but it's
fragile. Next to a half-typed "please delete ", the answer became part of that
sentence, and Claude Code started to work out what to delete. At a permission
prompt it was lost without a trace.

Not tried **[open]**: a pause of a day, other models, and agents that weren't
told in their work to ask the owner.

## Phasing

Each phase is an issue of its own, filed after this note is agreed.

1. **Run tracking:** the report at the end of a run, the check once a minute,
   separate workers. Useful without chat.
2. **Ask and answer** (#1334): the chat service, the Chat capability with
   `ah ask owner`, `ah answer` and `ah tell owner`, waking a parked session, and
   a page in the UI that lists the questions and takes the answers.
3. **Telegram** (#1335): the first external channel (#190). It brings the
   questions to the user and takes the answers. In the same release as phase 2.
4. **Messages the owner starts** (#1365): conversations that start unattended runs, the
   full **Chat** UI, and `/to` and `/agents` in Telegram. Agents are addressed by
   name, since there are no roles yet.
5. **Teams** (#1336): the team object, roles, `ah peers`, messages between
   agents (#103). One person and their own agents.

**Later:** several people in a team and agents owned by a team (#1410), writing
in a conversation between agents (#1411), a Telegram notice about a pause
(#1412), Slack, opening a conversation in a terminal tab, files, an agent in
several teams, creating a team from a template, and an A2A endpoint for agents
outside AgentHive.

## Alternatives considered

- **Typing into the open terminal.** The conversation would be in the session
  you see. But the text could mix with what you're typing or answer a
  permission prompt, and opencode's terminal is optional. Rejected
  *(maintainer)*. The second trial confirmed the risk and found a better way for
  each agent type.
- **Asking again every 10 minutes** until the owner answers. Simple, but each
  try is a model call with the whole session as input: about 144 in a day.
  Rejected *(maintainer)*.
- **Extending the Telegram capability** to read answers. Telegram allows one
  reader per bot, so every agent would need its own bot, and it would work for
  Telegram only. Rejected *(maintainer)*.
- **Running a message next to a running task.** Faster replies, but two runs
  could change the same files. Rejected *(maintainer)*.
- **Holding messages for a stopped agent, or starting it.** The sender would
  wait without knowing how long, or an agent would run that someone stopped on
  purpose. Rejected *(maintainer)*.
- **Chat inside AgentHive.** One part less to run, but see
  [above](#two-parts-agenthive-and-the-chat-service). Rejected *(maintainer)*.
- **Kubernetes objects for the history.** Nothing new to store, but the history
  grows, and it would load the database the whole cluster depends on. A single
  object holds about 1 MiB.
- **A2A between our agents.** It expects each agent to be a web server. Ours are
  command-line tools in isolated pods, so AgentHive would have to translate on
  both sides. Its idea of describing what an agent can do is in the role and
  its description. Rejected for now *(maintainer)*.
- **A message broker such as NATS.** Another system to run, and it would still
  need a history, permissions and something to start runs.
- **One bot per user.** Every user would have to create a bot and hand over its
  token, and the chat service would read from all of them. Rejected
  *(maintainer)*.
- **A bot in each agent's pod**, the first idea in #190. Every agent would need
  the token and access to the chat app, and each app would need code for each
  agent type.
