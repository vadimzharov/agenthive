# Set up Chat

The chat service lets an agent ask its owner a question from its terminal.
The owner answers on the **Chat** page or in a linked Telegram account, and
the answer returns to the same agent session.

## Requirements

- **Sign-in must be on.** Chat requires authentication (`auth.mode` set to
  `local`, `proxy` or `oidc`). An agent with the **Chat** capability won't
  start if sign-in is off. See [Sign-in setup](sign-in.md).
- **A persistent volume.** The chat service stores questions, answers, Telegram
  links and delivery work in a SQLite database on a persistent volume. Choose
  a storage class that supports a single read/write mount; NFS is not supported
  for SQLite storage. See [Storage](../reference/storage.md).
- **Outbound HTTPS.** The chat service connects to Telegram to send questions
  and receive replies. It needs outbound DNS and HTTPS access to
  `api.telegram.org`. AgentHive does not need to accept connections from
  Telegram. See [Network isolation](network.md).

## Enable the service

Set `chat.enabled` to `true` in the AgentHive Helm values and upgrade the
release:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --namespace agenthive \
  --set chat.enabled=true
```

The chart creates the chat service alongside AgentHive, using the same image
and one replica. It creates a persistent volume claim named `agenthive-chat`.
The volume is kept when chat is turned off and is adopted again when chat is
enabled.

The chart also creates a Kubernetes network policy that restricts incoming
connections to AgentHive only. The chat pod has no Kubernetes service account
token or Kubernetes API rights.

## Check that it runs

Open **Settings** → **Cluster status**. The **Chat** row shows whether the
service is available. If it shows a reason, the settings appear when it's
back.

## Telegram bot

To let users answer questions in Telegram, add a bot token:

1. In Telegram, open the verified **@BotFather** account.
2. Send `/newbot` and follow its prompts to choose a display name and username.
3. Copy the bot token BotFather gives you.
4. In AgentHive, open **Settings** → **Chat** → **Telegram**, enter the token,
   and save it.

Use this bot only for AgentHive: two programs can't read the same bot's
messages. The token is write-only in AgentHive — it is stored in a Kubernetes
Secret and mounted only into the chat service. It is not placed in an agent's
pod.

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
