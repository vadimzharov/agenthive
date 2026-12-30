# Upgrade AgentHive

An upgrade is one Helm command. It restarts only the AgentHive pod: running
agents keep running.

**Prefer a guided upgrade?** Point your AI coding agent at
[`agentic-upgrade.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-upgrade.md).
It finds your install, reads the release notes of every version you skip,
proposes the values-file changes, and upgrades and verifies after you
confirm.

## 1. Before you upgrade {#1-read-the-release-notes}

1. **Check which version you run**, with `curl <agenthive-url>/api/version` or
   `helm list -n agenthive`.
2. **Read the [release notes](https://github.com/vadimzharov/agenthive/releases)
   of every version you skip**, not only the latest. Two sections matter:
    - **⚠️ Upgrade notes**: breaking changes, and the steps each one needs. If a
      release has no such section, it needs nothing special.
    - **Chart values changes**: what changed in the chart's `values.yaml`. If you
      set a key that was renamed or removed, update your values file first.
3. **Check [Upgrade notes by version](upgrade-notes.md)** if you're coming from an
   older release. A few versions need a stop on the way.
4. **[Make a backup](backup-and-restore.md#make-a-backup)** and check that you can
   open it. It protects AgentHive's configuration, not the agents' volumes.

**Changing how people sign in?** Changing `auth.mode` changes user identities and
can leave agents with their previous owners. Plan it with
[Switching auth.mode](sign-in.md#switching-authmode) first.

## 2. Upgrade {#2-upgrade}

Use the same release name and namespace, and pass your values file:

```sh
helm upgrade agenthive oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <x.y.z> -n agenthive -f agenthive-values.yaml
```

- **Pass your values file instead of using `--reuse-values`.** `--reuse-values`
  keeps every old value, including old image overrides, and ignores new chart
  defaults.
- **Lost your values file?** `helm get values agenthive -n agenthive` prints the
  values you set.
- **Never uninstall and reinstall to upgrade.** That deletes the volume with your
  saved configs.

Check the result:

```sh
kubectl -n agenthive rollout status deploy/agenthive
curl -fsS <agenthive-url>/api/version    # the new version
```

A `Multi-Attach error` event for a few seconds while the old pod shuts down is
normal on a cluster with several nodes.

## 3. After the upgrade {#3-after-the-upgrade}

**Existing agents** keep the configuration they were created with. Some changes
reach an agent only when you **Update** it, or edit and save it. It then shows
**Restart pending** if it needs a restart. See
[Agent lifecycle](../concepts/agent-lifecycle.md).

**Agent-tools image.** The chart's `instanceDefaults.toolsImage` only seeds
the **Harness** catalog while that catalog is still empty, so upgrading
the chart doesn't change the tools image of an existing install. If the release
notes recommend a newer agent-tools release, add it on the Harness page
(Toolbox tab) and make it the default.

Agents created with v0.10.2 or later follow the selected catalog image (or the
default chosen at creation). Editing that image makes followers eligible for
**Update**. Existing agents stay pinned when upgrading; use **Move agents to
another toolbox image** to switch them to following. Choose **Pin this exact
version** when an agent must remain on its current tag. Rollbacks pin the
restored version.

To move existing agents after adding or changing a toolbox image, use the
**Used by** list on the Harness page's **Toolbox** tab. Select the agents and
target catalog image, then decide whether to restart them immediately. You
can also start from a **not in catalog** row if agents still use an image that
was removed from the catalog. The move re-renders the agents and applies
waiting chart and Harness settings changes too. Without an immediate restart,
running agents stay available and show **Restart pending**; a stopped agent
receives the image change and stays stopped.

**Agent-runtime image.** Unlike the toolbox, `instanceDefaults.runtimeImage`
is read on every start, so a newer chart default takes effect by itself.
A runtime image saved on the Harness page (Toolbox tab → **Agent
runtime**) overrides it, field by field: clear the tag there to follow
the chart again. If you mirror images to your own registry, mirror the
new agent-runtime tag too, and set `instanceDefaults.runtimeImage`.

**Skills you edited.** Your edits to built-in capability skills are kept. The catalog flags
**Newer built-in available** when the bundled skill has changed; review the
difference and re-edit your version or revert to the built-in skill.

## Roll back {#rolling-back}

```sh
helm history agenthive -n agenthive
helm rollback agenthive <revision> -n agenthive
```

**Check these limits first:**

| Rolling back to | What to know |
|---|---|
| v0.10.8 | If **Chat** is on, the chat service can't use the database of a newer version and doesn't start. See [Chat after going back to v0.10.8](#chat-after-going-back-to-v0108). |
| v0.10.7 or older | Remove **Chat** from your agents first: older versions don't have it. After you upgrade again, open **Harness** and reset the **Claude Code** and **pi** definitions if they show as edited. Otherwise AgentHive can't continue their sessions with an answer. |
| v0.8.3 or older | Switch **Agent egress** back to **Open** on the Network page first, and wait until the agents' policies are removed. Older versions don't manage egress policies, so agents would stay restricted with no way to change it. |
| v0.8.2 or older | Open **Harness → Toolbox** first, clear **Tools provided** on every entry, and save. Older versions can't read those lists, and creating agents would fail. |
| Below v0.7.0 | Not supported after the v0.7.0 upgrade changed the CRD or migrated volumes. Upgrade to a newer version instead, and don't re-create [AgentInstance records](backup-and-restore.md#agentinstance-backup) to get there. |
| v0.3.x or older | Not possible once a release after v0.4.0 has started. It deletes the old records those versions read, so they would show no agents. |

### Chat after going back to v0.10.8 {#chat-after-going-back-to-v0108}

The chat service's log says that the database version is newer than supported.
Everything else works. To use Chat again, start with an empty history:

```sh
kubectl scale deployment agenthive-chat --replicas=0 -n agenthive
kubectl delete pvc agenthive-chat -n agenthive
```

Then run the command you went back with once more. It creates an empty volume
and starts the service. If you have a backup with the chat history made with
v0.10.8, restore it afterward.

v0.10.8 also disconnects agents that have **Chat** but not **AgentHive access**
whenever AgentHive restarts. To reconnect such an agent, remove **Chat** from
it, save, add it again and save.

## Back up {#back-up}

See [Back up and restore](backup-and-restore.md), which also covers
[scheduled backups](backup-and-restore.md#scheduled-backup){#encrypted-control-plane-backup},
[AgentInstance records](backup-and-restore.md#agentinstance-backup){#agentinstance-backup} and
[metrics history](backup-and-restore.md#metrics-history){#agent-metrics-history}.

## Uninstall {#uninstalling}

See [Uninstall AgentHive](uninstall.md).

## Moved to other pages

- [Switch the internal certificate source](install.md#internal-tls-certificate-source){#internal-tls-certificate-source}
- [Network policy settings](upgrade-notes.md#network-policy-setting){#network-policy-setting}
- [Built-in templates](upgrade-notes.md#v083){#built-in-templates}
- [Egress presets](upgrade-notes.md#v084){#egress-presets}
- [AGENTHIVE_API_KEY removed in v0.9.6](upgrade-notes.md#v096){#agenthive_api_key-removed-in-v096}
