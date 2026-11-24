# Capability catalog: diagrams and Harness mockups (#191)

Design-phase mockups for the Harness side of the capability catalog
([#191](https://github.com/vadimzharov/agenthive/issues/191)). The design is in
[`../capabilities.md`](../capabilities.md). These are not the real app: the catalog
entries, agents and images are hardcoded.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve the
  folder and open it, for example `python3 -m http.server 8766` and then
  <http://localhost:8766/mockup.html>. The **Screen** menu jumps to each state below;
  `?s=<screenshot name without .png>` does the same from a URL.
- `NN-*.png`: one screenshot per state, at 1440 px wide (the last one at 390 px).

| Screens | What they show |
|---|---|
| 01–03 | The catalog list: core and extensions together, grouped by category, with search, tier and source filters and a **Needs attention** filter |
| 04–05 | A core capability (Browser): facts, the owner's settings form generated from the schema, fleet settings |
| 06–07 | An edited built-in extension (code-server): **Newer built-in available**, the diff, **Reset to built-in** |
| 08–12 | A custom extension (PostgreSQL): definition form and YAML, dry run, skill, agents using it, delete blocked while in use |
| 13 | A definition changed with `kubectl` that fails validation (needs NET_ADMIN) |
| 14–15 | **New capability**: starting points, and a dry run that refuses a DaemonSet and a LoadBalancer Service |
| 16 | Default quota and LimitRange for capability namespaces |
| 17 | Toolbox images with a description owners see when they pick one |
| 18 | The catalog list at phone width |

**User-defined capabilities come later, in #192.** Screens 08–15 use custom
capabilities to exercise the whole format, but #191 ships the catalog with the
built-in capabilities only. In #191 the definition editor (08–09) serves the
built-in extensions: registry, code-server, k8s-awareness and k8s-sandbox.

## Architecture diagrams

`architecture.html` draws the design in [`../capabilities.md`](../capabilities.md) as
four figures, also saved as PNGs below. Open it the same way as the mockup
(`python3 -m http.server 8766`, then <http://localhost:8766/architecture.html>).
If you change the HTML, recapture the PNGs so the two stay in sync.

| File | What it shows |
|---|---|
| `arch-1-catalog.png` | Where capabilities come from (seeded and edited `AgentCapability` objects, core `Describe()`, fleet settings), who reads the catalog, and how an owner's `capabilities` map reaches the controller |
| `arch-2-render.png` | What the controller does on Create, Edit and Update: each extension's namespace and chart release, then the agent's own release through the post-renderer |
| `arch-3-pod.png` | The agent pod before and after the post-renderer, for an opencode agent with the browser, code-server and a Postgres extension |
| `arch-4-namespaces.png` | One agent's namespaces at runtime and the traffic between them, including buildkitd pushing to the registry (`from: buildkit`) |

![Where capabilities come from](arch-1-catalog.png)
![Render pipeline](arch-2-render.png)
![The pod before and after the post-renderer](arch-3-pod.png)
![One agent's namespaces](arch-4-namespaces.png)
