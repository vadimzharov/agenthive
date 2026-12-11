# Agent Templates mockups (#105)

Design-phase mockups for the Agent Templates epic
([#105](https://github.com/vadimzharov/agenthive/issues/105)): the **Templates**
page and template editor, creating an agent from a template, **Save as
template**, and the template limit for `agenthive-access` orchestrators. The
UI work is [#871](https://github.com/vadimzharov/agenthive/issues/871); the API
it calls is [#869](https://github.com/vadimzharov/agenthive/issues/869) and
[#870](https://github.com/vadimzharov/agenthive/issues/870); the orchestrator
setting is [#464](https://github.com/vadimzharov/agenthive/issues/464). The
decisions are in #105's "Decided design" section and in those issues.

These are not the real app: templates, agents, users, repositories and
credentials are hardcoded, and `example-org` repositories stand in for real
ones. Dialogs are drawn at full height; the real dialog scrolls.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder and open it, for example `python3 -m http.server 8766` and then
  <http://localhost:8766/mockup.html>. The **Screen** menu jumps to each state
  below, and `?s=<screenshot name without .png>` does the same from a URL.
  **View as** switches between an admin (vadim) and a user (alice); each screen
  starts as the role in its screenshot. Every screen ends with design notes.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screens | What they show |
|---|---|
| 01–02 | **Templates** page as an admin (every user's templates, Owner column and filter) and as a user (own plus shared; shared ones offer only **Use** and **Duplicate**). **Open fields** are the parameters; **Used by** counts orchestrators (#464) |
| 03 | First visit, no templates |
| 04–06 | Template editor: the New instance dialog with **Description**, **Access** (only admins share) and a new **Parameters** step. Each of Task instructions, Repositories and Tags is Fixed, Open (optional) or Open (required); open repositories are "one of these" or "any SSH URL". 06: saving a shared template that references a personal credential is refused |
| 07–08 | **New instance → From template**: pick a template, then fill in only the name and the open fields, with what the template fixes shown read-only |
| 09 | The precheck catches a name collision and keeps the dialog open |
| 10 | A shared template needs a right the user doesn't have (BuildKit): listed with a lock, the reason on pick, Create disabled |
| 11 | **Customise…**: the full form prefilled from the template, a normal create; **Save as template…** in the dialog footer |
| 12 | **Save as template** dialog: name, description, access, what isn't saved |
| 13 | Agents page: **Save as template…** in the row menu, and the "from template" label on agents created from one |
| 14 | Deleting a template that an orchestrator may create agents from is blocked |
| 15 | Deleting a credential that a template uses is blocked |
| 16 | #464: **AgentHive access** gets "Children can be created: with any setup / only from these templates" |

Decided while reviewing these mockups (2026-12-11):

- **Entry point:** a **Blank | From template** switch in the New instance
  header (screen 07), not a separate **New from template** button on the
  Agents page.
- **Shared templates a user can't use** stay listed, with a lock and the
  reason when picked (screens 02, 10); they aren't hidden.
- **A customised agent** (screen 11) doesn't record the template; only agents
  created through **From template** show "from template &lt;name&gt;".
