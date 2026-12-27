# "agent-tools" -- not a runnable image. Its filesystem gets copied into
# every agent pod by an init container (see charts/opencode-instance's
# agent-tools-copy initContainer), so the actual agent container can be
# the *unmodified upstream vendor image* (ghcr.io/anomalyco/opencode,
# node:22-alpine) instead of a custom-built wrapper around it. This image
# is the thing that used to be baked into agents/claude/Dockerfile and
# opencode-docker/Dockerfile's `apk add` lines -- see those files' own
# comments for per-tool rationale, preserved here where it still applies.
#
# Two different techniques, because "copy some files into another
# container's filesystem" only works for binaries with no *other*
# dependency on the image they end up living in:
#
#   - Statically-linked Go binaries (kubectl, helm, crane, buildctl) have
#     no shared-library dependencies at all -- plain file copies are
#     enough. Landed in /opt/agent-tools/bin.
#
#   - Everything apk-installed (git, curl, bash, jq, python3, ...) is
#     dynamically linked against musl and a handful of other shared
#     libraries. Installed into an *alternate apk root*
#     (`apk --root /opt/agent-tools-root`) instead of this image's real
#     root, so the whole dependency closure -- binaries *and* their .so
#     files -- land together under one directory that can be copied
#     wholesale. This is only safe because the vendor images this gets
#     copied into are confirmed to be the same Alpine 3.24.x branch (same
#     musl ABI, same library sonames) -- pin this image's own `FROM` to
#     match if that ever changes.
#
# The Claude Code and Codex CLIs are NOT in this image (issue #161): they
# ship in agent-runtime (agents/agent-runtime), mounted into every pod
# and first on PATH, so copies here were ~750 MB nothing used. An
# AgentHive older than v0.4.0 (no agent-runtime) needs an agent-tools
# release from before this change.
FROM alpine:3.24 AS fetch-static
RUN apk add --no-cache curl
RUN set -eux; \
    mkdir -p /opt/agent-tools/bin; \
    KUBECTL_VERSION="$(curl -fsSL https://dl.k8s.io/release/stable.txt)"; \
    curl -fsSL -o /opt/agent-tools/bin/kubectl \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl"; \
    chmod +x /opt/agent-tools/bin/kubectl; \
    /opt/agent-tools/bin/kubectl version --client

RUN set -eux; \
    HELM_VERSION="$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/helm/helm/releases/latest | sed 's#.*/##')"; \
    curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz" \
        | tar -xz -C /tmp linux-amd64/helm; \
    mv /tmp/linux-amd64/helm /opt/agent-tools/bin/helm; \
    /opt/agent-tools/bin/helm version

RUN set -eux; \
    CRANE_VERSION="$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/google/go-containerregistry/releases/latest | sed 's#.*/##')"; \
    curl -fsSL "https://github.com/google/go-containerregistry/releases/download/${CRANE_VERSION}/go-containerregistry_Linux_x86_64.tar.gz" \
        | tar -xz -C /opt/agent-tools/bin crane; \
    /opt/agent-tools/bin/crane version

RUN set -eux; \
    BUILDKIT_VERSION="$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/moby/buildkit/releases/latest | sed 's#.*/##')"; \
    curl -fsSL "https://github.com/moby/buildkit/releases/download/${BUILDKIT_VERSION}/buildkit-${BUILDKIT_VERSION}.linux-amd64.tar.gz" \
        | tar -xz -C /opt/agent-tools/bin --strip-components=1 bin/buildctl; \
    /opt/agent-tools/bin/buildctl --version

# A tiny stub -- the vendor opencode image has no `xdg-open`, and
# `opencode serve` otherwise spams the log with an ENOENT trying to launch
# one. Same fix opencode-docker's own Dockerfile already carried.
RUN printf '#!/bin/sh\nexit 0\n' > /opt/agent-tools/bin/xdg-open \
    && chmod +x /opt/agent-tools/bin/xdg-open

# apk's own alternate-root install -- needs the real root's signing keys
# and repo list copied in first, or it fetches an index it then can't
# trust and silently finds zero packages.
FROM alpine:3.24 AS fetch-apkroot
RUN mkdir -p /opt/agent-tools-root/etc/apk \
    && cp -r /etc/apk/repositories /etc/apk/keys /opt/agent-tools-root/etc/apk/ \
    && apk add --no-cache --root /opt/agent-tools-root --initdb \
        tini \
        su-exec \
        shadow \
        git \
        openssh-client \
        curl \
        bash \
        ca-certificates \
        jq \
        tzdata \
        python3 \
        py3-yaml \
        skopeo \
        github-cli \
        go \
        golangci-lint \
        build-base \
        ncurses \
        ncurses-terminfo \
        nodejs \
        npm \
        tmux \
        ttyd \
        vim \
        less \
        lsof
# Remove the root-only lib/apk/exec directory left by apk --initdb; it
# has mode 0700 owned by root and causes cp -R / tar to fail as UID 1000.
RUN rm -rf /opt/agent-tools-root/lib/apk/exec
# apk writes *absolute* symlinks into the alternate root
# (usr/bin/go -> /usr/lib/go/bin/go). Once the tree is copied/mounted
# under /opt/agent-tools/root (or /mnt/agent-tools-image/...) those
# targets don't exist in the vendor image, so the links dangle (issue
# #55). Rewrite every absolute link whose target exists *inside* the
# root into an equivalent relative one, so it resolves under any prefix.
RUN set -eu; \
    cd /opt/agent-tools-root; \
    find . -type l | while IFS= read -r link; do \
        target="$(readlink "$link")"; \
        case "$target" in /*) ;; *) continue ;; esac; \
        [ -e ".$target" ] || [ -L ".$target" ] || continue; \
        dir="$(dirname "${link#./}")"; \
        up=""; \
        if [ "$dir" != "." ]; then \
            up="$(echo "$dir" | sed 's#[^/][^/]*#..#g')/"; \
        fi; \
        ln -sfn "${up}${target#/}" "$link"; \
    done; \
    test "$(readlink usr/bin/go)" = "../../usr/lib/go/bin/go"; \
    test -x usr/bin/go && test -x usr/bin/gofmt; \
    find . -type l | while IFS= read -r link; do \
        target="$(readlink "$link")"; \
        case "$target" in /*) if [ -e ".$target" ]; then echo "absolute in-root symlink left: $link -> $target"; exit 1; fi ;; esac; \
    done
# Alpine's nodejs links the shared system ICU, which looks for its data
# file only in the compiled-in /usr/share/icu/<ver> -- absent in the
# vendor image, so Intl aborts and `npm install` fails with "Icu error"
# (issue #61). The chart points ICU_DATA at this version-independent
# `current` link so it never has to know the ICU version.
RUN set -eu; \
    cd /opt/agent-tools-root/usr/share/icu; \
    test "$(ls | wc -l)" -eq 1; \
    ln -s "$(ls)" current; \
    ls current/icudt*.dat
# apk --initdb's alpine-baselayout pulls in a handful of device special
# files here (null/zero/random/urandom/console) as part of a normal
# minimal root skeleton -- never actually used by anything this image's
# tools do (every pod already has its own real /dev from the container
# runtime, regardless of what's copied in here), but copying this tree
# into the shared emptyDir (see templates/statefulset.yaml's
# agent-tools-copy initContainer, `cp -a`) tries to recreate them via
# mknod. Confirmed the hard way: fails outright under a RuntimeClass like
# gVisor (`runsc`), which doesn't allow mknod for a sandboxed container
# (`cp: can't create '.../dev/null': Operation not permitted`) -- a real
# VM-backed runtime like Kata, or plain runc, doesn't block it, so this
# only ever showed up once gVisor support was being added. Deleting them
# at build time instead of special-casing the copy command means one
# image works under every runtime, not a gVisor-specific variant.
RUN rm -rf /opt/agent-tools-root/dev
# The real lsof, not BusyBox's: that one ignores its options and lists every
# process, so `kill $(lsof -ti:PORT)` would kill the agent itself (#1225).
RUN set -eu; \
    R=/opt/agent-tools-root; \
    test -f "$R/usr/bin/lsof"; \
    test ! -L "$R/usr/bin/lsof"; \
    LD_LIBRARY_PATH="$R/usr/lib:$R/lib" "$R/usr/bin/lsof" -v 2>&1 | grep -q 'revision: 4'

# Not `FROM scratch`: the init container that runs this image needs its
# own `sh`/`cp` to actually perform the copy into the shared emptyDir
# (confirmed the hard way -- a scratch final stage here means
# `exec: "sh": executable file not found in $PATH` the moment the init
# container tries to start). A plain small Alpine base is enough.
FROM alpine:3.24
# GNU tar as "gtar": its checkpoints let the toolbox-copy init container flush
# in steps. "tar" must stay BusyBox: GNU tar can't unpack into the root-owned
# volume as UID 1000, and agents on an older chart unpack with "tar".
RUN apk add --no-cache tar && mv "$(command -v tar)" /usr/local/bin/gtar \
    && ln -sf /bin/busybox /bin/tar && tar --help 2>&1 | grep -q BusyBox
LABEL org.opencontainers.image.licenses="Apache-2.0"
COPY --from=fetch-static /opt/agent-tools /opt/agent-tools
COPY --from=fetch-apkroot /opt/agent-tools-root /opt/agent-tools-root
