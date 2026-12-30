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
