# Webhooks mockups (#678)

Design-phase mockups for webhooks
([#678](https://github.com/vadimzharov/agenthive/issues/678), UI in
[#968](https://github.com/vadimzharov/agenthive/issues/968)). The decisions
they illustrate are in the design note, `../webhooks.md`. These are not the
real app: users, repositories, agents and the secret are synthetic.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step).
  Serve the folder and open it, for example
  `python3 -m http.server 8778` and then <http://localhost:8778/mockup.html>.
  The **Screen** menu, **Previous**/**Next** or the arrow keys step through
  the states below; `?s=<screenshot name without .png>` opens one from a URL.
  Every screen ends with design notes.
- **Try it** in the editor is live: it evaluates the filters, variables and
  prompt in the browser. Nothing else is functional.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screen | What it shows |
|---|---|
| 01 | The new **Webhooks** page: what each webhook runs, its last request, **Needs secret** |
| 02 | The first visit: choose what should start your agents |
| 03 | **New webhook**: GitHub, GitLab, Alertmanager or anything else. The choice only fills in the form |
| 04 | The editor for GitHub: sender, repository, filters, prompt and variables, target, limits, and **Try it** with a matching request |
| 05 | A stranger's issue, ignored by the author filter |
| 06 | A value that isn't in a variable's list: rejected |
| 07 | The author filter removed: a warning, saving still allowed |
| 08 | Trying to pass an issue title into the prompt: refused |
| 09 | Alertmanager, running tasks on a persistent agent |
| 10 | Any other system, from an example or pasted request |
| 11 | After creating: URL, the secret shown once, the steps on GitHub |
| 12 | A webhook's page: requests with result, variables, reason and what to do |
| 13 | Its **Ignored** tab: which filter didn't match, and what the request had |
| 14 | Rotating the secret |
| 15 | Saving refused: the webhook wouldn't have the rights its target needs |
| 16 | Agents started by a webhook, on the Agents page |
| 17 | The Webhooks page for an admin: everyone's webhooks, disable and delete only |
| 18 | `auth.mode: none`: webhooks unavailable, with the reason |
| 19 | GitLab, which creates the secret itself: create first, paste the secret afterwards |

## Decided on the mockups (2026-12-13)

- **The editor is one page** with **Try it** beside the form, not a
  step-by-step dialog (04).
- **The repository is part of the webhook**, not of its target. Unrelated
  repositories get a webhook each (04).
- **A missing author filter is a warning**, not an error (07).

## To check during delivery

- The steps shown for GitHub, GitLab and Alertmanager (11, 19) come from
  their documentation and haven't been followed yet. #968 follows each one
  for real before the guide is published.
