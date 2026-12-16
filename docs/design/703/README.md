# Agent backup and restore mockups (#1078)

Design-phase mockups for backing up and restoring one agent
([#703](https://github.com/vadimzharov/agenthive/issues/703), design note
[`../agent-backup.md`](../agent-backup.md)). The UI work is
[#1078](https://github.com/vadimzharov/agenthive/issues/1078); the backend it
calls is [#1076](https://github.com/vadimzharov/agenthive/issues/1076) (backup)
and [#1077](https://github.com/vadimzharov/agenthive/issues/1077) (restore). The
**Not deployed** phase comes from the control-plane restore
([#996](https://github.com/vadimzharov/agenthive/issues/996)).

These are not the real app: agents, sizes, file names and credentials are
hardcoded, and the user is `alice`, an owner who isn't an admin.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder and open it, for example `python3 -m http.server 8767` and then
  <http://localhost:8767/mockup.html>. The **Screen** menu jumps to each state
  below, and `?s=<screenshot name without .png>` does the same from a URL.
  Every screen ends with design notes.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screens | What they show |
|---|---|
| 01 | Agents table: **Back up…** and **Restore from backup…** in the row's ⋯ menu, for persistent agents |
| 02–03 | **Back up** dialog: the volumes with their usage, the downtime warning with the size and example speeds, the passphrase typed twice or generated, **Stop agent and download** |
| 04 | Agent page while the file downloads: the **Backing up** phase, disabled pod tabs, progress on the **Status** tab, **Cancel backup**, and a new ⋯ menu in the header |
| 05 | Back up refused while a task runs, with the reason and what to do |
| 06–08 | Roll back: choose the file and passphrase, a preview (what happens to each volume, **Also restore the agent's settings** with the differences, a credential to replace), then upload progress with the **Restoring** phase |
| 09 | Restore errors: the proxy refusing a large upload, and the other messages |
| 10–11 | **New instance → From backup file**: the file and passphrase, then a preview with the name precheck, credentials to replace and capabilities left out, **Edit settings…** and **Create from backup** |
| 12 | **Start** on a **Not deployed** agent: empty volumes, or fill them from a backup file |

## Questions for review

1. **Agent page menu.** The agent page has no menu today. The mockup adds a ⋯
   menu to its header with **Back up…** and **Restore from backup…** (screens
   04 and 06). Should it also take **Run task…** and **Save config**, so the
   agent page and the row menu offer the same actions?
2. **Generated passphrase.** Words and digits, with a required "I've saved this
   passphrase" tick (screen 03). Or random characters, or no tick?
3. **Settings on a rollback.** **Also restore the agent's settings** is on by
   default (screen 07), as in the design note. For a **Not deployed** agent
   it's off (screen 12). Agreed?
4. **New instance entry.** A third button, **From backup file**, in the header
   switch next to **Blank** and **From template** (screen 10). Or a separate
   **Restore from backup** button on the Agents page?
