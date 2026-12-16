# Back up and restore AgentHive mockups (#996)

Design-phase mockups for the UI of the control-plane backup and restore
([#985](https://github.com/vadimzharov/agenthive/issues/985), design note
[`../backup-restore.md`](../backup-restore.md)). The UI work is
[#996](https://github.com/vadimzharov/agenthive/issues/996); the API it calls is
[#995](https://github.com/vadimzharov/agenthive/issues/995), on top of the
archive ([#993](https://github.com/vadimzharov/agenthive/issues/993)) and the
restore engine ([#994](https://github.com/vadimzharov/agenthive/issues/994)).
The readiness comments on those issues (2026-12-16) are included: webhooks,
**Needs a value**, and the certificate gap.

These are not the real app: agents, users, counts, file names and messages
are hardcoded. The admin is `vadim`; `alice` and `bob` are users.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder and open it, for example `python3 -m http.server 8768` and then
  <http://localhost:8768/mockup.html>. The **Screen** menu jumps to each state
  below, and `?s=<screenshot name without .png>` does the same from a URL.
  Every screen ends with design notes.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screens | What they show |
|---|---|
| 01 | Settings: the **Backup and restore** tile on a working install. **Restore** is unavailable, with what was found and a link to the recovery guide |
| 02–03 | **Back up AgentHive**: **Include secret values** and **Include saved configs** with what they mean, the warning about other users' credential values, the passphrase (generated, with the tick decided in #1078). 03: secret values turned off by `backup.ui.secretValues: false`; the notes give the `auth.mode: none` text |
| 04 | After the download: what's in the file, and the manifest's warnings (unknown objects, broken references) |
| 05 | A new, empty install: **Restore** is available |
| 06–08 | Restore: upload and passphrase; the preview (what happens to each agent, unknown agents, a missing storage class, **Leave out API keys**, other differences, definitions that decide which images run); confirm, with signing in again with a password from the backup and the passphrase entered again |
| 09 | While a restore runs: a banner on every page for every user, and changing buttons disabled |
| 10 | The report, with what needs attention and the measured certificate gap |
| 11 | An incomplete restore: a red banner for everyone, the failed objects with reasons, **Finish the restore** |
| 12 | Agents table: **Not deployed** with a filter, a runtime class that blocks **Start**, **Settings may be out of date**, **On hold** |
| 13 | **Start** on a **Not deployed** task agent says that the task runs again |
| 14 | Credentials that **Need a value**, and the edit that's refused until the value is entered |

## Decided

Answers from the maintainer on 2026-12-16:

1. **The tile goes at the top of Settings**, as drawn.
2. **No passphrase on confirm** (screen 08). It's checked on upload, and the
   page sends the same one with the confirm request, as for agent restores
   (#1078). `docs/design/backup-restore.md` step 3 says so now.
3. **A Not deployed checkbox** (screen 12), next to the Agents page's
   existing **Show finished tasks** and **Running** checkboxes, with the
   count. No phase chips.
4. **Users see the step** during a restore (screen 09), as drawn: the banner
   shows the step and the count to everyone.

No open questions remain.
