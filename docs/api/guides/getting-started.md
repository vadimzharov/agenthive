# Getting started

AgentHive runs coding agents as isolated instances. This guide gets an API
client authenticated, makes two first requests, and points to the UI and API
reference for the next steps.

## Authenticate your client

In `auth.mode=local`, `auth.mode=oidc` or `auth.mode=proxy`, a signed-in user
can create a personal API key from the **API keys** page. Choose `full` or `read-only`;
the key value is shown only once, so copy it to a secure secret store when it
is created. A `full` key has the owner's rights, including allowed write
operations. A `read-only` key can call only the explicitly allowlisted GET
routes, including the version and instance-list requests below; it cannot
create instances or call preflight. See [API keys in the REST API reference](../index.md)
for the full scope and route details.

Set the base URL and provide the key to curl through an environment variable
populated by your secret manager or secure shell mechanism. These examples
contain placeholders only; do not paste a real key into a command, shell
history, or URL.

```sh
export AH=https://agenthive.example.com
# Set AH_TOKEN securely to the key value, e.g. from your secret manager.
```

The bearer header is `Authorization: Bearer $AH_TOKEN`. For example, check the
server version:

```sh
curl -sS "$AH/api/version" \
  -H "Authorization: Bearer $AH_TOKEN"
```

Then list instances visible to the key owner:

```sh
curl -sS "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN"
```

Non-admin callers automatically see only their own instances. The optional
`owner` query filter is admin-only; do not add it when listing your own
instances.

In `auth.mode=none`, API keys are disabled. Requests need no authentication
header and have admin access, so anyone who can reach the service can
administer it; use this mode only in a suitably restricted environment. In
proxy mode, a browser sign-in does not automatically authenticate a separate
API client: the client must use the identity path configured by the
administrator's trusted proxy setup. Do not guess or forward identity headers
yourself. See [Install AgentHive](../../admin/install.md) and [Sign-in setup](../../admin/sign-in.md).

## Call the API from an agent

An agent can call AgentHive through its in-cluster Kubernetes Service address. Use the
CA file mounted into the agent and replace `<agenthive-namespace>` with the
namespace where AgentHive is installed:

```sh
curl --cacert "$AGENTHIVE_CA_FILE" \
  "https://agenthive.<agenthive-namespace>.svc/api/version"
```

This CA file is provided when internal TLS is enabled; it is not installed in
the agent's system trust store.

## Make a first change

Use a `full` API key for create and preflight requests. This request checks the
same body as create without changing the cluster:

```sh
curl -sS -X POST "$AH/api/instances/check" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"demo-agent","agentType":"claude"}'
```

The preflight route requires full-key authorization when using an API key.
With `auth.mode=none`, omit the authorization header; with proxy auth, call it
through the configured proxy identity path. A read-only key receives a
forbidden response. On success, create using the request shape in the
[REST API reference](../index.md). Create normally returns
`202 Accepted` while the controller applies the instance; add `?wait=true` to
wait for completion. Follow the returned request ID as described in
[following a change](../index.md).

## Use the UI and continue

In **Agents**, choose **New instance** and follow the dialog to create an
instance. The dialog checks fast validation errors before it closes. See
[Create and edit an agent](../../use/create-edit-agent.md) for the dialog options.

- **Credentials** and **Repositories** are separate navigation pages. Secret
  values are write-only after saving.
- **Settings** contains shared configuration. **Harness** contains capability
  definitions and fleet-wide defaults for administrators.
- **Docs** includes the [Use AgentHive](../../use/index.md) guides,
  [REST API reference](../index.md), and [API client conventions](conventions.md).

Instance names are not Kubernetes namespace names. Use the generated instance
ID shown by AgentHive when working with API routes or cluster resources. A
non-admin user can access only their own instances; admins can access all
instances.

## Next steps

- [API client conventions](conventions.md)
- [REST API reference](../index.md)
- [Create and edit an agent](../../use/create-edit-agent.md)
- [Security model](../../concepts/security-model.md)
- [Local coding agent guide](../../use/local-coding-agent.md): drive AgentHive
  from a coding agent on your own machine with a personal API key
