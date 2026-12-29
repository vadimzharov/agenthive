# Turn on chat

The chat service lets an agent ask its owner a question from its terminal. The owner can answer in AgentHive or in a linked Telegram account, and the answer returns to the same agent session.

## Enable the service

Set `chat.enabled` to `true` in the AgentHive Helm values and upgrade the release. The service uses a persistent volume for questions, answers, Telegram links, and pending delivery work. It needs outbound DNS and HTTPS access to Telegram. The chat service does not have a public address.

## Create a Telegram bot

1. In Telegram, open the verified **@BotFather** account.
2. Send `/newbot` and follow its prompts to choose a display name and username.
3. Copy the bot token BotFather gives you.
4. In AgentHive, open **Settings → Chat → Telegram**, enter the token, and save it.

Use this bot only for AgentHive: two programs can't read the same bot's messages.

The token is write-only in AgentHive. AgentHive stores it in a Kubernetes Secret and mounts that Secret only into the chat service. It is not placed in an agent's pod. After saving a token, the bot starts within 2 minutes. The chat service notices token changes without a restart.

## What leaves the cluster

The chat service connects to Telegram to send agent questions and notes and to receive replies. Telegram receives the question or note text and the Telegram account IDs needed to route messages. Replies come back to AgentHive over the chat service's outbound connection. AgentHive does not need to accept connections from Telegram.

Users link their own Telegram account from the Chat page. The bot works in private chats. Messages from unlinked accounts and groups are ignored.

For user steps, see [Answer questions in Telegram](../use/chat-telegram.md). For API details, see the [chat API guide](../api/guides/administration-api.md#telegram-channels).
