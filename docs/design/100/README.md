# Egress presets mockups (#100)

Design-phase mockups for egress presets
([#100](https://github.com/vadimzharov/agenthive/issues/100)). The decisions
they illustrate (A1–A4, D1–D9) are in the design note,
[`../egress-presets.md`](../egress-presets.md). These are not the real app:
agents, presets, namespaces and addresses are synthetic (`192.0.2.0/24` is a
documentation range).

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step).
  Serve the folder and open it, for example
  `python3 -m http.server 8771` and then <http://localhost:8771/mockup.html>.
  The **Screen** menu (or the arrow keys) steps through the states below;
  `?s=<screenshot name without .png>` opens one from a URL. Every screen
  ends with design notes.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screen | What it shows | Decisions |
|---|---|---|
| 01 | The new admin-only **Network** page after an upgrade: Ingress (moved from Settings), Agent egress **Open**, the presets list | D2, D9 |
| 02 | Switching Agent egress to **Restricted**: what every agent gets, Default presets added to existing agents, the default build egress, agents likely to lose access | D2, D3, D8 |
| 03 | The Network page under Restricted, Cilium detected: Attach modes, readable rule summaries, where each preset is used | D3, D4 |
| 04 | The preset editor: YAML rules with example buttons, the summary, checks with a warning (a private IP range on Cilium) | D4 |
| 05 | A preset with host names, Cilium detected: the **Cilium only** block | D5 |
| 06 | The same preset on a cluster without Cilium: the block disabled with the explanation, saving refused | D5 |
| 07 | Saving a preset: the live-apply confirmation with a diff and the affected agents | D7 |
| 08 | Making a preset Required: who gets it | D3, D6, D7 |
| 09 | After saving: one agent failed, retried later | D7 |
| 10 | Cilium no longer detected: a host-name preset marked **Invalid** | D5 |
| 11 | Deleting a preset that is still in use is refused | D6 |
| 12 | The create dialog's new **Network** step (after Capabilities): agent egress presets, **Build egress** (with Docker build), **Egress presets children may use** (with AgentHive access), and the internal connections that are always allowed | D3, D8, A2 |
| 13 | The edit dialog's Review step with a **Network** row, when only network settings changed: applies immediately, no restart | D7 |
| 14 | The agent page's new **Network** tab next to Metrics: rules per namespace (agent, sandbox, build), each with its source | A2, D8 |
| 15 | Harness › Capabilities › Docker build › Fleet settings: the default build egress and whether owners may change it | D8 |
| 16 | The Settings page's pointer to the new Network page | D9 |

## Decided on the mockups (2026-12-11)

- **The create and edit dialogs get a dedicated Network step**, after
  Capabilities, holding agent egress, build egress and the children list
  (12, 13). It isn't shown while Agent egress is Open.
- **The agent page gets its own Network tab**, next to Metrics (14).

- **Switching to Restricted lists agents likely to lose access** they use
  today, as a best-effort hint (02).
- **No Retry button after a partial failure** (09): failed agents are
  retried at the next AgentHive start and the next save.

## Still to settle during delivery

- **Existing connections:** whether Cilium cuts connections that are
  already open when a preset is tightened decides if the dialogs keep
  "Existing connections may continue until they close" (02, 07). Tracked
  in [this #100 comment](https://github.com/vadimzharov/agenthive/issues/100#issuecomment-7630721382).
