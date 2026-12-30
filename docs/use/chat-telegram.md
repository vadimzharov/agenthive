# Answer questions in Telegram

When your administrator has configured a Telegram bot, you can link your
Telegram account to AgentHive. Questions from your agents then arrive in a
private chat with the bot. Your answer returns only to the agent that asked.

For the full Chat walkthrough — setup, testing, and troubleshooting — see
[Chat](chat.md).

## Link your account

1. In AgentHive, open **Chat** and click **Connect Telegram**.
2. Click **Create code**.
3. Click **Open Telegram** and press **Start** in the chat with the bot. That
   sends the code for you. If Telegram is on another device, find the bot there
   by the name in the dialog and send it the code as a message.
4. The bot answers "Linked to AgentHive user …", and the dialog shows
   **Connected as** with your Telegram name. The bot then sends you your open
   questions.

The code is valid for 10 minutes and can be used once. If it expired, click
**Create a new code**. If there's no **Connect Telegram** button, your
administrator hasn't added a bot yet.

Anyone with access to your Telegram account can then answer your agents.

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
