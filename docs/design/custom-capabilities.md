# Design note: custom capabilities

Status: **agreed** with the maintainer on 2027-01-02 (tracking issue #192).
D1 to D8 were decided in the design discussion. P1 to P8 were proposed in
this note and agreed with it. No code exists yet; the work is split into
the issues under [Work plan](#work-plan).

**Conclusion:** admins can add their own capabilities to the catalog. In
the first release (v0.11.2) a custom capability is a **skill**, and
optionally **sidecars** in the agent's pod with web pages, volumes and
their own credentials. AgentHive renders every definition in a dry run
before it accepts it. Helm charts, images that need more rights, and help
from Ask helper follow in later releases.

This note builds on [the capability catalog](capabilities.md), which
defines the `AgentCapability` format. It only describes what is added or
different.

## Contents

- [The example: Bambu Studio](#the-example-bambu-studio)
- [Decisions](#decisions)
- [Agreed proposals](#agreed-proposals)
- [Where things stand today](#where-things-stand-today)
- [What the first release accepts](#what-the-first-release-accepts)
- [Dry run](#dry-run)
- [API and kubectl](#api-and-kubectl)
- [Credentials for a sidecar](#credentials-for-a-sidecar)
- [Security](#security)
- [UI](#ui)
- [Work plan](#work-plan)
- [Alternatives considered](#alternatives-considered)

## The example: Bambu Studio

Bambu Studio prepares models for a 3D printer. It is the acceptance test
of the first release: Claude Code or Codex designs a part, has it sliced,
and the user looks at the result in the Bambu Studio desktop.

```yaml
apiVersion: agenthive.io/v1alpha1
kind: AgentCapability
metadata:
  name: custom-bambu-studio            # the prefix is explained in P1
  namespace: agenthive
spec:
  displayName: Bambu Studio
  category: Dev tools
  hiveLabel: BAMBU
  summary: Slice 3D models, and look at them in the Bambu Studio desktop.
  compatibility:
    agentTypes: [claude, codex]
    modes: [persistent]
  requires:
    toolbox: true
    tools: [curl]
  settings:
    - { key: desktop, type: surface, label: Desktop, password: true }
  fleetSettings:                       # an admin can change the image later
    - { key: image, type: image, default: { repository: registry.example.com/bambu-studio, tag: "1.0" } }
  agent:
    sidecars:
      - name: bambu-studio
        image: "{{ .fleet.image.repository }}:{{ .fleet.image.tag }}"
        env:
          - { name: PASSWORD, value: "{{ .surfaces.desktop.password }}" }
        ports:
          - { name: desktop, containerPort: 3000 }
        volumeMounts:
          - { name: workspace, mountPath: /workspace }   # shared with the agent
          - { name: data, mountPath: /config }           # printer profiles
        resources: '{"requests":{"cpu":"500m","memory":"1Gi"},"limits":{"memory":"4Gi"}}'
    volumes:
      - { name: data, persistent: { size: 5Gi } }
    surfaces:
      - { key: desktop, port: 3000, portName: desktop }
  skill:
    name: bambu-studio
    content: |
      ---
      name: bambu-studio
      description: Slice a 3D model (STL or 3MF) with Bambu Studio -- use it when a model must be checked or prepared for printing.
      ---
      Save the model under /workspace, then ask the sidecar to slice it:

          curl -sS http://127.0.0.1:8090/slice -d '{"input":"/workspace/part.stl"}'

      The answer names the sliced file or the error. The user can open the
      model in the Bambu Studio desktop from the agent's page.
```

**How the agent uses it.** All containers of a pod share the network, so
the agent reaches the sidecar at `127.0.0.1`. It can't start a program in
another container. The image therefore contains a small HTTP service, here
on port 8090, that runs `bambu-studio --slice` and only accepts files
under `/workspace`. The skill is all the agent needs to know about it.

**The image.** The run script in Bambu Studio's own
[Docker guide](https://github.com/bambulab/BambuStudio/wiki/Docker-Run-Guide)
uses a privileged container, the host's network and the host's screen. The
example needs its own image, with a virtual screen and a web desktop that
run as a normal user. The Browser capability already works like that.

**Not in the example:** starting a print. Bambu Studio's command line has
no option for it, so the user does it in the desktop. Adding a tool for
that is the example for Ask helper (#1443).

## Decisions

| # | Question | Decision |
|---|---|---|
| D1 | What is in the first release? | Skills, environment, init containers, sidecars, volumes and web pages. Helm charts come later (#1442) |
| D2 | How does an agent use a capability? | Through the skill that comes with it. AgentHive adds nothing else to the agent's configuration |
| D3 | Who sees a sidecar's credential? | Only the sidecar, if the definition says so. See [Credentials](#credentials-for-a-sidecar) |
| D4 | Which Pod Security level? | `restricted` only. `baseline` comes later (#1441). `privileged` is never accepted |
| D5 | May a chart bring a `Role`, `RoleBinding` or `NetworkPolicy`? | No, when charts arrive. The definition declares the access instead (#1440). This changes the #191 design |
| D6 | Inline role rules? | Later (#1440), with the mechanism from #754 |
| D7 | What proves that it works? | The Bambu Studio example, slicing only |
| D8 | How do users learn to extend one? | From a guide (#1447), later also by asking Ask helper (#1443) |

Unchanged from #191: only admins create definitions, and owners pick from
the catalog. Charts will come from OCI registries only. Moving a
definition between installs is plain `kubectl get -o yaml` and
`kubectl apply`.

## Agreed proposals

### P1: ids of custom capabilities start with `custom-`

An agent stores its capabilities by id, so an id can't change later. If a
future AgentHive release ships its own `bambu-studio`, it would meet the
admin's capability of the same name. What happens then depends on the
kind:

- **A built-in extension:** the admin's definition would be kept, but shown
  as an edited built-in, with a **Reset to built-in** button that replaces
  it.
- **A core capability:** AgentHive would use its own and silently ignore
  the admin's definition.

With a reserved prefix this can't happen. The cost is a longer id in the
API and in `kubectl`. The UI adds the prefix itself and shows the display
name everywhere else.

**Not chosen:** free ids, and a check at every release. It relies on
people, and we can't know which ids admins have used.

### P2: a template blocks deleting a capability, like an agent does

Deleting a capability that agents use is refused with a list of them.
Agent Templates can name a capability too, and would stop working.
Deleting a credential already counts both, and only gives the number of
templates that the caller can't see. Capabilities do the same. With
`kubectl delete`, the object stays until nothing uses it.

### P3: AgentHive fills in the security settings of a sidecar

`restricted` needs the same settings on every container. Without them the
pod is refused. AgentHive adds what a custom definition leaves out:

```yaml
securityContext:
  runAsNonRoot: true
  runAsUser: 1000              # the agent's user, so both can write /workspace
  allowPrivilegeEscalation: false
  capabilities: { drop: [ALL] }
```

A definition can set another non-root user. A value that `restricted`
doesn't allow is an error, not silently corrected. Built-in definitions
set these fields already and don't change.

### P4: the owner picks a sidecar's credential in a capability setting

The definition declares a setting for the credential, and the sidecar
refers to it:

```yaml
settings:
  - { key: printer, type: credentialRefs, credentialType: env, label: Printer access, required: true }
agent:
  sidecars:
    - name: bambu-studio
      envFromCredential:
        - { setting: printer, keys: [PRINTER_ACCESS_CODE] }
```

This reuses the setting type that Docker build has for registry
credentials, so the choice is stored with the agent's other capability
settings. Two sidecars can use two credentials, and the label tells the
owner what each one is for.

**Not chosen:** the first sketch in #1445, which listed only the keys.
AgentHive would then need a second place to store the owner's choice.

### P5: the same credential on the agent and on a sidecar is allowed

An owner may attach a credential to the agent for another reason. The
dialog then says that the agent can read it. Refusing it would block valid
setups.

### P6: `agent.envFromCredential` is removed from the format

It has no effect today. `requires.envCredentialKeys` already covers a
credential that the agent itself needs, as in the Telegram capability.

### P7: the example lives in this repository, without a published image

`examples/custom-capabilities/bambu-studio/` holds the Dockerfile, the
HTTP service and the definition. Readers build the image, for example on
the **Images** page. AgentHive doesn't publish it, so the project doesn't
have to distribute and update Bambu Studio, which is under AGPL-3.0.

### P8: a volume without a size is scratch space

`volumes: [{ name: tmp }]` is refused today. It should give an empty
volume (an `emptyDir`) that lasts as long as the pod (#1451). Desktop
programs need it, for example for `/tmp` or `/dev/shm`.

```yaml
volumes:
  - { name: tmp }                                    # 10Gi limit
  - { name: cache, sizeLimit: 20Gi }                 # own limit
  - { name: shm, medium: Memory, sizeLimit: 1Gi }    # in memory, for /dev/shm
```

The default limit is 10 GiB, like the agent's temporary home folder. It
protects the node's disk and reserves nothing. Kubernetes evicts the whole
pod when a volume passes its limit: a persistent agent gets a new pod, and a
task fails. A volume in memory counts toward the container's memory limit,
and must set `sizeLimit` itself.

## Where things stand today

Checked against the code at `ee20e335`. Lines marked *tested* were
confirmed by rendering a sample definition.

| Part | Today |
|---|---|
| Definitions that AgentHive doesn't ship | Marked invalid: `CustomCapabilitiesNotEnabled` |
| API | Read, change and reset for built-in definitions. No create or delete |
| Dry run | Checks the schema only. It doesn't render anything |
| Sidecars, persistent volumes, web pages, environment, skills, egress | Work. The built-in capabilities use them |
| Sidecar access to the agent's Secrets and volumes | Refused, except `/workspace` *(tested)* |
| `agent.files` | Doesn't work: the ConfigMap gets the full path as key, which Kubernetes refuses *(tested)*, #1452 |
| `resources` of an init container | Ignored *(tested)*, #1450 |
| `resources` that can't be parsed | Ignored without an error, also for code-server and Web share *(tested)*, #1450 |
| `securityContext` that can't be parsed | Ignored. The pod is then refused, with a misleading message *(tested)*, #1450 |
| `volumes` without a size | Refused *(tested)*, #1451 |
| `envFromCredential` | No effect |
| `chart` | Only the chart built into AgentHive. `version`, `digest`, `credentialRef` and `readiness` have no effect, and `.secrets` is empty in the values |
| `agent.role.rules` | Refused |

## What the first release accepts

| Part of the definition | First release |
|---|---|
| Name, description, category, compatibility, requirements | Yes |
| `settings`, `fleetSettings` | Yes. `ui.component` is refused: only AgentHive ships such components |
| `secrets` | Yes, for the environment of the agent and the sidecars |
| `agent.env`, `agent.initContainers`, `agent.sidecars`, `agent.volumes` | Yes |
| `agent.files` | Yes, with `content`, once it's fixed (#1452). `secret` is refused |
| `agent.surfaces` (web pages), `agent.egress` | Yes |
| `skill` | Yes. Its name can't be used by another capability or a custom skill |
| `agent.podSecurity` | `restricted` or not set |
| `namespace`, `chart`, `agent.access`, `agent.role`, `agent.serviceAccountToken` | Refused until #1440 and #1442. Without a chart, a namespace has nothing in it |
| `backend` | Refused. It's reserved |

**Nothing is accepted and then ignored.** A field that has no effect is an
error that names the field. An admin otherwise finds out only when an
agent doesn't behave as defined.

## Dry run

The dry run renders the definition the way a real agent would be rendered,
without creating anything. It runs on request, before every save through
the API, and in the controller for objects applied with `kubectl`. It also
covers built-in definitions that an admin edits.

It uses a sample agent for each agent type and mode in `compatibility`,
with default settings and placeholder secrets, and checks in this order:

1. **Schema:** required fields, known types, unique names, and the table
   above.
2. **Templates:** every `{{ … }}` can be rendered. A reference to an unknown
   setting is an error.
3. **Names:** the id, the skill and the environment variables don't clash
   with AgentHive's own or with another capability.
4. **Pod:** the additions fit the agent's pod: volume mounts, references,
   resources and the Pod Security level.

Each error names the field and what to change, for example:

```json
{
  "valid": false,
  "problems": [
    { "check": "pod", "field": "agent.sidecars[0].securityContext.runAsUser",
      "message": "0 is root. Custom capabilities must run as a normal user." }
  ]
}
```

The `errors` list in today's response stays for existing clients.

**What it can't see:** whether the image exists, and whether its program
works as a normal user. That shows only when an agent starts. The agent
page must then name the capability and show the container's last log
lines, not only say that the pod isn't ready.

## API and kubectl

Admins only. API keys of agents can't use the routes that change
anything.

| Route | Change |
|---|---|
| `POST /api/capabilities` | New: create from `{ "id", "spec" }` |
| `POST /api/capabilities/validate` | New: dry run for a definition that isn't saved yet |
| `DELETE /api/capabilities/{id}` | New: `409` with the agents and templates that use it. Built-in ones can't be deleted |
| `PUT /api/capabilities/{id}` | Also custom ones. Runs the full dry run first |
| `GET /api/capabilities/{id}/definition` | Also custom ones |
| `GET /api/capabilities` | `source` is `custom` for these |

With `kubectl apply`, the result is in the object's `Valid` condition. An
invalid definition isn't offered to owners. Agents that already use it keep
running as they are, and can't be updated until it's fixed.

Changing a definition never touches a running agent. Its agents show
**Update available**, as for built-in capabilities.

Backups already include every `AgentCapability` object. A restore must
bring custom ones back before the agents that use them, which the current
order does.

## Credentials for a sidecar

See P4 for the format.

- AgentHive copies **only the listed keys** into a Secret of its own for
  this capability, outside the Helm release. Only the named container
  refers to it.
- The owner can pick credentials they may use themselves, checked by the
  server in the same way as for the agent's own credentials.
- A missing key is an error when the agent is saved, and names the key.
- A new value reaches the sidecar like it reaches an agent: the agent shows
  **Update available**, and needs the Update and a restart.
- The credential counts as in use, so it can't be deleted while an agent or
  a template refers to it.
- Init containers can use the field too.

## Security

**What a custom capability can do** is what an admin lets it do. It can't
change the agent's container, mount the agent's other volumes, or read the
agent's credentials or Kubernetes token. AgentHive checks this on every
render, not only in the dry run.

**Keeping a token out of the agent has limits,** and the guide must say so:

- The agent can ask the sidecar to **act** with the token. The service in
  the image decides what it offers.
- `/workspace` is shared. A sidecar that runs scripts from there, or writes
  logs there, gives the token away.
- The containers share the network. The agent can reach every port of the
  sidecar, also those without a password.

**Network access is shared too.** What `agent.egress` opens for the sidecar
is open for the agent. With the egress proxy (#1007), sidecars get the same
proxy variables as the agent.

**Images** are the admin's choice. AgentHive doesn't check where they come
from. A private image needs a fleet setting `image`, as in the example: that
is where an admin picks the pull credential today. The dry run should warn
when a sidecar's image is written into the definition instead.

## UI

**New capability** on the Harness page starts from a skill, a sidecar,
pasted YAML or a copy. Screens 08 to 14 of the
[#191 mockups](191/README.md) are the base. Updated mockups are part of
#1446 and need their own approval. They add the credential setting and the
problems next to their fields, and leave out the chart.

## Work plan

| Step | Issue | Release |
|---|---|---|
| 1. Fix `resources` and `securityContext` (#1450), scratch volumes (#1451) and `files` (#1452), and add the rendering dry run | #1444, #1450, #1451, #1452 | v0.11.2 |
| 2. Accept custom definitions: the limits above, create and delete, `kubectl` | #1444 | v0.11.2 |
| 3. Credentials for a sidecar | #1445 | v0.11.2 |
| 4. Mockups, then the UI | #1446 | v0.11.2 |
| 5. Guide and the Bambu Studio example | #1447 | v0.11.2 |
| Network access and role rules in a capability's own namespace | #1440 | Later |
| `baseline` | #1441 | Later |
| Helm charts | #1442 | Later |
| Ask helper | #1443 | Later |

Steps 3 and 4 can run in parallel after step 2. Each step updates the docs
it touches. Custom capabilities stay refused until step 2 is merged, so a
release between the steps is safe.

## Alternatives considered

- **Everything in one release, charts included.** Charts need the most new
  code and carry the most risk, and the example doesn't need them.
- **Letting the agent run programs in the sidecar directly,** with a command
  that AgentHive puts in the agent's container. It would save the small HTTP
  service, but AgentHive would need a helper inside images it doesn't
  control. It can be added later without changing the format.
- **Installing the tool in the agent's toolbox image instead.** This works
  today for command-line tools and stays the simplest way for them. It
  doesn't fit a desktop program, or a token the agent shouldn't see.
- **Running the tool in its own namespace.** It then can't share
  `/workspace` with the agent.
- **Checking images in the dry run** by reading their configuration from the
  registry. It would catch images that start as root, but not programs that
  fail later, and it needs registry access and credentials. It can be added
  later.
