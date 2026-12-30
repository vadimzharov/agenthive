# Ask helper

**Ask helper** answers questions about the page you are on. An AI agent that
your admin has chosen reads the built-in documentation and explains it for your
situation. If you are an admin and no helper is set up, the button shows the
setup steps. Other users see it after an admin chooses a helper.

The helper knows the documentation and the few values the page sends with your
question. It can't look at your agents, change anything, or click for you.

## Where you find it

| Page | Where |
|---|---|
| **New instance**, **Edit** and templates | In the dialog header, for the step you are on |
| **Agents**, **Templates**, **Repositories**, **Saved configs**, **Webhooks**, **API keys** | In the page header |
| **Credentials** | In the page header and in the form for a new or existing entry |
| **Images** | In the page header on **Recipes**, **Builds**, and **Build target**; the recipe editor and failed build use their own context |
| **Harness**, **Network** (admins) | In the page header, also for one capability and in the preset editor |
| **Settings** (admins) | In the page header |
| **Chat** | In the page header, including when Chat is off or unavailable |
| An agent | In the page header on every tab, including **Network** and **Status** |

When an agent failed to start, the same header button explains the failure. It
uses the error and the optional log lines shown on **Status**; there is no
second button on that tab.

## Ask a question

1. Click **Ask helper**. The panel opens beside the page and keeps what you
   typed in a form. On a phone it covers the form.
2. Pick a suggested question or type your own, and click **Ask**.
3. Read the answer and check it before you use it. It comes from a model and can
   be wrong. The page it's based on is usually linked.

Type again to ask a follow-up. In a dialog, the conversation continues when you
go to the next step. **New question** starts over. You can close the panel and
open it again in the same browser tab without losing the conversation.

A question may take up to 60 seconds. You can have one open question at a time.

## What is sent

**Show what is sent** lists every value that goes with your question, such as the
agent type, the current step and the message on screen. On page lists, it sends
counts and a safe message; Images also sends the open tab, and Settings sends
the open group. The Chat page sends its tab, Chat availability, Telegram setup
states, the open question count, and the number of agents with Chat and total
agents. Settings → Chat sends the group, Chat availability and Telegram bot
state. AgentHive adds your role and its version.

On an agent page, it sends the agent type, mode, state, open tab, enabled
capability IDs, whether it is a child agent, whether **Edit** is available, and
whether the agent is on hold after a restore. When you open **Ask helper**, it
also loads the network mode and effective preset names from the agent's Network
details. Those network values are left out if they can't be loaded.

| You can turn off | Where | At the start |
|---|---|---|
| Dockerfile | Images | On |
| Rules, host names | Egress preset editor | On |
| Recent log lines | Agent that failed to start | Off, because logs can contain secrets |

Names and values of saved entries, API keys, webhook secrets, credentials,
tokens, repository URLs and hostnames are not sent from page lists. Values of
credentials, environment variables, `opencode.json`, task instructions and
repository settings are never sent. Agent names, repositories, URLs, hostnames,
credentials, environment values, task instructions and logs are not sent from
an agent page. Capability IDs and preset names can be set by an admin, so treat
them as untrusted text. Some errors in dialogs and build logs can include
addresses; check **Show what is sent** before asking.

**Questions aren't private.** The helper's owner and the admins can read them.
Don't paste passwords, keys or other secrets.

## If it doesn't work

| You see | What to do |
|---|---|
| The helper didn't answer within 60 seconds | Try again. Its model may be busy. |
| Too many questions are waiting | Your question wasn't sent. Try again in a minute. |
| You already have an open question | Wait for the answer, or cancel it. It may be in another tab. |
| The helper isn't running | Ask an admin to start it. The panel links to the documentation of the page. |
| This conversation is too old to continue | Start a new question. |
| The answer is wrong or too general | Name the setting or the error in a follow-up, or open the linked page. |
