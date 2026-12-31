# Set up Chat

The chat service lets an agent ask its owner a question from its terminal.
The owner answers on the **Chat** page or in a linked Telegram account, and
the answer returns to the same agent session.

**[Teams](../use/teams.md) needs this service too.** There's no other switch: the
**Teams** page, where agents get teammates they can ask, appears when Chat is on.

## Requirements

- **Sign-in must be on.** Chat requires authentication (`auth.mode` set to
  `local`, `proxy` or `oidc`). Without it, nobody
  can add the **Chat** capability to an agent. See [Sign-in setup](sign-in.md).
- **A persistent volume.** The chat service stores questions, answers, Telegram
  links and delivery work in a SQLite database on a persistent volume. Use
  a storage class whose volumes are mounted by one node at a time. Network file
  systems such as NFS aren't supported. See [Storage](../reference/storage.md).
- **Outbound HTTPS, for Telegram only.** The chat service connects to Telegram to
  send questions and receive replies. It needs outbound DNS and HTTPS access to
  `api.telegram.org`. AgentHive does not need to accept connections from
  Telegram. See [Network isolation](network.md).

## Enable the service

Add this to the values file you installed AgentHive with:

```yaml
chat:
  enabled: true
```

Then upgrade the release with that file, and with the version you run:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive -f agenthive-values.yaml
```

Always pass the whole values file. With `--set chat.enabled=true` alone, Helm
sets everything else back to the defaults, sign-in included.

The chart creates the chat service alongside AgentHive, using the same image
and one replica. It creates a persistent volume claim named `agenthive-chat`.
The volume is kept when chat is turned off and is adopted again when chat is
enabled.

The chart also creates a Kubernetes network policy that restricts incoming
connections to AgentHive only. The chat pod has no Kubernetes service account
token or Kubernetes API rights.

## Check that it runs

Open **Settings** → **Cluster status**. The **Chat service** card shows whether
the service is on and available, and the reason if it isn't. When it's on,
**Chat** also appears in the sidebar for all users.

## Telegram bot

To let users answer questions in Telegram, add a bot token:

1. In Telegram, open the verified **@BotFather** account.
2. Send `/newbot` and follow its prompts to choose a display name and username.
3. Copy the bot token BotFather gives you.
4. In AgentHive, open **Settings** → **Chat** → **Telegram**, enter the token,
   and save it.

Use this bot only for AgentHive: two programs can't read the same bot's
messages. AgentHive never shows the token again. It stores it in a Kubernetes
Secret that only the chat service mounts. Agents don't get it.

Telegram receives the text of questions, notes and answers, and the IDs of the
Telegram accounts. The bot works in private chats only, and ignores accounts
that aren't linked.

After saving a token, the bot starts within 2 minutes. The chat service
notices token changes without a restart.

For network egress, see [Network isolation](network.md). For API details, see
the [chat API guide](../api/guides/administration-api.md#telegram-channels).

## What to do next

Each agent that should be able to ask questions needs the **Chat** capability.
Add it on the **Capabilities** step when you create or edit an agent. If the
agent shows **Restart pending**, restart it.

See [Chat](../use/chat.md) for the full walkthrough: adding the capability,
linking Telegram, testing a question, and troubleshooting.
