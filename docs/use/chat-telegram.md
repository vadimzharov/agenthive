# Use Chat in Telegram

When your administrator has configured a Telegram bot, you can link your
Telegram account to AgentHive. Questions from your agents then arrive in a
private chat with the bot, and you can write to your agents there. An answer
returns only to the agent that asked.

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
**Create a new code**. If there's no **Connect Telegram** button,
no bot is set up yet. Admins see **Set up Telegram** instead.

Anyone with access to your Telegram account can then answer your agents and
write to them.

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

## Start a conversation

Send `/to`, the name of an agent and your message:

```
/to builder Review the deployment notes.
```

The bot confirms it, and sends the agent's reply when it's done. You can write
to your own agents that have Chat. `/agents` lists them and says which are busy
or stopped. If a name could also be the start of a longer one, put it in quotes:
`/to "my agent" beta test results`.

A conversation has its own session. The agent doesn't know there what happens
in its open terminal.

If the agent is busy or starting, your message waits. If it's stopped, nothing
is sent: start it in AgentHive first.

## Continue a conversation

Use Telegram's **Reply** on any message of the conversation. The agent's
replies come to where you wrote last: to Telegram, or to the Chat page.

You can't continue from a note, or from a question that was already answered,
if it came from the agent's terminal or a task. The bot tells you how to start
a conversation instead.

## Unlink

Use **Disconnect** on the Chat page, or send `/stop` to the bot. You can link
again at any time.
