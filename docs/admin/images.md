# The Images page

The **Images** page is for building your own toolbox or agent images inside
the cluster and pushing them to a registry you control. A toolbox image adds
tools to agents without rebuilding their agent image. The page has three
tabs: **Recipes**, **Builds**, and **Build target**.

## Set the build target

Open **Build target** and enter a **Registry prefix**, such as
`registry.example.com/team/project`. Each recipe adds its repository name to
this prefix. Choose a **Push credential** for a registry account that can
push to the project, then use **Check access** to check that AgentHive can
reach it and has push access. Use **New credential** to create a registry
credential if needed. Save the target when it is ready.

Builds run in the `agenthive-builds` namespace on the architecture reported
on this tab. The build needs internet access to download base images and
packages. Kubernetes Jobs and their logs are kept for 24 hours. Build history
records are kept separately, up to the last 50 builds.

![The Build target tab with a registry prefix, a push credential and the Check access button](../images/images-build-target.png)

## Create and edit recipes

The **Recipes** tab includes two built-in recipes:

- **Extend the default toolbox** starts from the built-in toolbox and shows
  how to add tools while preserving its layout.
- **Full agent-tools Dockerfile** builds the toolbox from its own Dockerfile.

![The Recipes tab listing an edited built-in recipe and the full agent-tools recipe](../images/images-recipes.png)

Select **New recipe** to start from either built-in recipe, copy an existing
recipe, or start with an empty Dockerfile. Give the recipe a name and
repository. The repository is appended to the build target's registry prefix.

The editor marks changed Dockerfile lines. Use **Save** to save the recipe,
**Discard** to restore the last saved version, or **Save and build** to save
and start a build. An edited built-in recipe also has **Reset to default**.
The side panel lets you set its description, repository, and **Base toolbox**:

- **Built-in toolbox (default)** uses the default toolbox image set on
  **Harness → Toolbox**.
- **Toolbox catalog entry** uses a selected toolbox image. If it was built
  by this recipe, each new build stacks on the previous image.
- **Another image** uses an image reference you provide, with an optional
  **Pull credential** for a private registry.
- **None: the Dockerfile has its own FROM** leaves base-image selection to
  the Dockerfile.

Choose **Minimal** or **Kubernetes** as the **Base toolbox** when you want
to build a smaller custom toolbox from one of those command sets. Add only
the extra commands your agents need. Choose **Developer** when the recipe
needs the full development toolbox as its starting point.

![The recipe editor with a changed Dockerfile line marked in green and the base toolbox panel](../images/images-recipe-editor.png)

### Ask about a recipe or failed build

When an administrator has selected a helper in **Settings → Ask helper**, the
recipe editor and failed build page show **Ask helper**. Choose a suggested
question or write your own. The helper sees the current recipe name and
Dockerfile, or the failed build's error and Dockerfile. **Show what is sent**
lists the exact text, and the Dockerfile can be left out. Long Dockerfiles and
errors are shortened to fit.

Closing the panel keeps the question and answer available when you reopen it
in the same tab. A failed request leaves your question in the box. A helper
answer is Markdown text; only links to this AgentHive installation's docs are
clickable. Review its suggestions before using them.

**Questions aren't private.** The helper's owner and admins can read them. Do
not include passwords, keys or other secrets. Answers use the helper agent's
model and credential, so provider charges may apply. The model and its current
load determine how quickly it answers. See [Ask helper settings](settings.md#ask-helper).

### Put toolbox files where agents can use them

AgentHive copies the toolbox image's `/opt/agent-tools` and
`/opt/agent-tools-root` trees into the agent pod. Put standalone tools in
`/opt/agent-tools/bin`. Install Alpine packages into the toolbox root with
`apk add --no-cache --root /opt/agent-tools-root`; a plain `apk add` writes
into the build image's root filesystem, which is not copied into the agent.

For example, to add the PostgreSQL client to the default toolbox, use:

```dockerfile
ARG TOOLBOX_IMAGE
FROM ${TOOLBOX_IMAGE}

RUN apk add --no-cache --root /opt/agent-tools-root postgresql-client \
    && rm -rf /opt/agent-tools-root/dev
```

Builds target the nodes' architecture only. The **Extend the default
toolbox** seed includes these layout rules as a starting point.

### Check whether a tool has an Alpine package

Search in the Alpine version that the toolbox image uses, currently 3.24:

```sh
docker run --rm alpine:3.24 apk search <tool-name>
```

No output means that there is no package with that name. You can also search
the [Alpine packages website](https://pkgs.alpinelinux.org/packages).

### Add a tool without an Alpine package

If the project publishes a statically linked binary, as many Go and Rust
tools do, download it into `/opt/agent-tools/bin`. For example, Terraform has
no Alpine package:

```dockerfile
ARG TOOLBOX_IMAGE
FROM ${TOOLBOX_IMAGE}

RUN apk add --no-cache curl unzip && \
    curl -fsSL https://releases.hashicorp.com/terraform/1.10.5/terraform_1.10.5_linux_amd64.zip \
        -o /tmp/terraform.zip && \
    unzip -o /tmp/terraform.zip -d /opt/agent-tools/bin/ && \
    chmod +x /opt/agent-tools/bin/terraform && \
    rm /tmp/terraform.zip && \
    /opt/agent-tools/bin/terraform version
```

### Add a Python tool

A Python tool needs a virtual environment in the toolbox root. Create it
under `/opt/agent-tools/root`, the path that the files have in the agent,
because a virtual environment stores its own path. The base toolbox must
include Python, as the default one does. For example, to add the Azure CLI:

```dockerfile
ARG TOOLBOX_IMAGE
FROM ${TOOLBOX_IMAGE}

# Build at the path the files have in the agent, so the paths inside match.
RUN ln -s /opt/agent-tools-root /opt/agent-tools/root \
    && export LD_LIBRARY_PATH=/opt/agent-tools/root/lib:/opt/agent-tools/root/usr/lib \
    && /opt/agent-tools/root/usr/bin/python3 -m venv /opt/agent-tools/root/opt/azure-cli \
    && /opt/agent-tools/root/opt/azure-cli/bin/pip install --no-cache-dir azure-cli \
    && ln -s ../root/opt/azure-cli/bin/az /opt/agent-tools/bin/az \
    && /opt/agent-tools/bin/az version \
    && rm /opt/agent-tools/root
```

Agents already have the library path set, so `az` works there without further
setup. The Azure CLI adds about 750 MB, which AgentHive copies into every
agent pod that uses this toolbox.

### Tools that don't fit in a toolbox image

The built-in agent images and the toolbox are based on Alpine Linux, which
uses the musl C library. A dynamically linked binary built for glibc, such as
one from a Debian or Ubuntu package, doesn't run there. Look for a static or
musl build. If there is none, use a custom agent image that has the tool.

## Start and follow builds

Select **Build** beside a recipe to open the Build dialog. Set the **Tag**
for the image and review its target reference, architecture, and internet
access requirement, then choose **Start build**. The default tag is based on
the recipe name and current date and time. Only one build of a recipe can run
at a time.

The **Builds** tab lists recent builds by recipe, tag, status, starter, start
time, and duration. Open a row to see its build page, with the current status
and streamed **Build logs**. The page retries when logs are not ready yet or
the stream disconnects, and replaces its display with the complete log when
it reconnects. Logs are available while the build's Kubernetes Job is kept
for 24 hours. While it is running, **Cancel build** stops it.
After it finishes, choose **Build again** to repeat it or **Open recipe** to
edit the Dockerfile. When a failure identifies a Dockerfile line, **Open
recipe** jumps to that line.

![A finished build page with the tag and digest references, its actions, and the build logs](../images/images-build-page.png)

After a successful build, the page shows the image reference by tag and by
digest, each with a copy action. **Add to toolbox images** adds the built
image for agents created later. The Builds list offers the same action on
each succeeded build and marks builds already in the catalog. Names are
prefilled from the recipe and tag, with a suffix when needed to keep them
unique. It does not change the default toolbox or
agents that already exist. To use it, select its catalog entry on the
Toolbox row when creating an agent.

## Agent images

The Recipes tab includes image recipes for Claude Code, Codex CLI, and pi.
Each build takes its package, pinned version, integrity, script setting, and
Node.js base image from that agent definition, then checks the npm package
integrity before installing it. A successful build records
its definition and CLI version. Choose **Use for <agent>** on the build page
to set that build as the definition's image override. The image reference is
pinned by digest. If the definition's pinned version changes, build and apply
a new image; a version warning identifies a mismatch.

An override replaces npm installation at agent startup: the CLI comes from
the image and is available on the agent's PATH. The rest of the definition,
including setup commands, still applies. Remove the override from the
definition view in **Harness** to return to npm installation. A private image
can use a pull-only registry credential.

Use a **pull-only** registry credential for a private image. AgentHive copies
the selected pull credential into every agent namespace that uses the image,
so it should not have permission to push. See [Registry pull credentials on
the Harness page](harness-page.md#toolbox) for how pull credentials are
managed.

## Limits and troubleshooting

- Builds need outbound internet access to download their base images and
  packages. Check cluster egress if a build cannot reach a registry or
  package source.
- Only one build per recipe can run at a time. Wait for it to finish or cancel
  it before starting another.
- If an agent cannot pull a private toolbox image, its pod can show
  `ImagePullBackOff`. Add or correct the image's pull credential in the
  toolbox catalog, then update the agent to apply the change.
- A build that fails at the `FROM` line may not have permission to pull its
  base image. Set a **Pull credential** for **Another image**, or select a
  catalog entry that has a pull credential.
