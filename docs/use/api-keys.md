# API keys

An API key lets a program use AgentHive as you: a script, a CI job, the `ah`
command-line tool, or a coding agent on your own computer. You don't need one
to use AgentHive in the browser.

Agents inside AgentHive don't need one of your keys either. To let an agent
manage other agents, give it the
[AgentHive access](capabilities/agenthive-access.md) capability: it gets its own
key, which reaches only the agents it creates.

![API keys page with a documentation example key](../images/api-keys.png)

## Create a key and see its value

1. Open **API keys** in the sidebar and click **Create key**.
2. Give it a **Name** that says where you'll use it, such as `laptop` or
   `nightly-ci`.
3. Choose a **Scope**:
    - **Read-only** can look, but not change anything. Use it for a dashboard
      or a script that only checks on your agents.
    - **Full access** can do what you can do, including creating and deleting
      agents. You need it to start work from a script or from a coding agent.
4. Set **Expiry** in days. Every key expires. The dialog shows the current
   default and maximum set by your admin.
5. Click **Create key**, then **Copy**.

**Copy the key value before you close the window.** AgentHive shows the key
value only once, at creation, and can't show it again. If you lose it, revoke
it and create another.

If **API keys** isn't in your sidebar, this install runs without sign-in, and
keys aren't available.

## Use a key

- **From a coding agent on your computer:** follow
  [Use from a local coding agent](local-coding-agent.md).
- **From the command line:** see the [`ah` CLI](../reference/cli.md).
- **From your own script:** see
  [Getting started with the API](../api/guides/getting-started.md).

## Keep keys safe

Anyone who has a full-access key can do what you can do in AgentHive. If you're
an admin, that includes everything an admin can do.

- **Store keys like passwords**, in a password manager or your CI system's
  secret store. Never commit one to a repository.
- **Use one key for each place**, so you can revoke one without breaking the
  others. You can have up to 10 active keys.
- **Pick the smallest scope that works**, and a short expiry for a short job.

## Replace or revoke a key

A key's expiry can't be extended. To replace a key, create a new one, switch
your script to it, and then revoke the old one.

**Revoke** stops a key immediately. Do this in the browser: a key can't revoke
itself or other keys. **Last used** helps you find keys you no longer need, but
it's updated at most once an hour.

## If a key stops working

Check its **Status** on the **API keys** page:

- **Expired**: create a new key. Expired keys disappear from the list after
  about a week.
- **Inactive**: your admin changed how people sign in to AgentHive, and the key
  belongs to your old sign-in. Create a new key.
- **Active**, but some requests are refused: the key may be read-only. Create a
  full-access key if the script needs to change something.

Admins: see [API keys](../admin/users-and-access.md#api-keys) in Users and
access for limits, and the
[security reference](../reference/security.md#api-key-threat-model) for how keys
are stored and checked.
