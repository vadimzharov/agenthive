# Writing AgentHive documentation

Rules for coding agents (and humans) who add or change pages under `docs/`.
The root [`AGENTS.md`](../AGENTS.md) still applies: branches, PRs, signing,
and when a change needs docs at all (its step 6). This file covers how to
write them. [`README.md`](README.md) is the human-oriented map of the pages.

The docs were restructured in #561, #567, #581 and #585. Issues filed before
that may name pages that no longer exist (`docs/ui-guide.md`,
`docs/security.md`, `docs/installation.md`); find the new home in the table
below or in `REDIRECTS`/`SPLIT_REDIRECTS` in `mkdocs_hooks.py`.

## Who reads what, and where it goes

The site's navigation (`nav` in `mkdocs.yml`) and the folders match.

| Folder / tab | Reader | What goes there |
|---|---|---|
| `index.md` (Home) | someone deciding whether to use AgentHive | what it is, what it's for, why it's safe |
| `get-started/` (Get started) | someone trying AgentHive for the first time | one path from install to a first agent and a first task; every command run for real; link to `use/` and `admin/` instead of repeating them |
| `use/` (Use AgentHive) | a user in the web UI | plain-language task pages: create an agent, edit an agent, agents and the Hive view, the agent page, tasks, credentials, external URLs |
| `examples/` (Examples) | someone who wants a complete setup to copy, or is still deciding | end-to-end examples with the prompts to use; run an example for real before you add it; link to `use/` for how each feature works |
| `admin/` (Administration and installation) | whoever installs and runs AgentHive | install, sign-in, network isolation, upgrade, users and access, the Harness page, Settings |
| `concepts/` | anyone who wants to understand how it works | security model, the harness, agent lifecycle |
| `reference/` | admins and auditors | security reference, storage; later troubleshooting, glossary, chart values |
| `api/guides/` and `api/openapi/openapi.yaml` | API clients | routes, fields, status codes, curl examples |
| `architecture.md`, `design/`, `development.md`, `roadmap.md`, `release-testing.md` | maintainers (repo only, not published) | design decisions, verification history, dev setup |

The audience of the published site is new users we want to attract, not
API users. Write for them first.

- **A new UI feature** goes on the `use/` page for that part of the UI (or
  the `admin/` page, if only admins see it), in plain language.
- **API routes, field names and status codes** go in `api/guides/` and the
  OpenAPI spec, never on `use/` pages.
- **Internals** (Kubernetes Secret names, Pod Security Admission levels,
  RBAC, labels) go in `reference/`. A `use/` page can link there.
- **One fact, one place.** Link instead of repeating. The create-dialog
  steps live only in `use/create-agent.md`, and the details of each setting
  only in `reference/agent-options.md`; other pages link to them.

If you can't tell where something belongs, ask the maintainer instead of
guessing, and say which pages you considered.

## Style

- **Write for a first-time user.** Say what something is for before how it
  works. Lead with what the reader gets, then the steps, then the details.
- **Explain a term the first time it appears, or leave it out.** On `use/`
  pages, no unexplained jargon: PVC, emptyDir, CDP, ttyd, PSA, init
  container, DNS-1123. Write it once in full, "a persistent volume
  (Kubernetes PVC)", "Chrome DevTools Protocol (CDP)", then use plain
  words. Often the plain words alone are enough: "a lowercase name of
  letters, digits and dashes" instead of "a DNS-1123 label".
- **Kubernetes object kinds always carry "Kubernetes"**: "Kubernetes
  StatefulSet", "Kubernetes Job", "Kubernetes Secret", never the bare kind.
  Where the kind adds nothing, use plain words ("the task's pod"). Before
  asking for review, grep your pages:
  `grep -nwE 'StatefulSet|Job|Deployment|DaemonSet|Secret|ConfigMap' <files>`
  and check every hit **in lines you added or changed** is prefixed or is
  a UI label. Kind names in backticks on `reference/` pages (allowlists,
  RBAC rules) are fine as they are.
- **Change only what your issue needs.** Don't reword untouched paragraphs
  to satisfy a style rule: several PRs edit the same pages at once, and
  unrelated rewording turns into merge conflicts. Note older text that
  breaks a rule in the PR instead.
- **No internal words.** Don't write "surface" (or "plumbing", "wire
  through", "reconcile" on user pages); say "part of the agent", "web
  interface", or name the thing.
- **Users don't care about the API.** No routes, `GET /api/...`, JSON
  fields or status codes on `use/` or `admin/` pages; link to the API
  guide if a reader may want it.
- **Short paragraphs, concrete examples.** Example names and hosts use
  `example.com` and obviously fake values.

## Conventions

- **"Agent", not "instance"**, in user-facing text. The API and some UI
  labels still say "instance" (the **New instance** button, `/api/instances`);
  quote a UI label exactly, but write "agent" in your own sentences.
- **Name UI elements exactly as the UI shows them, in bold**: **New
  instance**, **Copy TTY password**, the **Status** tab. Check the label in
  `web/src/` rather than guessing.
- **No internal hostnames, registry hosts or IPs** anywhere in `docs/`
  (the site is public), the same rule as for GitHub text in the root
  `AGENTS.md`.
- **No admonition syntax** (`!!! note`): the site doesn't enable it. Start
  the paragraph with a bold lead sentence instead, like the bullets in
  this file.
- **Links between pages are relative `.md` links** (`../use/tasks.md#tasks-on-persistent-agents`),
  so the strict build checks them.

## Facts

- **Check every claim against the code before writing it**: the React
  component in `web/src/` for UI text and behavior, the chart template and
  `values.yaml` for chart values, the Go handler in `internal/` for API
  behavior and limits. Note the file you checked in the PR's **Verified**
  section.
- **Never describe planned behavior as shipped** unless the maintainer
  says so. Issues and design docs describe intentions; the code is what
  ships.
- **Prepared text in an issue is content, not a diff.** A patch or draft
  in an issue was written against the old page layout and possibly older
  code: use what's true, put it where this guide says, and re-check it.

## Mechanics

- **New page**: add it to `nav` in `mkdocs.yml` and to the table in
  `docs/README.md`. If it's in a new folder, add a `COPY` line for that
  folder to the Dockerfile's `docs-build` stage too (#585 missed
  `docs/reference/` at first), or the page is missing from the image.
- **A file under `docs/` that shouldn't be published** (like this one) goes
  in `exclude_docs` in `mkdocs.yml`.
- **Moved, renamed or split page**: add the old URL to `REDIRECTS`, or to
  `SPLIT_REDIRECTS` with each old section, in `docs/mkdocs_hooks.py`. The
  build fails if a mapped section doesn't exist. Update app deep links in
  `web/src/lib/docsLinks.js` and `internal/instances/catalog.go`.
- **Renaming a heading changes its anchor.** Grep for links to it across
  `docs/`, `web/src/lib/docsLinks.js` and `internal/instances/catalog.go`
  (`hack/check-docs.sh` checks the app's links against the build).
- **Screenshots** live in `docs/images/` and show demo data only
  (`example.com`, fake credentials, no real hostnames). Every image in the
  build must be referenced by a page, or `hack/check-docs-pages.py` fails,
  so delete an image when you drop its last reference.

## Checking your change

**Run the checks** with the pinned toolchain: `hack/check-docs.sh`. With
Docker, use the command in the root `AGENTS.md`. Without Docker, a venv
works:

```sh
python3 -m venv /tmp/docs-venv
/tmp/docs-venv/bin/pip install --require-hashes -r docs/requirements.lock
PATH=/tmp/docs-venv/bin:$PATH hack/check-docs.sh
```

**Look at the changed pages in a browser**, the way the app serves them,
under `/docs/`. Read each page as a first-time user would, and check that
screenshots render:

```sh
AGENTHIVE_OPENAPI_SPEC=api/openapi/openapi.yaml mkdocs build --strict
mkdir -p /tmp/docs-serve && ln -sfn "$PWD/docs-site" /tmp/docs-serve/docs
python3 -m http.server 8000 -d /tmp/docs-serve   # open http://localhost:8000/docs/
```

**Tell the reviewer where to look.** List in the PR exactly which pages and
sections changed.

A docs-only PR doesn't need a k8s03 deploy. It does need an image build
(`buildctl`, see the root `AGENTS.md`) when it touches the Dockerfile or adds
a folder under `docs/`, to prove the new pages make it into the image.

## Keep this guide current

When the maintainer settles a new docs rule in a review, add it here in
the same PR, so the next agent doesn't repeat the mistake.
