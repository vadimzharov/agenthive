# Chat and teams mockups (#103, #190)

Mockups for chatting with your agents, and for teams of agents that talk to
each other. The design is in [messaging.md](../messaging.md). They are not the
real app: agents, teams and messages are sample data.

**Replaced:** by [`docs/design/1365/`](../1365/README.md) for the Chat page and
Telegram (2026-12-30), and by [`docs/design/1336/`](../1336/README.md) for teams
(2026-12-31). Kept for history.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder, for example with `python3 -m http.server 8793`, and open
  <http://localhost:8793/mockup.html>.
  - The **Screen** menu steps through the screens; `?s=<name>` opens one, for
    example `?s=chat-agents`.
  - You can switch conversations, send a message, continue the paused
    conversation and move an agent between teams.
- `NN-*.png`: one screenshot per screen, at 1440 px wide (15 and 16: 390 px).

| Screen | What it shows |
|---|---|
| 01 | **Chat**: an agent asks you something and waits. The conversation it had with another agent is one line, with a link |
| 02 | An agent at work, with the time and the live log. You can already write the next message |
| 03 | A conversation between two agents, which you can pause, stop or join |
| 04 | The same kind of conversation, paused after 20 messages without you |
| 05 | A message to a stopped agent is rejected, not kept |
| 06 | Starting a conversation. Stopped agents and agents without Chat can't be chosen |
| 07 | **Teams**: members, roles, and what the others know about each one |
| 08 | Editing a team: an agent without Chat, an agent that's in another team, and the warning about combined rights |
| 09 | Moving an agent to another team, and what happens to its conversations and files |
| 10 | The **Chat** tab on an agent's page |
| 11 | The Agents table marks an agent that waits for your answer |
| 12 | **Settings → Chat**, for admins: the service, Telegram and the limits |
| 13 | Connecting your own Telegram account with a code |
| 14 | The question from screen 01 in Telegram, and starting a conversation there |
| 15 | The list on a phone |
| 16 | A conversation on a phone |

## Where the mockup simplifies

- Sending shows the message as delivered. No answer follows.
- **Show output**, **Pause**, **Stop**, **Start agent** and saving settings do
  nothing.
- The sidebar leaves out some pages.
- Changes in the team editor aren't kept.
