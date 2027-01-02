# Design note: the egress proxy

Status: **draft for approval** (2027-01-02). Tracking issue:
[#1007](https://github.com/vadimzharov/agenthive/issues/1007), which has the
problem, the decisions so far and the spike results. Mockups:
[`1007/`](1007/README.md). No code exists yet.

This note says how v0.11.1 works. [To confirm](#to-confirm) lists what the
maintainer hasn't decided yet. Host rules and the log in the UI follow in
v0.11.2 (#1428), tokens added by the proxy in v0.11.3 (#1426).

## In short

- AgentHive can run a small HTTP(S) proxy. An agent that uses it has no other
  way to the internet: network policies block direct connections.
- The proxy allows any public host, refuses private addresses, and logs every
  connection.
- An admin sets **Off**, **Optional**, **Default** or **Required**. Nothing
  changes for existing installs and agents until then.
- Presets stay the way to open a direct connection, for example to a database
  or an LLM gateway inside the cluster.

## The proxy

**Deployment.** `agenthive proxy` is a subcommand of the AgentHive binary and
runs as its own Kubernetes Deployment from the same image, as Chat does. The
Helm value `egressProxy.enabled` installs it (default `false`), with two
replicas on different nodes where possible. The mode is a setting on the
**Network** page, not a Helm value.

**What it accepts.**

| Request | Answer |
|---|---|
| `CONNECT host:port` | A tunnel, for HTTPS and SSH. The proxy doesn't look inside |
| `GET http://…` and other plain HTTP | Forwarded, without the proxy headers |
| `GET https://…` | Refused, with a message that says to use `CONNECT`. BusyBox `wget` does this |
| Port 25 | Refused, so agents can't send mail directly to mail servers |

**Address check.** This is the security-critical part. The proxy looks the
name up once, checks the addresses, and connects to exactly the address it
checked, so a name can't change its address in between. It refuses everything
that isn't a public unicast address: private, loopback, link-local (cloud
metadata), shared (`100.64.0.0/10`), multicast and reserved ranges, and IPv6
forms that wrap an IPv4 address. Clusters whose pods, Services or nodes have
public addresses list those ranges in `egressProxy.blockedCIDRs`.

**A second barrier.** The proxy's own network policy blocks the same private
ranges. A mistake in the address check alone doesn't open the cluster.

**Who is calling.** Agents don't log in to the proxy; it knows them by pod IP.
AgentHive sends each proxy pod the list of agent pods, over TLS with a shared
secret, and updates it when pods change. The proxy has no Kubernetes
permissions and can't reach AgentHive.

- A proxy pod is ready only after it has the list.
- An unknown address waits a few seconds for an update, then is refused.
- If AgentHive is down, the proxy continues with its last list. A pod that
  gets a new address in that time has no internet access until AgentHive is
  back.

v0.11.2 and v0.11.3 use the same channel for host rules and tokens.

**Log.** One JSON line to stdout when a connection opens or is refused, and
one when it closes: time, agent ID, part (agent, build or sandbox), host,
port, address, result, bytes. No paths, headers or bodies. The browser and
code-server share the agent's pod, so their connections count as the agent's.

**Upgrades.** Upgrading AgentHive also replaces the proxy pods. An old pod
takes no new connections and keeps the open ones for up to 10 minutes
(`egressProxy.drainSeconds`), so most model replies finish. Longer ones are
cut, and the agent has to retry.

**Limits.** At most 1,000 open connections per agent, so one agent can't use
up the proxy. Idle connections close after an hour, because model streams can
be quiet for minutes.

## What an agent gets

**Policies.** The agent's, sandbox and build namespaces get the Restricted
policies, whether **Agent egress** is Open or Restricted, plus
`allow-egress-proxy`. The sandbox guard from #1427 applies to them too. On an
agent that uses the proxy:

- its presets open direct connections, as they do today;
- the public addresses a capability asks for (Telegram's IP ranges) aren't
  opened directly, because the proxy reaches them;
- host-name presets (Cilium) still open a direct route in v0.11.1. v0.11.2
  moves them to the proxy.

**Variables.** `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` in upper and lower
case, and `NODE_USE_ENV_PROXY=1`.

| Where | How |
|---|---|
| Agent container, CLI install, clone step, browser, code-server, sidecars of custom capabilities | Variables from the chart |
| Docker build | Variables on buildkitd for base images. The `buildctl` wrapper adds the build arguments for `RUN` steps |
| Git over SSH | A `ProxyCommand` that opens a `CONNECT` tunnel, in the agent and the clone step. The helper is part of the `ah` CLI that AgentHive already puts into every agent |
| Kubernetes sandbox | The skill tells the agent to set the variables on its workloads |
| Custom capabilities with their own namespace | Nothing. The admin's definition decides their access, as today |

AgentHive sets these names itself. Custom variables and credentials that also
set them are refused while the agent uses the proxy.

**`NO_PROXY`.** AgentHive fills in `localhost`, `127.0.0.1`, `::1`, `.svc`,
`.cluster.local` and the Kubernetes API address. Owners and presets add names.
Allowed are host names, names with a leading dot, and single IP addresses.
`*` and CIDR ranges are refused, because programs read them differently.

## Settings

| Mode | New agents | Existing agents | Owner can change it |
|---|---|---|---|
| **Off** | Don't use the proxy | Leave it at their next restart | No |
| **Optional** | Start without it | No change | Yes |
| **Default** | Start with it | No change | Yes |
| **Required** | Use it | Switch at their next restart | No |

**The switch happens with a restart**, in both directions. A running process
can't get new variables, and locking its network first would cut it off from
its model. Variables and policies therefore change together when the pod
restarts. The **Network** page lists the agents that haven't switched yet.

**Presets that open the internet directly.** These are the presets for which
the network diagram shows **Internet: Allowed**, such as **Internet only** and
**Unrestricted**.

- **Required:** they can't be added to an agent. On agents that have one, it
  stays stored but doesn't apply.
- **Default and Optional:** allowed, with a warning. New agents that start
  with the proxy don't get them preselected, even if the preset's attach mode
  is **Default**. A preset whose attach mode is **Required** still applies.

**Builds.** An agent writes its own Dockerfile, so an open build namespace
would be a way around the proxy. On an agent that uses the proxy, build egress
presets that open the internet directly therefore don't apply, in every mode.
Others do, for example one that opens a private registry.

**Model inside the cluster.** The proxy refuses private addresses, so such an
agent needs a preset that opens its LLM gateway. The dialogs check the model's
address and offer a matching preset. **Create** stays possible.

**Child agents** of an agent that uses the proxy use it too. The API refuses a
child without it. With its own API key, an agent can't turn the proxy off for
itself or for a child.

**Templates** store the setting. The fleet mode wins over it.

## What it doesn't do

- **It doesn't stop an agent from sending data out.** Any public host is
  allowed until v0.11.2 adds host rules.
- **Only web traffic and SSH.** Databases, UDP and HTTP/3 need a preset.
- **Programs that ignore the variables** have no internet access.
- **DNS** still goes to the cluster's DNS server, which can carry data out.
- **It depends on the network plugin.** Without one that enforces network
  policies, the proxy is only a suggestion.

## To confirm

| # | Question | Proposal |
|---|---|---|
| C1 | Who decides that an agent uses the proxy (Q1 in #1007)? | The four modes above |
| C2 | When do running agents switch? | At their next restart, also for **Required**. The alternative cuts running work at once |
| C3 | What happens to **Internet only** on existing agents under **Required**? | Kept but not applied, so turning **Required** off restores it |
| C4 | Which ports does the proxy allow? | All but 25 |
| C5 | May builds go around the proxy? | Not to the internet. Presets for private places, such as a registry, still work |
| C6 | Is the proxy installed by default? | No. It's a Helm value, then a mode |

## Work plan

Each part is one pull request with tests and docs.

1. **#1427**, the sandbox guard. In progress.
2. **The proxy:** subcommand, address check, log, limits and draining, with
   fuzz tests for the address check. Then the chart and the agent list channel.
   A separate security review before merging.
3. **The agent side:** setting, API, variables, SSH, builds, policies, child
   agents and templates.
4. **The UI** (#1429), once the mockups are approved and the API exists.

**Verification on k8s-03**, in addition to the list in #1007: an AgentHive
upgrade while an agent streams a model reply, a proxy pod that restarts while
AgentHive is down, and switching **Off → Required → Off** with agents running.
Not possible today: a network plugin other than Cilium, because both test
clusters use it.
