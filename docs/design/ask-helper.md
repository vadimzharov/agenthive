# Design note: Ask helper

Status: **phase 3 implemented**; the agreed choices are under
[Decisions](#decisions). The panel is available on Agents, Templates,
Repositories, Saved configs, Webhooks, API keys, Credentials, Images, Harness,
Network, Settings, the create and edit dialogs, and every tab on an agent page.
On a failed agent, the header uses the failure-specific context.

**Conclusion:** a question is a normal **task** on one helper agent that an
admin chooses. Each agent type that ships with AgentHive (Claude Code, Codex,
opencode, pi) can be the helper. Three things make tasks fast
enough: AgentHive puts the documentation for the user's current page into the
prompt, turns the handoff file off, and shows the task's live log instead of
waiting for the task to end. The helper answers one question at a time.

## Goals and non-goals

Goals:

- Ask about what's on screen on the Images page, without explaining where you are.
- Works with every agent type that ships with AgentHive.
- First text of an answer within about 5 seconds on a fast enough model.
- Users never get access to the helper agent itself.

Non-goals for the first version:

- Agent types that an admin added on the Harness page.
- Several helper agents. Planned later, as a separate feature.
- The helper changing anything in AgentHive.
- Private questions. The helper's owner and admins can read them.
- Reading live state, such as another agent's status or events.

## Measurements

Seven test questions on a test cluster (AgentHive v0.9.9). Times are seconds
from sending the question. Small samples: they show the size of the effect,
not exact values.

| How the question is asked | First text | Full answer |
|---|---|---|
| Plain task, the agent searches the docs itself | 27–47 | 27–47 |
| Task as designed here, on pi | 6–9 | 7–10 |
| The same, follow-up question | 3–4 | 4–5 |
| opencode 2.x server API, with the docs page | 3–7 | 6–12 |

- The task rows for pi used one self-hosted model with a single request slot.
- Starting a task takes under a second. Almost all the time is the model.
- **Claude Code and Codex** were as fast with a gateway that had a second
  slot and a second model behind it. With the single slot they gave no answer
  within 120 seconds. The cause isn't known; phase 1 has to find it.
- **opencode 1.x** took 12–89 seconds with the single slot. It asks the model
  for a conversation title just before the real question. The gateway rejects
  the overlapping request, and opencode waits before it tries again.
- **Without page context**, three of seven questions were misunderstood.
- **With only the current page**, no agent found that Telegram is an
  alternative to SMS notifications. An agent that searched the docs did.
- **Docs gap:** asked for `azure-cli`, the helper suggests an Alpine package
  that the checked Alpine repositories don't have.

The opencode server API is a little faster, but it works for one agent type
and differs between 1.x and 2.x. It isn't used.

## The helper agent

An admin chooses it in **Settings**. The choice is stored by agent ID.

An agent can be chosen if it:

- is a persistent agent of a type that ships with AgentHive;
- has the AgentHive docs capability;
- has neither AgentHive access nor the Kubernetes sandbox. A question could
  otherwise make it change other agents or a cluster.

The same check runs on every question, because the agent can be edited later.
The built-in **AgentHive helper** template stays the way to create one.

## A question, step by step

1. The UI sends the question, the place in the UI, and the listed fields.
2. AgentHive checks the limits and builds the prompt:
   - fixed rules: answer from the supplied section straight away when it is
     enough; otherwise open up to three best-matching pages from the built-in
     Markdown index before saying the docs don't cover it. Give only steps and
     names found in supplied or opened docs, and cite only those pages;
   - the place, the role, the chosen values and the message on screen, marked
     as data and not instructions;
   - whole sections for the current page, starting at its anchor and then
     matching the open tab, message and question in page order, up to 10,000
     characters. Oversized sections stop at a paragraph; the prompt names
     headings and Markdown paths left out;
   - titles, short descriptions and Markdown paths from `llms.txt`, with moved
     redirect pages omitted, so the agent can look further;
   - for new-agent, edit-agent and template questions, the goal-to-capability
     table from the capabilities index;
   - the question.
3. It queues a task with the handoff off and a limit of 60 seconds.
4. The UI follows the answer while it's written. The end of the log ends the
   answer. The task's status can be up to 5 seconds later.
5. A follow-up continues that task, with the current place sent again.

Text comes in one to three blocks, not word by word, so the panel shows
"Working" with the elapsed time.

### Finding the answer in the log

Agents print more than the answer: a banner, the repeated prompt, warnings,
empty `<think>` tags. AgentHive has a rule in code for each of the four
built-in types, with tests on recorded output. Codex's answer, for example,
starts after the line `codex` and ends before `tokens used`. Claude Code's
own diagnostic lines (starting with `[claude-code:`) are stripped from the
start of the output. If a rule finds no answer, for example after a CLI
update, the panel shows the whole output instead of nothing.

## API

| Route | Purpose |
|---|---|
| `GET /api/helper` | available or not, and why |
| `POST /api/helper/questions` | ask, or continue with `continue` |
| `GET /api/helper/questions/{id}` | state, questions ahead, answer so far (`?wait=`) |
| `DELETE /api/helper/questions/{id}` | cancel |
| `GET`, `PUT /api/settings/helper` | admin: choose the helper or turn it off |

- Any signed-in user can ask. API keys can't use these routes at first.
- A question belongs to the user who asked it. For anyone else it returns 404.
- A question remembers its agent, so several helpers can be added later.

## Limits

- One waiting or running question per user.
- The queue holds 10 tasks. When it's full, the question isn't sent, and the
  text stays in the box.
- An agent keeps its 20 newest tasks. An older conversation can't be
  continued, and the panel says so.

The model or its gateway can also be busy. AgentHive can't see that, so the
panel says that speed depends on the helper's model and how busy it is.

## Page context

One small definition per place, next to `web/src/lib/docsLinks.js`: name, docs
section, fields to send, suggested questions. The Harness capability detail
also sends the catalog's built-in capability docs path separately; the server
accepts it only when that page exists in the built-in docs. A custom capability
without a docs page sends no extra path.

- Only listed fields are sent. Page lists send counts and a safe on-screen
  message; Images also sends its open tab, and Settings sends its open group.
  Template dialogs use a place for each step. A new form field isn't sent until
  it's added.
- The agent page sends type, mode, state, open tab, enabled capability IDs,
  child status, Edit availability and restore-hold status. Its Network mode and
  effective preset names are loaded only when the panel opens, from the
  user-readable agent network endpoint; unavailable network context is omitted.
- Capability IDs and preset names can be admin-created text. They have length
  and identifier limits and remain untrusted prompt data.
- Never sent: credential values, passwords, API keys, custom environment
  values, page record names, repository URLs and hostnames. Task instructions
  and `opencode.json` are left out too.
- **Show what is sent** shows the exact text. Larger content, such as a
  Dockerfile, can be switched off.

## Security

- **Questions aren't private.** All questions run in one container with one
  workspace. A crafted question could read files left by another one. The
  panel says so next to the **Ask** button.
- **Untrusted text.** Build logs and errors can contain instructions for the
  model. The limits on the helper's capabilities above keep the damage small.
- **Answers are text.** They're rendered as Markdown without HTML or remote
  images. Links to this install's docs are links; other addresses are shown
  as text. Before an answer is returned, the server checks every `/docs/`
  link against the pages it actually serves (Markdown links, bare paths,
  paths in backticks, with or without an anchor, and the `.md` form). The
  check scans the docs folder directly (the same way `handleDocs` serves
  pages), so it works even when `llms.txt` is incomplete. A link to a
  missing page becomes plain text: the label is kept for Markdown links,
  bare paths are replaced with "the documentation". Links to other sites
  (like `https://kubernetes.io/docs/...`) are left unchanged. Code blocks
  are left unchanged. If the docs folder can't be read, the answer is
  passed through without modification.
- **Audit log:** who asked, from which place, and the result. Not the text.

## Screens

Mockups are on #1015: Images with an answer, the create dialog, all panel
states, and the setting.

The panel opens beside the page or dialog and never clears a form. Admins
without a helper see a setup step; other users don't see the button.

## Phases

1. **API:** setting, routes, prompt, answer rules, limits, OpenAPI. Includes
   the Claude Code and Codex failure, and a test of `--title` to stop
   opencode's extra request.
2. **Panel on Images**, with every state.
3. **More places:** implemented in #1257. Create and edit dialog, Harness,
   Credentials, Network, a failed agent, and the setup step for admins.
4. **Docs and tests:** user and admin guide, security reference, test
   questions per place. The docs gaps can be fixed earlier.

## Decisions

By the maintainer, 2026-12-14 and 2026-12-24:

- One shared helper, chosen by an admin; users don't get access to it.
- Any of the four agent types that ship with AgentHive can be the helper, so
  questions are tasks. Types added by admins can't. The rules for finding the
  answer are in code, not in agent definitions.
- The docs for the current page go into the prompt.
- The target is 5 seconds to the first text. Users are told that speed
  depends on the helper's model.
- Waiting behind other questions is fine. Several helpers come later.
- 60 seconds per question, and one open question per user.
- An agent with AgentHive access or the Kubernetes sandbox is refused, not
  only warned about.
- API keys can't use the question routes in the first version.
