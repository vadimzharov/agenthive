# Releasing AgentHive

Releases are the only thing published outside the internal dev setup. A
release is a git tag; pushing it runs `.github/workflows/release.yml` on
GitHub-hosted runners, which builds from that tag and publishes to public
GHCR. Nothing else runs in GitHub Actions.

Two things are released, independently:

| Git tag | Publishes |
|---|---|
| `vX.Y.Z` | `ghcr.io/vadimzharov/agenthive:vX.Y.Z` (+ `:latest`), Helm chart `oci://ghcr.io/vadimzharov/charts/agenthive` version `X.Y.Z`, GitHub Release |
| `agent-tools-vX.Y.Z` | `ghcr.io/vadimzharov/agenthive-agent-tools:vX.Y.Z` (+ `:latest`), GitHub Release |

Tags with a suffix (`v0.2.0-rc.1`) are published as pre-releases and don't
move `:latest`. Images are `linux/amd64` only (agent-tools downloads amd64
static binaries).

## Version numbers

SemVer. While we're on 0.x: **minor** (`0.2.0`) for features or anything
breaking (chart values renamed, API changes, migrations), **patch**
(`0.1.1`) for fixes only. The `agenthive` chart's `version` and
`appVersion` always equal the app release (`0.1.0` / `"v0.1.0"`); the
release workflow fails if they don't match the tag.

Use GitHub milestones (`v0.2.0`, ...) to collect the issues meant for the
next release.

## Checklist: agent-tools release (only when `agents/agent-tools` changed)

1. Make sure the change is on `main` and was verified on k8s03 from a
   Harbor `sha-<shortsha>` image.
2. Tag and push:
   ```sh
   git switch main && git pull --ff-only
   git tag -a agent-tools-vX.Y.Z -m "agent-tools vX.Y.Z"
   git push origin agent-tools-vX.Y.Z
   ```
3. Wait for the `release` workflow to pass (`gh run watch`).
4. If the app should ship with it, set
   `instanceDefaults.toolsImage.tag: vX.Y.Z` in the next app release PR.

## Checklist: AgentHive release

1. `main` contains everything in the milestone, and the current `main`
   build has been running on k8s03 without problems.
2. Open a release PR (`chore(release): vX.Y.Z`) that only:
   - sets `version: X.Y.Z` and `appVersion: "vX.Y.Z"` in
     `charts/agenthive/Chart.yaml`;
   - updates `instanceDefaults.toolsImage.tag` in
     `charts/agenthive/values.yaml` if a newer agent-tools release should
     ship with it (it must already exist on GHCR);
   - bumps `charts/agenthive-instance/Chart.yaml`'s `version` if that
     chart changed since the last release.
   Squash-merge it.
3. Optional release candidate: tag `vX.Y.Z-rc.1` from `main` (bump
   `appVersion`/`version` to match in the release PR first), install it on
   k8s03 from GHCR, then continue.
4. Tag the release-PR merge commit and push:
   ```sh
   git switch main && git pull --ff-only
   git tag -a vX.Y.Z -m "AgentHive vX.Y.Z"
   git push origin vX.Y.Z
   ```
5. Wait for the workflow (`gh run watch`), then check:
   ```sh
   helm show chart oci://ghcr.io/vadimzharov/charts/agenthive --version X.Y.Z
   ```
   and edit the generated GitHub Release notes if needed.
6. Upgrade production:
   ```sh
   helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
     --version X.Y.Z -n agenthive --reuse-values
   ```
   and confirm `GET /api/version` returns `vX.Y.Z`.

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
