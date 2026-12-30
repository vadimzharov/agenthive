# Answer questions in Telegram

When your administrator has configured a Telegram bot, you can link your
Telegram account to AgentHive. Questions from your agents then arrive in a
private chat with the bot. Your answer returns only to the agent that asked.

For the full Chat walkthrough — setup, testing, and troubleshooting — see
[Chat](chat.md).

## Link your account

1. Open **Chat** and choose **Connect Telegram**.
2. Open the link shown on the page. The code is valid for 10 minutes and can
   be used once.
3. Start a private chat with the bot. Your open questions appear after the
   account is linked.

A Telegram account can link to one AgentHive user. Linking again replaces the
previous connection. The bot tells the previous account that it was unlinked.

## Answer a question

Reply to a question message to answer that question. If you send a message
without using Telegram's Reply, it answers your only open question. If several
questions are open, the bot asks you to choose one. The first answer counts;
later answers are reported as already answered.

Telegram questions longer than its message limit include a text file with the
full question. Telegram accepts text answers. Photos, voice messages, and files
are not accepted yet.

## Unlink

Use **Disconnect** on the Chat page, or send `/stop` to the bot. You can link
again at any time.
