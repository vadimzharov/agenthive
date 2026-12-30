# Start conversations mockups (#1365)

Mockups for the **Chat** page once you can start a conversation with an agent.
The design is in [messaging.md](../messaging.md). They replace the screens of
[`docs/design/103/`](../103/README.md) for everything except teams. They are not
the real app: agents and messages are sample data.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder, for example with `python3 -m http.server 8793`, and open
  <http://localhost:8793/mockup.html>. The **Screen** menu steps through the
  screens; `?s=<name>` opens one, for example `?s=new`.
- `NN-*.png`: one screenshot per screen, at 1440 px wide (14 to 16: 390 px).

| Screen | What it shows |
|---|---|
| 01 | One list, with **Waiting for you** on top. A question from an open terminal has the terminal icon. Your answer goes to the session that asked |
| 02 | The same kind of entry after the answer. There's no text field anymore, and the page says why |
| 03 | **New conversation**, with the notice that it's a separate session. Stopped agents and agents without Chat can't be chosen |
| 04 | An agent at work, with the time and the live log. You can already write the next message |
| 05 | The agent asks something inside a conversation |
| 06 | The agent is busy: the message waits, and you can cancel it |
| 07 | The agent is stopped: the message is rejected, not kept for later |
| 08 | A run failed, here because the conversation no longer fits the model's context |
| 09 | A note from a terminal can't be replied to |
| 10 | The empty page when none of your agents has Chat |
| 11 | The **Chat** tab on an agent's page |
| 12 | **Settings → Chat**, with the limits |
| 13 | Telegram: `/agents`, `/to`, going on with **Reply**, and what the bot says when nothing can be sent |
| 14 | The list on a phone |
| 15 | A conversation on a phone |
| 16 | **New conversation** on a phone |

## Where the mockup simplifies

- Sending shows the message as sent. No answer follows.
- **Show output**, **Stop**, **Start agent**, **Cancel message**, **Dismiss**
  and saving settings do nothing.
- The sidebar leaves out some pages.
