# Agent metrics mockups (#608)

Design-phase mockups for per-agent CPU and memory history
([#608](https://github.com/vadimzharov/agenthive/issues/608)): a **Metrics**
tab on the agent page, fed from metrics-server, kept for 7 days. Screens 10–12
preview the follow-ups so they're designed together with the tab:
the usage column in the Agents table
([#836](https://github.com/vadimzharov/agenthive/issues/836)), k8s sandbox
pods ([#837](https://github.com/vadimzharov/agenthive/issues/837)) and
Prometheus as a source
([#835](https://github.com/vadimzharov/agenthive/issues/835)). The decisions
are in those issues. These are not the real app: agents, pods and every
sample are synthetic (generated in the page, deterministic).

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step, plain
  SVG charts as the spec asks). Serve the folder and open it, for example
  `python3 -m http.server 8768` and then <http://localhost:8768/mockup.html>.
  The **Screen** menu jumps to each state below; `?s=<screenshot name without
  .png>` does the same from a URL. The range buttons work, and hovering any
  chart moves a crosshair across all of them. Every screen ends with design
  notes.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screens | What they show |
|---|---|
| 01 | The Metrics tab of a persistent agent, last 24 hours: one block per component (agent pod, BuildKit in its own namespace), one row per container, CPU and memory side by side, with now, peak, limit and request |
| 02 | Hover: one crosshair across every chart, the tooltip on the chart under the pointer |
| 03 | Last 7 days: each point keeps the maximum of its time slot; the weekend the agent was stopped is a hatched, labelled gap |
| 04 | A finished task: Metrics stays available, three runs on one timeline, shaded and labelled; the clone Job sampled in only two of them |
| 05 | Just turned on: six minutes of data, the tab opens on 1 hour and says there's no history from before |
| 06 | metrics-server not installed: an explanation and the API's reason instead of an empty chart |
| 07 | metrics-server stopped answering: the stored history stays, with a banner |
| 08 | `metrics.enabled: false`: no Metrics tab at all |
| 09 | **Settings → Agent metrics**, admins only: a read-only status tile (collecting, unreachable, off) with last collection, last cleanup and volume use |
| 10 | Follow-up #836: a CPU sparkline and a memory bar per agent in the Agents table |
| 11 | Follow-up #837: sandbox pods as one summed component against the ResourceQuota (A) or one row per pod (B) |
| 12 | Follow-up #835: the same tab with Prometheus as the source and a 30-day range |

## Proposed in these mockups, beyond the spec

These are small and each is called out in the screen's notes; the maintainer
decides.

- **Per-container rows** rather than pod totals, so the limit line is always
  one container's limit (01).
- The **request** drawn as a faint dotted line next to the limit (01).
- **Amber at 90% of the limit**, on the peak (01).
- **Run bands** on a task's charts, and 7 days as a finished task's default
  range (04).
- 1 hour as the default range while less than an hour has been collected (05).

## Decided while reviewing these mockups

- 2026-12-10: the metrics status goes on **Settings**, as a read-only
  **Agent metrics** tile (screen 09). Its last collection, last cleanup and
  volume use need new fields on `GET /api/metrics/status`.
- 2026-12-10: no zoom to a single task run. A finished task gets the four
  fixed ranges and the run bands (screen 04); the metrics API keeps only
  `range=`.
