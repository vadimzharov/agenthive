# Hive view layout mockups (#1042)

These mockups are for the Hive view's cluster layout when there are many agents
([#1042](https://github.com/vadimzharov/agenthive/issues/1042)). Today,
clusters overlap once the map is crowded, and hub names become unreadable.
The page compares today's placement with the four options in the issue. It is
not the real app: the agents, capabilities and phases are sample data,
generated in the page in the same way every time.

- `mockup.html`: plain HTML and JS, no build step. It uses the hex and
  cluster constants from `web/src/components/HiveMap.jsx` (`HEX_W`, `HEX_H`,
  `CLUSTER_W`, `CLUSTER_H`, the ring-1 and ring-2 axial positions). It
  includes a copy of today's `computeScatter` as the baseline. To open it,
  serve the folder, for example with `python3 -m http.server 8768`, and go to
  <http://localhost:8768/mockup.html>.
  - The buttons switch the option and the number of agents (8, 16, 24 or
    40). **D: names under clusters** adds the name labels to any option.
  - Drag or scroll to pan, Ctrl+scroll to zoom, and **Fit all** zooms out
    to show everything.
  - The stats line counts the overlapping cluster pairs: any hex of one
    cluster touching a hex of another.
  - URL parameters: `?v=today|a|b|c`, `&n=<agents>`, `&labels=1`, and
    `&fit=1` to start zoomed out.
- `NN-*.png`: the screenshots below, at 1440×900. Overlap counts depend on
  the map size, so they differ a little from the screenshots in the #1042
  comment.

| Screen | What it shows |
|---|---|
| 01 | Today, 24 agents: cluster scale floored at 46% (hub names about 6px), 18 overlapping pairs |
| 02 | Today, 40 agents: 66 overlapping pairs |
| 03 | A, grow and pan, 24 agents: no-overlap placement that keeps the empty ring-1 hexes; the map grows past the window |
| 04 | B, packed grid, 24 agents: a staggered grid by name, with each agent's children after it |
| 05 | C, compact clusters, 24 agents: A's placement without the empty placeholder hexes |
| 06 | C + D, 24 agents: compact clusters with the full name and status under each one |
| 07 | C + D, 40 agents, after **Fit all**: the whole map, smaller, still with no overlap |

## How the options are built

- **No-overlap placement (A, C).** This replaces the best-of-48 random
  sampling. Each cluster spirals out from the map centre, along a golden-angle
  spiral stretched to the map's aspect ratio. It takes the first spot where
  its circle clears every cluster already placed by a gap. A child agent
  starts its spiral at its parent.
- **Placement order (A, B, C).** Agents without a parent come first, sorted
  by name, each followed by its children. The same agents and map size give
  the same layout.
- **Scale (A, B, C).** Clusters scale to fit the map, between 60% and 100%.
  Below 60% the content grows past the window instead, and the map pans.
- **Labels (D).** The full name and status under each cluster are drawn at a
  constant 12px whatever the cluster scale, and never truncated.

## Decided

- 2026-12-16: the maintainer chose **C + D** (screens 06 and 07): no-overlap
  placement, compact clusters, a 60% minimum scale with the map growing past
  it, and name labels. B and A without C were not chosen. The decision and its
  acceptance criteria are in the
  [#1042 comment](https://github.com/vadimzharov/agenthive/issues/1042#issuecomment-7758874276).
