# Answer questions in Telegram

When your administrator has configured Telegram, you can link your Telegram account to AgentHive. Questions from your agents then arrive in a private chat with the bot. Your answer returns only to the agent that asked.

## Link your account

1. Open **Chat** and choose **Connect Telegram**.
2. Open the link shown on the page. The code is valid for 10 minutes and can be used once.
3. Start a private chat with the bot. Your open questions appear after the account is linked.

A Telegram account can link to one AgentHive user. Linking again replaces the previous connection. The bot tells a different previous account that it was unlinked.

## Answer a question

Reply to a question message to answer that question. If you send a message without using Telegram's Reply, it answers your only open question. If several questions are open, the bot asks you to choose one. The first answer counts; later answers are reported as already answered.

Telegram questions longer than its message limit include a text file with the full question. Telegram accepts text answers. Photos, voice messages, and files are not accepted yet.

## Unlink

Use **Disconnect** on the Chat page, or send `/stop` to the bot. You can link again at any time.

## Find your agents

Send `/agents` to see your agents with Chat, their current state, and whether a message is waiting. The list includes only agents you own. If you have none, add the Chat capability with **Edit** on the agent.

## Start a conversation

Send `/to <agent name> <message>` to start a conversation. For example, `/to Build helper Review the deployment notes.` Agent names with spaces can be written in quotes, as in `/to "Build helper" Review the deployment notes.` The bot also matches the longest agent name at the start of an unquoted name.

A conversation uses a separate session. It does not know what is open in the agent's terminal. Reply to the bot's confirmation or a conversation reply to send the next message in that conversation. You can also use `/to` to start another conversation.

Messages wait while an agent is busy or starting. Chat does not start a stopped agent; start it in AgentHive first. Telegram replies to notes and closed terminal questions cannot reopen them; use `/to` with that agent's name to start a conversation instead.
