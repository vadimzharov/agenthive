# Network diagram mockups (#1282)

These mockups are for a diagram that shows who can connect to an agent and
where the agent can connect, on the **Network** page and on the agent's
**Network** tab ([#1282](https://github.com/vadimzharov/agenthive/issues/1282)).
They are not the real app: agents, presets, namespaces and addresses are
sample data.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step).
  Serve the folder, for example with `python3 -m http.server 8791`, and open
  <http://localhost:8791/mockup.html>.
  - The **Scenario** menu steps through screens 01–09; `?s=<name>` opens one,
    for example `?s=net-preview` (the screenshot name without its number).
  - **Cilium** and **Sign-in off** change the cluster the mockup pretends to
    run on.
  - Select any line in the diagram to see why it's allowed or blocked.
- `NN-*.png`: one screenshot per screen, at 1440 px wide (10: 390 px).

| Screen | What it shows |
|---|---|
| 01 | **Network** page, ingress and egress Open (the default) |
| 02 | The same page previewing Restricted before saving: changed lines are tagged "was allowed", and **Review and save** covers the whole page |
| 03 | A misconfiguration: Restricted ingress with no peers, so public hostnames will stop answering |
| 04 | Restricted, saved |
| 05 | An agent's **Network** tab with everything Open |
| 06 | An agent with **Internet only**; the private network line is selected and explained |
| 07 | An agent with no presets: only its internal connections |
| 08 | An agent with a few exact places open: host names (Cilium), an address range and one namespace |
| 09 | Editing the agent's presets, with the diagram previewing the selection |
| 10 | Screen 08 at phone width |

## Decisions (2026-12-25)

- **Blocked lines are gray.** Blocked is often what the admin wants. Orange is
  for likely mistakes only.
- **"Owner can add" stays, in purple**, on the **Network** page: off for a new
  agent, but an owner can open it with an Optional preset.
- **One save for the Network page:** ingress, egress and Attach modes are
  previewed together and saved with **Review and save**.

## Where the mockup simplifies

- It works out the line states in the page. In the real app the server does,
  from the same logic that applies the policies.
- **Review and save** saves right away. The real one shows the affected
  agents, the Default presets added and the warnings first.
- It reads namespace names from the ingress peers and ignores other kinds of
  peers.
- It doesn't show editing a preset's rules or an agent's build egress presets.

#1282 has the full design and the open points.
