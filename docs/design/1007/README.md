# Egress proxy mockups (#1007, #1429)

Mockups for showing and setting the egress proxy in the UI
([#1429](https://github.com/vadimzharov/agenthive/issues/1429)). The design is
in [egress-proxy.md](../egress-proxy.md). They build on the network diagram of
[`docs/design/1282/`](../1282/README.md). They are not the real app: agents,
presets, hosts and addresses are sample data.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder, for example with `python3 -m http.server 8807`, and open
  <http://localhost:8807/mockup.html>. The **Screen** menu steps through the
  screens; `?s=<name>` opens one, for example `?s=agent-around`. The mode
  buttons, checkboxes, diagram lines and **Agent / Sandbox / Build** work.
- `NN-*.png`: one screenshot per screen, at 1440 px wide (17: 390 px).

| Screen | What it shows |
|---|---|
| 01 | **Network** page. The proxy has its own card; it's installed and off |
| 02 | The proxy isn't installed (a Helm value) |
| 03 | Previewing **Required**: the internet line now goes through the proxy |
| 04 | **Review and save**: which agents change, when, and which could lose their model |
| 05 | **Required**, saved. Three agents still need a restart |
| 06 | The proxy isn't running |
| 07 | **New instance**, Network step: proxy on by default, a skipped name, direct connections |
| 08 | The agent's model is inside the cluster, so it couldn't reach it |
| 09 | **Required**: the checkbox and two presets are locked. Builds and child agents |
| 10 | A preset carries the names that skip the proxy |
| 11 | An agent's **Network** tab: everything through the proxy |
| 12 | The same with **Internet only**, which goes around the proxy |
| 13 | Turning the proxy on from the tab, with the restart it needs |
| 14 | The admin chose **Required**, and this agent waits for its restart |
| 15 | Sketch for v0.11.2 (#1428): **Only listed hosts** and the connection log |
| 16 | Sketch for v0.11.2 (#1428): the admin's host settings |
| 17 | Screen 12 on a phone |

## Answers to the questions in #1429

- **Own card on the Network page.** The proxy works with egress Open and
  Restricted, so it isn't part of the **Agent egress** card.
- **An agent with the proxy and a direct preset gets two internet lines:** one
  through the proxy, and an orange one around it. Presets for private places
  stay normal lines, because the proxy can't reach those.
- **Turning the proxy on or off offers the restart:** **Save and restart**, or
  **Save, restart later**. Until the restart the agent keeps its current
  access. Changing only presets still applies at once.

## Where the mockup simplifies

- The edit dialog and the template editor use the same **Network** step as 07
  to 09, so they have no screens of their own.
- The real dialog has a fixed height and scrolls. Here it's taller, so a
  screenshot shows the whole step.
- It works out the lines in the page. In the real app the server does, from
  the rules it applies.
