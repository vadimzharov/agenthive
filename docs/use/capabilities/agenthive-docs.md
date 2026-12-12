# AgentHive docs

The AgentHive docs capability lets an agent read the documentation served by
this AgentHive instance. It answers questions from the live docs, so its
answers match the version you run. It gets **no API key** and cannot see or
change agents, settings, or credentials.

## How to enable

Add **AgentHive docs** on the **Capabilities** step. It has no settings to
configure. The agent receives `AGENTHIVE_DOCS_URL` pointing to the docs site
and a skill that explains how to find pages and look up API operations. The
skill can be edited on the Harness page.

## What the agent can do

The agent can:

- Read the page index at `$AGENTHIVE_DOCS_URL/llms.txt` to find relevant pages
- Fetch any documentation page as Markdown
- Download and filter the OpenAPI document for API questions
- Name the page it used in its answer

The agent cannot:

- Access the AgentHive API or create, read, or change agents
- See credentials, settings, or other agents' data
- Change anything on this AgentHive install

When the documentation does not answer a question, the agent should say so
instead of guessing.

## The AgentHive helper template

The **AgentHive helper** built-in template uses this capability. It creates an
opencode agent that answers questions about AgentHive from the documentation of
your own install. You supply a model API key or LLM gateway, and the agent
handles the rest. See [Built-in templates](../templates.md#built-in-templates).

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (the agent needs `curl` and `jq` from the toolbox)
- **Authentication**: works in every sign-in mode, including `auth.mode=none`

## Network policy note

With `auth.mode: proxy` and AgentHive's network policy enabled, agents with
this capability can reach AgentHive's HTTPS port (8443). The agent namespace
is labeled `agenthive.io/agenthive-docs: "true"`, and the network policy
admits that label on port 8443. See [Network isolation](../../admin/network.md#restrict-who-can-reach-agenthive).

## See also

- [Built-in templates](../templates.md#built-in-templates): the AgentHive helper template
- [Agent environment variables](../../reference/agent-environment.md): `AGENTHIVE_DOCS_URL`
- [Network isolation](../../admin/network.md): the `agenthive.io/agenthive-docs` namespace label
