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
