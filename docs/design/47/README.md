# Images page mockups (#47)

Design-phase mockups for the Images epic
([#47](https://github.com/vadimzharov/agenthive/issues/47)): building custom
images, mostly a toolbox with extra tools, in the cluster and pushing them to
the admin's own registry
([#842](https://github.com/vadimzharov/agenthive/issues/842)); the admin-only
**Images** page ([#843](https://github.com/vadimzharov/agenthive/issues/843));
and an optional pull credential on every image setting
([#841](https://github.com/vadimzharov/agenthive/issues/841)). The decisions
are in those issues. These are not the real app: recipes, builds, credentials
and images are hardcoded, and `registry.example.com` stands for the admin's
registry.

- `mockup.html`: a clickable prototype (plain HTML + JS, no build step). Serve
  the folder and open it, for example `python3 -m http.server 8766` and then
  <http://localhost:8766/mockup.html>. The **Screen** menu jumps to each state
  below; `?s=<screenshot name without .png>` does the same from a URL. Every
  screen ends with design notes.
- `NN-*.png`: one screenshot per state, at 1440 px wide.

| Screens | What they show |
|---|---|
| 01 | First visit: the two built-in recipes, and a callout to set the build target before the first build |
| 02 | **Build target** tab: registry and project, push credential (an existing registry credential), **Check access**, where builds run |
| 03–04 | Recipes list, and **New recipe**: start from "Extend the default toolbox", "Full agent-tools Dockerfile", a copy, or empty |
| 05 | Recipe editor: the Dockerfile, the recipe's repository, and the **Base toolbox** choice behind `FROM ${TOOLBOX_IMAGE}` (built-in toolbox by default, a toolbox catalog entry, or another image) |
| 06–07 | Build dialog (tag, target reference, architecture), then the running build with live logs and **Cancel build** |
| 08–09 | Build succeeded: the image reference by tag and by digest with **Copy**, and **Add to toolbox catalog** with a pull credential |
| 10 | Harness → Toolbox with the new entry and the new **Pull credential** column (#841) |
| 11–12 | A failed build with its error summary, and the **Builds** history |
| 13 | #841 on other images: a capability's fleet image, an agent definition's image, a credential that can't be deleted while in use, what lands in the pod spec |
| 14 | What an owner sees: one more toolbox in the Create dialog's picker |

Decided while reviewing these mockups (2026-12-10): the build target lives on
the Images page; each recipe picks its base toolbox (screen 05); there is no
"Open in registry" button on a successful build.
