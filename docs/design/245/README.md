# New Instance dialog redesign: mockups (#245)

Design-phase mockups for [#245](https://github.com/vadimzharov/agenthive/issues/245):
the Create/Edit dialog as a step-by-step flow with a live Hive preview. They are
not the real app. The capability list in the mockup is hardcoded; the real dialog
would render it from the capability catalog (#191).

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve the
  folder and open it, for example `python3 -m http.server 8765` and then
  <http://localhost:8765/mockup.html>. The top bar switches Create/Edit, desktop/narrow
  width and owner/admin role. Query parameters jump to a specific state, see `boot()` at the
  end of the file.
- `NN-*.png`: screenshots of each step and state, referenced from the design comment on #245.

## Second round (maintainer feedback)

- **Name in the header.** The agent's name sits next to the dialog title and stays
  visible on every step; a name error shows right under it on whichever step you're
  on (`16-name-error.png`). In edit mode it's shown locked.
- **The LLM gateway is optional.** It defaults to *None: the agent's own provider*,
  with a note on how the agent signs in without one (`01-agent.png`); picking a saved
  endpoint shows its models (`15-llm-gateway.png`).
- **Toolbox image picker.** The toolbox's settings show the chosen image as a card
  (name, description, image) with **Change**, which opens a picker like the capability
  one (`17-`, `18-`, `19-toolbox-image*.png`). Descriptions come from the Harness
  toolbox image list (#191).
- **Custom catalog entries** in the pickers (PostgreSQL, Slack notify, …) arrive with
  user-defined capabilities, later in #192; #191 ships built-ins only.

## Third round (maintainer feedback, 2026-11-24)

The catalog design these mockups follow is approved: [`../capabilities.md`](../capabilities.md)
(#191). All screenshots were recaptured for this round.

- **Repositories get a step of their own** (step 2 of 6), so the Agent step only holds
  agent, mode, saved config, LLM gateway and Advanced (`01-agent.png`). The step
  works like today's dialog (`RepoPicker.jsx`):
  - **Add repository** opens a picker with the saved repositories, yours and shared
    (All / Mine / Shared), plus a field for an SSH URL (`21-repository-picker.png`);
  - each added repository shows where it came from (saved, shared, typed), its
    branch, and the folder it clones into; **Inside the agent** shows the resulting
    `/workspace` layout (`20-repositories.png`);
  - one repository goes straight into `/workspace` unless **Clone into a
    subdirectory** is ticked; two or more each get `/workspace/<name>`; two that
    would land in the same folder block Create (`22-repository-clash.png`);
  - in edit mode the step is read-only: the clone ran once, at creation.
- **Hints.** Every setting has a small **i** button next to its title. It opens a
  popover saying what the setting is and what changing it does, with an icon per
  effect: set at creation, restarts the agent, admin only, reachable from outside
  (`23-hint.png`). Esc or a click elsewhere closes it.
- **The centre hex** keeps its text inside the hexagon's straight-sided middle band:
  at most name, type (plus "task") and status; on narrow screens name and status
  only. The status dot is drawn, not a font glyph, so the status is centred.
- **Agent step layout:** "Start from a saved config" sits under the mode tiles, and
  the LLM gateway list has the same width.
- **Catalog entries match the approved design:** Docker build and the registry run in
  namespaces of their own (Docker build no longer raises the pod security level);
  custom examples the extension limits would refuse (VPN, GPU node, large resources,
  egress proxy) are gone.

| Screens | What they show |
|---|---|
| 01 | Agent step |
| 02–04, 12, 17–19 | Capabilities: added list, picker, View, toolbox removed, toolbox image |
| 05–07 | Skills: added list, picker, View |
| 08–09 | Credentials and the env-secret picker |
| 10–11 | Review, and edit mode |
| 13–14 | Narrow width |
| 15–16 | LLM gateway picked; a name error |
| 20–22 | Repositories: the step, the picker, a folder clash |
| 23 | A hint popover |
