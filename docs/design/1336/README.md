# Agent teams mockups (#1336)

Mockups for the first version of teams: one person and their own agents, which
can ask each other. The design is in [messaging.md](../messaging.md). They
replace the team screens (03, 04 and 07 to 09) of
[`docs/design/103/`](../103/README.md) and build on the **Chat** page of
[`docs/design/1365/`](../1365/README.md). They are not the real app: agents,
teams and messages are sample data.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder, for example with `python3 -m http.server 8793`, and open
  <http://localhost:8793/mockup.html>. The **Screen** menu steps through the
  screens; `?s=<name>` opens one, for example `?s=pair`.
- `NN-*.png`: one screenshot per screen, at 1440 px wide (12 and 13: 390 px).

| Screen | What it shows |
|---|---|
| 01 | **Teams**, a page of its own in the sidebar. An agent from before v0.11.0 needs an **Update** before it can talk to its team |
| 02 | The page without teams |
| 03 | Editing a team: roles, an agent without Chat, an agent that's in another team, and the warning about combined rights |
| 04 | Deleting a team. Its agents stay |
| 05 | Your conversation with an agent that asked a teammate and waits |
| 06 | The conversation between the two agents. You can read, pause and stop it, but not write in it (#1411) |
| 07 | The agent asked from its open terminal, and got the answer there |
| 08 | The teammate asks something back. An agent that asked from its terminal answers in a separate session |
| 09 | The teammate needs a decision from you first. This is the one case with a text field: you answer its question |
| 10 | Paused after 20 messages, counted over all conversations of the two agents. It's under **Waiting for you** and counts in the sidebar |
| 11 | A closed conversation: one of the agents left the team |
| 12 | The list on a phone |
| 13 | **Teams** on a phone |

**Teams** needs the chat service, like **Chat**. When it's off
(`chat.enabled: false`), neither page is in the sidebar.

## Where the mockup simplifies

- **Pause**, **Stop**, **Show output**, **Update**, **Add** and **Remove** do
  nothing, and changes in the dialogs aren't kept. **Continue** works.
- **New team** opens the dialog for an existing team.
- The sidebar leaves out some pages.
