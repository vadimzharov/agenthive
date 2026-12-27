# Releasing AgentHive

Releases are the only thing published outside the internal dev setup. A
release is a git tag; pushing it runs `.github/workflows/release.yml` on
GitHub-hosted runners, which builds from that tag and publishes to public
GHCR. The docs workflow also publishes the public documentation site from stable app release tags.

Five things are released, independently:

| Git tag | Publishes |
|---|---|
| `vX.Y.Z` | `ghcr.io/vadimzharov/agenthive:vX.Y.Z` (+ `:latest`), Helm chart `oci://ghcr.io/vadimzharov/charts/agenthive` version `X.Y.Z`, GitHub Release |
| `agent-tools-vX.Y.Z` | `ghcr.io/vadimzharov/agenthive-agent-tools:vX.Y.Z` (+ `:latest`), `ghcr.io/vadimzharov/agenthive-agent-tools-minimal:vX.Y.Z` (+ `:latest`), `ghcr.io/vadimzharov/agenthive-agent-tools-k8s:vX.Y.Z` (+ `:latest`), GitHub Release |
| `agent-runtime-vX.Y.Z` | `ghcr.io/vadimzharov/agenthive-agent-runtime:vX.Y.Z` (+ `:latest`), GitHub Release |
| `browser-vX.Y.Z` | `ghcr.io/vadimzharov/agenthive-browser:vX.Y.Z` and `ghcr.io/vadimzharov/agenthive-browser-headless:vX.Y.Z` (both + `:latest`), GitHub Release |
| `code-server-vX.Y.Z` | `ghcr.io/vadimzharov/agenthive-code-server:vX.Y.Z` (+ `:latest`), GitHub Release |

Tags with a suffix (`v0.2.0-rc.1`) are published as pre-releases and don't
move `:latest`. Images are `linux/amd64` only (agent-tools downloads amd64
static binaries).

The `browser-vX.Y.Z` stream builds both non-root browser images from
`agents/browser/` and `agents/browser-headless/`, using Debian stable's
Chromium package available at build time. The workflow includes the installed
Chromium version in the run summary. Stable releases update both `:latest`
tags; prereleases do not.

The `code-server-vX.Y.Z` stream builds the Alpine code-server image from
`agents/code-server/` as UID/GID 1000:1000, matching the agent containers and
shared-volume group. The code-server version is pinned in its Dockerfile.
Release notes include only commits that touched `agents/code-server/`.
Stable releases update `:latest`; prereleases do not.

## Public documentation site

Before the first stable app release tag, configure GitHub Pages once in the
repository settings: **Settings → Pages → Source → GitHub Actions**. Each stable
`vX.Y.Z` app tag then builds and publishes the docs site from that tag. To
republish an existing stable tag, run the **Publish documentation** workflow
with `workflow_dispatch` and enter the tag.

## Public repository settings

The maintainer runs `hack/github-public-settings.sh` once immediately before
the repository visibility switch and again immediately after it, following
the v0.7.3 release. The first run applies settings available while private and
reports public-only features as skipped; the second enables those features.
Only the maintainer runs the script with write access. Other agents may inspect
its `--dry-run` output, which performs GET requests only.

## Version numbers

SemVer. While we're on 0.x: **minor** (`0.2.0`) for features or anything
breaking (chart values renamed, API changes, migrations), **patch**
(`0.1.1`) for fixes only. The `agenthive` chart's `version` and
`appVersion` always equal the app release (`0.1.0` / `"v0.1.0"`); the
release workflow fails if they don't match the tag.

The `agenthive-instance` chart's `version` and `appVersion` must also match
the app version (without the leading `v`), e.g. `0.2.0` / `"0.2.0"`. The
release workflow validates this and will fail if they don't match.

Use GitHub milestones (`v0.2.0`, ...) to collect the issues meant for the
next release.

## Release notes

The release workflow writes the GitHub Release notes with
[`.github/scripts/release_notes.py`](.github/scripts/release_notes.py), not
GitHub's `--generate-notes`. For a tag it:

- compares against the **previous release of the same kind**: app tags with
  app tags, `agent-tools-v*` with `agent-tools-v*`, `browser-v*` with
  `browser-v*`, and `code-server-v*` with `code-server-v*`. A stable release skips
  pre-releases, so `v0.2.0` is compared with `v0.1.0`, not `v0.2.0-rc.1`;
- groups the commits in that range (squash-merged PR titles) by Conventional
  Commit type: Features, Fixes, Documentation, Other. agent-tools releases
  only list commits that touched `agents/agent-tools/`, browser releases only
  list commits that touched `agents/browser/` or `agents/browser-headless/`,
  and the release PR (`chore(release): ...`) is left out;
- puts an **Upgrade notes** section first. It holds every breaking change
  (`!` in the title or `BREAKING CHANGE:` in the commit body) and the
  `## Upgrade notes` section of each PR body (see `AGENTS.md`). Sections that
  are empty or say "None" are skipped;
- for app releases, adds a collapsed diff of `charts/agenthive/values.yaml`
  when it changed;
- starts with `release-notes/<tag>.md` if that file exists at the tag. Use it
  for highlights or upgrade steps no single PR covers.

If the script fails, the workflow falls back to `--generate-notes` with a
warning, so a notes bug never blocks a release.

Preview the notes before pushing a tag. Create the tag locally, run the
script, and delete the tag again if you're not ready to push:

```sh
git tag -a vX.Y.Z -m "AgentHive vX.Y.Z"
python3 .github/scripts/release_notes.py vX.Y.Z
```

Tests: `python3 -m unittest discover -s .github/scripts`.

## Checklist: agent-tools release (only when `agents/agent-tools` changed)

One `agent-tools-vX.Y.Z` tag builds and publishes all three toolbox images
(developer, minimal, k8s).

1. Make sure the change is on `main` and was verified on k8s03 from a
   Harbor `sha-<shortsha>` image.
2. Tag, preview the [release notes](#release-notes), and push:
   ```sh
   git switch main && git pull --ff-only
   git tag -a agent-tools-vX.Y.Z -m "agent-tools vX.Y.Z"
   python3 .github/scripts/release_notes.py agent-tools-vX.Y.Z
   git push origin agent-tools-vX.Y.Z
   ```
3. Wait for the `release` workflow to pass (`gh run watch`).
4. If the app should ship with it, set
   `instanceDefaults.toolsImage.tag: vX.Y.Z` in the next app release PR.
   The app release PR also bumps `defaultToolboxMinimalTag` and
   `defaultToolboxK8sTag` in `internal/instances/agent_settings.go`.
5. A new GHCR package (`agenthive-agent-tools-minimal` or
   `agenthive-agent-tools-k8s`) starts **private** on first push. Open
   the package under github.com/vadimzharov?tab=packages and change its
   visibility to **Public**.

## Checklist: agent-runtime release (only when `agents/agent-runtime` changed)

Same steps as agent-tools, with the `agent-runtime-vX.Y.Z` tag (its notes
only list commits that touched `agents/agent-runtime/`). Every agent pod
mounts this image, so the app needs it: set
`instanceDefaults.runtimeImage.tag` in the app release PR, and push the
agent-runtime tag **before** the app tag (it must already exist on GHCR).
Without a runtime tag, creating or editing any instance fails until one is
set on the Harness page.

## Checklist: browser image release

The `browser-vX.Y.Z` stream releases both browser images together. Follow the
agent-tools checklist, substituting `browser-vX.Y.Z` for the tag; release
notes include changes under `agents/browser/` and
`agents/browser-headless/`. The workflow prints each image's installed
Chromium version in the run summary. Stable tags update both `:latest` tags;
prerelease tags do not.

## Checklist: code-server image release

The `code-server-vX.Y.Z` stream builds the pinned Alpine image from
`agents/code-server/`. Follow the agent-tools checklist, substituting
`code-server-vX.Y.Z` for the tag. Stable tags update `:latest`; prerelease
tags do not. Release `code-server-v0.1.1` before the AgentHive release that
sets the built-in code-server fleet image default to `v0.1.1`.

## Checklist: AgentHive release

1. `main` contains everything in the milestone, and the current `main`
   build has been running on k8s03 without problems.
2. Before opening the release PR, read each included PR's `## Docs` section.
   Check that it covers the changed behavior, including older docs pages that
   may describe the same behavior. Search for the old wording with `git grep`
   and update any page that still describes the previous behavior. For each PR
   with an `## Upgrade notes` section, check that
   `docs/admin/upgrade-notes.md` has an entry for the release version. Add a
   missing entry in a separate docs PR before the release PR. The docs site is
   published from the release tag, so an entry added after the tag won't appear
   in that version's docs.
3. Open a release PR (`chore(release): vX.Y.Z`) that only:
   - sets `version: X.Y.Z` and `appVersion: "vX.Y.Z"` in
     `charts/agenthive/Chart.yaml`;
   - updates `instanceDefaults.toolsImage.tag` (and
     `instanceDefaults.runtimeImage.tag`) in
     `charts/agenthive/values.yaml` if a newer agent-tools (agent-runtime)
     release should ship with it (it must already exist on GHCR);
   - sets `charts/agenthive-instance/Chart.yaml`'s `version` and
       `appVersion` to the app version without the leading `v`
       (version always equals appVersion which always equals the app version);
   - bumps the **pinned agent CLI versions** of the built-in agent
     definitions in `internal/agentseeds/seeds/` to the latest stable
     releases (#640), so new agents don't fall behind (Claude Code, Codex and pi
     release regularly):
     ```sh
     npm view @anthropic-ai/claude-code version   # then:
     npm view @anthropic-ai/claude-code@<ver> dist.integrity
     npm view @openai/codex version
     npm view @openai/codex@<ver> dist.integrity
     npm view @earendil-works/pi-coding-agent version
     npm view @earendil-works/pi-coding-agent@<ver> dist.integrity
     ```
     Set `install.npm.version` and `install.npm.integrity` in `claude.yaml`,
     `codex.yaml` and `pi.yaml`. For opencode, pin `install.image` in `opencode.yaml`
     to the newest stable 2.x release, even while GHCR `latest` tracks 1.x.
     Check the upstream GitHub releases and choose the latest stable 2.x tag;
     do not derive this pin from the `latest` digest. Set the same tag in
     `DefaultImageTag` (`internal/instances/agents.go`), the legacy fallback.
     A version that didn't change stays as is. Admins can still pin other versions on the
     Harness page; unedited built-ins follow these pins on upgrade, and
     agents show **Update available**;
   - optionally adds `release-notes/vX.Y.Z.md` with highlights or upgrade
     steps that no single PR's "Upgrade notes" covers. Check the milestone's
     PRs: anything breaking or that renames chart values should already have
     Upgrade notes; add them here if one doesn't.
   Squash-merge it.
4. Optional release candidate: tag `vX.Y.Z-rc.1` from `main` (bump
   `appVersion`/`version` to match in the release PR first), install it on
   k8s03 from GHCR, then continue.
5. Tag the release-PR merge commit, preview the
   [release notes](#release-notes), and push:
   ```sh
   git switch main && git pull --ff-only
   git tag -a vX.Y.Z -m "AgentHive vX.Y.Z"
   python3 .github/scripts/release_notes.py vX.Y.Z
   git push origin vX.Y.Z
   ```
6. Wait for the workflow (`gh run watch`), then check:
   ```sh
   helm show chart oci://ghcr.io/vadimzharov/charts/agenthive --version X.Y.Z
   ```
   and read the published release notes; edit them on GitHub if needed.
7. Upgrade production:
   ```sh
   helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
     --version X.Y.Z -n agenthive --reuse-values
   ```
   and confirm `GET /api/version` returns `vX.Y.Z`.

## Running a release with an agent

The v0.2.0 release (`agent-tools-v0.1.1` → `v0.2.0-rc.1` → `v0.2.0`) was run
this way. The maintainer decides; the agent prepares, checks and reports.
Only start when the user explicitly asks for a release (`AGENTS.md`).

**1. Survey and propose.** Report, then ask the maintainer to decide:

```sh
git switch main && git pull --ff-only && git fetch --tags
gh release list --limit 5
git log --oneline <last-app-tag>..HEAD                                  # what ships
git log --oneline <last-agent-tools-tag>..HEAD -- agents/agent-tools/    # agent-tools release needed?
git log --oneline <last-app-tag>..HEAD -- charts/agenthive-instance/     # bump that chart's version?
gh issue list --milestone vX.Y.Z --state open                           # milestone done?
```

Ask, with a recommendation for each:
- the app version (any `feat` → minor while on 0.x);
- whether to release agent-tools first, and its version (patch if fixes only);
- the instance chart's new version (v0.2.0 kept it equal to the app);
- whether to cut an rc first. Recommend one whenever
  `.github/workflows/release.yml` or `.github/scripts/` changed since the
  last release.

Preview the notes for the proposed tag on a local tag, and delete it
afterwards (`git tag -a vX.Y.Z -m preview && python3
.github/scripts/release_notes.py vX.Y.Z; git tag -d vX.Y.Z`). Show the
Upgrade notes to the maintainer. For each PR with an `## Upgrade notes`
section, check that `docs/admin/upgrade-notes.md` has an entry for the
release version. Read each PR's `## Docs` section and search the docs for
older pages that describe the changed behavior; for example, use `git grep`
to find old wording that may still need updating. If the upgrade notes page
is missing an entry or an older docs page needs an update, make a separate
docs PR before the release PR.

**2. agent-tools (if agreed).** Tag `main`, preview, push. After the
workflow passes, check:

```sh
crane digest ghcr.io/vadimzharov/agenthive-agent-tools:vX.Y.Z    # same digest as :latest
gh release view agent-tools-vX.Y.Z --json isPrerelease,body
```

**3. Release PR.** Branch `release-vX.Y.Z[-rc.N]`, title `chore(release):
vX.Y.Z[-rc.N]`. It contains only:
- `charts/agenthive/Chart.yaml`: `version: X.Y.Z[-rc.N]`, `appVersion:
  "vX.Y.Z[-rc.N]"`. **An rc needs the rc version here**: the workflow fails
  if they don't match the tag. Run its check locally:
  ```sh
  tag=vX.Y.Z-rc.1; app=$(sed -n 's/^appVersion: *"\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' charts/agenthive/Chart.yaml)
  ver=$(sed -n 's/^version: *//p' charts/agenthive/Chart.yaml); [ "$app" = "$tag" ] && [ "v$ver" = "$tag" ] && echo PASS
  ```
- `instanceDefaults.toolsImage.tag` in `charts/agenthive/values.yaml`, if
  agent-tools was released;
- `charts/agenthive-instance/Chart.yaml` `version` and `appVersion` (always set to the app version without `v`);
- `release-notes/<exact tag>.md` (one file per tag; the rc's file isn't
  reused for the final): highlights, plus anything release-wide. The
  generator skips the release PR, so **its own "Upgrade notes" are never
  published**. When the tools pin changes, say here that existing installs
  must add the new image on the Harness page, because the chart value only
  seeds an empty catalog.

`helm lint charts/agenthive charts/agenthive-instance`, then squash-merge.

**4. Tag.** On the release PR's merge commit: create the tag, preview the
notes, push.

```sh
git switch main && git pull --ff-only
git tag -a vX.Y.Z -m "AgentHive vX.Y.Z"
python3 .github/scripts/release_notes.py vX.Y.Z > /tmp/notes.md   # check: right base tag, no release PR, Upgrade notes
git push origin vX.Y.Z
gh run watch <run-id> --exit-status
```

(`gh run watch` may end with "requesting annotations returned 403": that's
the local token, not the workflow.)

**5. Check what was published.** All of these, for every tag:

```sh
crane digest ghcr.io/vadimzharov/agenthive:vX.Y.Z
crane digest ghcr.io/vadimzharov/agenthive:latest     # rc: unchanged (previous release); final: same as vX.Y.Z
helm show chart oci://ghcr.io/vadimzharov/charts/agenthive --version X.Y.Z
gh release view vX.Y.Z --json isPrerelease,assets      # rc: true; chart .tgz attached
gh release list --limit 5                              # final: "Latest" badge moved
diff <(sed '/^$/d' /tmp/notes.md) <(gh release view vX.Y.Z --json body --jq .body | sed '/^$/d')   # same as the preview
```

If the body starts with `## What's Changed`, the generator failed and the
workflow fell back to GitHub's notes (look for the `::warning::` in the
"Create GitHub Release" step). Regenerate locally and edit the release.

**6. Test an rc.** Two tables are required in the rc release PR:

a) **k8s03 matrix.** Follow [`agentic-upgrade.md`](agentic-upgrade.md)
against the k8s03 dev install, with `--version X.Y.Z-rc.N`. That covers the
published notes (via `gh`) and the published chart. Its Harbor
`image.repository`/`image.tag` override is what the guide flags; removing
it is what moves k8s03 onto the GHCR rc. Then run the release smoke-test
matrix:

```sh
hack/release-smoke.sh --kubeconfig /path/to/k8s03.kubeconfig --cluster-name k8s-03
```

Paste the result table into the rc release PR.

b) **Release-lab two-phase run (home-vmo-02).** See
[`docs/release-testing.md`](docs/release-testing.md) for the full procedure:
`--phase pre-upgrade` on the previous release, upgrade the lab to the rc,
then `--phase post-upgrade --state <file>`. Paste **both** tables
(pre-upgrade and post-upgrade) into the rc release PR.

**7. Final release.** Second release PR (`version: X.Y.Z`, `appVersion:
"vX.Y.Z"`, `release-notes/vX.Y.Z.md`), then steps 4 and 5 again.

**8. Wrap up.**
- Move k8s03 to the final release (`helm upgrade … --version X.Y.Z -f <values>`)
  and check `/api/version`.
- Close the milestone: `gh api -X PATCH repos/vadimzharov/agenthive/milestones/<n> -f state=closed`.
- Tell the maintainer to upgrade production (agents never do). They can
  point their own agent at `agentic-upgrade.md`.

## Hotfix on an older release

If `main` already has unreleased features and an urgent fix is needed:

```sh
git switch -c release/v0.1 v0.1.0      # once per minor line
git cherry-pick <fix-commit-from-main>
# bump Chart.yaml to 0.1.1 / "v0.1.1", commit
git push origin release/v0.1
git tag -a v0.1.1 -m "AgentHive v0.1.1" && git push origin v0.1.1
```

The fix always lands on `main` first; release branches only receive
cherry-picks.

## One-time setup (first release only)

GHCR creates each package as **private** on first push, because this repo
is private. After the first `v0.1.0` and `agent-tools-v0.1.0` runs, open
each package under github.com/vadimzharov?tab=packages
(`agenthive`, `agenthive-agent-tools`, `charts/agenthive`) -> Package
settings -> Change visibility -> **Public**. Later pushes keep that
setting.

**Release order for v0.1.0:** push `agent-tools-v0.1.0` first, because the
`agenthive` v0.1.0 chart's default `instanceDefaults.toolsImage` points at it.

**Moving production off Harbor (once):** the current install sets
`image.repository`/`image.tag` to Harbor's legacy `v1.0.x` tags, and
`--reuse-values` would keep them. For the first GHCR upgrade, clear them
explicitly:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version 0.1.0 -n agenthive --reuse-values \
  --set image.repository=ghcr.io/vadimzharov/agenthive --set image.tag=""
```

and switch the Harness page's tools image to
`ghcr.io/vadimzharov/agenthive-agent-tools:v0.1.0`. The chart value only
seeds that catalog on first use, so it won't change an existing install.
`v0.1.0` is lower than the legacy Harbor `v1.0.x` numbers, but it lives in
a different registry, so nothing compares them.
