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
| 01–02 | **Back up** dialog: the volumes with their usage, the downtime warning with the size and example speeds, the passphrase typed twice or generated, **Stop agent and download** |
| 03 | Agent page while the file downloads: the **Backing up** phase, disabled pod tabs, progress on the **Status** tab, **Cancel backup** |
| 04–06 | Roll back: choose the file and passphrase, a preview (what happens to each volume, **Also restore the agent's settings** with the differences, a credential to replace), then upload progress with the **Restoring** phase |
| 07–08 | **New instance → From backup file**: the file and passphrase, then a simplified preview with the name precheck, credentials to replace and capabilities left out, **Create from backup** |
| 09 | **Start** on a **Not deployed** agent: empty volumes, or fill them from a backup file |
| 10 | Errors: the proxy refusing a large upload, wrong passphrase, damaged file, refused entry, and other messages |

## Decisions to agree

1. **New instance from backup: simplified dialog, not the full create dialog.**
   The design note (`agent-backup.md`) says "the create dialog with the
   settings filled in". This mockup shows a **simplified** two-step flow
   (upload + preview, then confirm) without an **Edit settings…** button.
   The API (`POST /api/instances/restore`) creates the agent directly from
   the file — it doesn't go through the normal create endpoint. The
   preview only lets the user choose a name and credential replacements.
   **Recommendation:** keep the simplified flow. The user can always
   delete and recreate, or edit the agent after creation.
   **Open question:** should there be an **Edit settings…** button that
   opens the full create dialog filled from the backup (like templates
   do), letting the user change resources, capabilities, etc. before the
   upload? That would require a two-phase API: preview first, then a
   separate create with the edited settings and the file.

2. **Generated passphrase: confirmation checkbox.**
   When the user clicks **Generate**, a checkbox **I've saved this
   passphrase somewhere safe** must be ticked before the button enables.
   Typed passphrases don't need the tick (they're typed twice).
   **Recommendation:** as drawn. This matches the control-plane backup
   (#985 screen 03).

3. **Also restore the agent's settings: default on for rollback, off for Not deployed.**
   On a rollback (screen 05), **Also restore the agent's settings** is on
   by default — the user is restoring to a known point. On a **Not
   deployed** agent (screen 09), it's off — the control-plane backup's
   record is newer than most agent backups.
   **Recommendation:** as drawn.

4. **Credential replacement: Leave out option.**
   Each credential that can't be attached offers a dropdown with
   replacements and a **Leave out** option (screen 08). The restore
   button stays disabled until every credential has a choice.
   **Recommendation:** as drawn.

5. **Backup download: browser download manager, not fetch.**
   The backup uses a one-time link that the browser's download manager
   handles. The page can be left or closed. This is different from the
   restore upload, which requires the tab to stay open.
   **Recommendation:** as drawn. The design note says so, and it avoids
   holding a large file in memory.

6. **Entry check errors: shown at preview time.**
   A crafted file entry (e.g., one that escapes its volume with `..`)
   is refused at the preview step, before any data is uploaded
   (screen 10). The error says the entry name and that the file may be
   crafted or corrupted.
   **Recommendation:** as drawn. The API already checks entries before
   unpacking (PR #1107).
