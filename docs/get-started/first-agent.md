# Your first agent

This page creates an opencode agent that works on one of your git
repositories and talks to a model through your team's LLM gateway, then
asks it a question about the code. It takes about ten minutes, most of it
setting up the two credentials the agent needs. You only do that once:
every later agent reuses them.

You need a running AgentHive you can sign in to (see
[Install in 5 minutes](install.md)), a git repository you can add a deploy
key to, and an OpenAI-compatible LLM gateway (LiteLLM, for example) with a
key for it. Using Claude Code or Codex with your own subscription instead?
See [the note at the end](#claude-code-or-codex-with-a-subscription).

## 1. Save the gateway (admin)

Sign in as an admin, open **Settings**, and under **LLM gateway endpoints**
add the gateway: a name (this guide uses `team-gateway`), its base URL
(for example `https://llm-gateway.example.com/v1`) and the model names it
serves. Users then pick it by name instead of typing the URL. The key isn't
stored here: each user brings their own, in the next steps.

The rest of this page works as a regular user (`alice` in the screenshots).

## 2. Add an SSH key for the repository

AgentHive clones repositories over SSH, with a key you give it. Make a key
pair just for AgentHive:

```sh
ssh-keygen -t ed25519 -N '' -C agenthive -f agenthive-key
ssh-keyscan -t ed25519 github.com > known_hosts
```

Add `agenthive-key.pub` to the repository as a deploy key (on GitHub:
**Settings → Deploy keys**). Allow write access if the agent should push.

In AgentHive, open **Credentials** and click **New SSH key**. Give it a
name (`github-deploy-key`), and paste `agenthive-key` into **Private key**,
`agenthive-key.pub` into **Public key** and the `known_hosts` line into
**Known hosts**. Without **Known hosts** the clone fails: there's nobody
to confirm an unknown server key.

## 3. Add the gateway key

Still on **Credentials**, click **New env bundle**. An env bundle is a set
of environment variables the agent gets. Name it `llm-gateway-key` and add
one variable, `LLM_API_KEY`, with your gateway key as its value. AgentHive
never shows the value again after you save it, only the variable name.

## 4. Create the agent

On **Agents**, click **New instance**. The dialog has six steps; this agent
needs three of them.

**Step 1, Agent.** Type the name `hello-agent` at the top. Keep **opencode**
and **Persistent** selected. Under **LLM gateway**, pick `team-gateway`,
then switch the same list to **Custom: type a base URL and models**. The
fields stay filled in from the saved gateway, and **Make this the default
model** is checked automatically. The endpoint's first model becomes
opencode's default for new sessions; you can clear the checkbox if you
prefer not to use it.

![Step 1 with opencode, Persistent and the gateway filled in](../images/gs-agent-step1.png)

**Step 2, Repositories.** Click **Add repository**, type the repository's
SSH URL under **Add by SSH URL** (for example
`git@github.com:example-org/hello-app.git`), click **Add**, then close the
picker. With one repository, AgentHive clones it into `/workspace`.

![Step 2 with one repository added](../images/gs-agent-step2.png)

**Step 5, Credentials.** Pick `github-deploy-key` as the **SSH deploy
key**. Click **Add env secret** and tick `llm-gateway-key`.

![Step 5 with the SSH key and the gateway key attached](../images/gs-agent-step5.png)

**Step 6, Review** shows everything at once. Click **Create**.

![The Review step](../images/gs-agent-review.png)

The new agent appears on the **Agents** page as **Provisioning** while
AgentHive creates its namespace, clones the repository and starts it. After
a minute or so it shows **Running**.

![hello-agent running on the Agents page](../images/gs-agents-running.png)

If it stops at **Failed** or **Degraded** instead, open it and look at the
**Status** tab; [Troubleshooting](../reference/troubleshooting.md) lists the
usual causes, such as a deploy key the git host doesn't accept.

## 5. Ask it something

Click `hello-agent` to open its page. The **TTY** tab is opencode's
terminal interface, running inside the agent. Type a question about the
code and press **Enter**, for example:

```text
Read README.md and explain in three short bullet points what this project does.
```

opencode reads the files in `/workspace` and answers. The footer shows the
model it used, here the gateway's.

![opencode answering in the TTY tab](../images/gs-agent-tty.png)

The agent keeps running when you close the page, and its workspace is kept
across restarts. [Work with an agent](../use/agent-page.md) covers the
other tabs: a plain shell (**Bash**), file uploads (**Files**), queued
**Tasks** and **Status**.

## Save its config (optional)

Once an agent is set up the way you like, **Save config** in its row on the
**Agents** page saves a snapshot of its configuration. New agents of the
same type can start from it with **Start from a saved config** in step 1.
See [Saved configs](../use/credentials.md#saved-configs).

## Claude Code or Codex with a subscription {#claude-code-or-codex-with-a-subscription}

To use your own Claude or ChatGPT subscription instead of a gateway, choose
**Claude Code** or **Codex CLI** in step 1 and leave **LLM gateway** at
**None**. Skip step 3. When the agent is running, sign in from its **TTY**
tab the way you would on your own machine (`/login` in Claude Code). Then
**Save config**: for Claude Code and Codex the saved config includes the
login, so agents started from it are already signed in.

## Next

[Your first task](first-task.md): hand work to an agent and come back for
the result.
