# "agent-runtime" -- the minimal, always-attached part of every agent pod
# (issue #102). Not a runnable image: an agent-runtime-copy initContainer
# copies /opt/agent-runtime into an emptyDir (or the kubelet mounts the
# image as an image volume), exactly like agent-tools. Unlike agent-tools,
# every pod gets this one, whether or not it has a toolbox at all.
#
# It is the ONLY source of what a pod needs to boot and serve its
# terminal, so an instance works with no toolbox, with ours, or with a
# user-built toolbox that has none of these:
#   - tini (PID 1, static), su-exec (the entrypoints' root -> agent-user
#     drop)
#   - tmux, ttyd, ncurses terminfo (the claude/codex UI, opencode's
#     optional terminal)
#   - procps-ng ps: Codex CLI (0.169+) records its app-server's start time
#     with `ps -o lstart=`, which busybox ps doesn't support -- without it
#     `codex` exits at once
#   - ca-certificates
#   - the Claude Code and Codex CLIs (claude/codex run on plain
#     node:22-alpine; opencode's vendor image ships its own binary)
# Deliberately NOT included: git, openssh-client, curl, compilers,
# package managers, kubectl/helm/buildctl/crane -- those are the toolbox's
# job.
#
# Layout (the chart mounts this at /opt/agent-runtime, or
# /mnt/agent-runtime-image/opt/agent-runtime as an image volume):
#   bin/         what the chart puts first on PATH: tini, and wrappers for
#                su-exec/tmux/ttyd/ps, plus an xdg-open stub
#   root/        an apk alternate root holding those binaries and their
#                whole shared-library closure (musl included)
#   claude-cli/  codex-cli/   npm installs of the agent CLIs
#
# Library isolation: the wrappers in bin/ start each binary through
# root/'s own musl loader with --library-path pointing at root/ only, so
# the pod-wide LD_LIBRARY_PATH (the toolbox's, when there is one) never
# decides which libraries they link -- a toolbox with different library
# versions, or none, can't break the terminal. One exception needs the env
# var itself: ttyd's libwebsockets dlopen()s its event-loop plugin
# (libwebsockets-evlib_uv.so), and --library-path doesn't cover that
# lookup ("lws_create_context: failed to load evlib_uv" -- found on k8s03
# with the toolbox off, where only a toolbox's LD_LIBRARY_PATH had been
# masking it). So the ttyd wrapper points LD_LIBRARY_PATH at the runtime,
# after stashing the pod's own value in AGENT_RUNTIME_OUTER_LDLP; every
# wrapper restores that stashed value first, so the tmux ttyd spawns -- and
# the agent shell inside it -- gets the pod's LD_LIBRARY_PATH back, never
# the runtime's.
FROM alpine:3.24 AS build
RUN mkdir -p /opt/agent-runtime/root/etc/apk \
    && cp -r /etc/apk/repositories /etc/apk/keys /opt/agent-runtime/root/etc/apk/ \
    && apk add --no-cache --root /opt/agent-runtime/root --initdb \
        tini-static \
        su-exec \
        tmux \
        ttyd \
        ncurses-terminfo \
        ca-certificates \
        procps-ng
# Remove the root-only lib/apk/exec directory left by apk --initdb; it
# has mode 0700 owned by root and causes cp -R / tar to fail as UID 1000.
RUN rm -rf /opt/agent-runtime/root/lib/apk/exec
# Same absolute-symlink rewrite as agent-tools (issue #55): apk writes
# absolute links into the alternate root, which dangle once the tree is
# mounted under a prefix.
RUN set -eu; \
    cd /opt/agent-runtime/root; \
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
    find . -type l | while IFS= read -r link; do \
        target="$(readlink "$link")"; \
        case "$target" in /*) if [ -e ".$target" ]; then echo "absolute in-root symlink left: $link -> $target"; exit 1; fi ;; esac; \
    done
# Same reason as agent-tools: device nodes from alpine-baselayout break
# the initContainer's `cp -a` under gVisor.
RUN rm -rf /opt/agent-runtime/root/dev
# bin/: static tini as-is; everything dynamically linked gets a wrapper
# that locates root/ relative to itself (so it works under any mount
# prefix) and runs the real binary through root/'s own loader.
RUN set -eu; \
    R=/opt/agent-runtime/root; B=/opt/agent-runtime/bin; mkdir -p "$B"; \
    cp "$R/sbin/tini-static" "$B/tini"; \
    for tool in su-exec tmux ttyd ps; do \
        real=""; \
        for d in usr/bin bin sbin usr/sbin; do \
            if [ -e "$R/$d/$tool" ] && ! [ -L "$R/$d/$tool" ]; then real="$d/$tool"; break; fi; \
        done; \
        [ -n "$real" ] || { echo "no real $tool binary in the runtime root"; exit 1; }; \
        { \
            echo '#!/bin/sh'; \
            echo '# agent-runtime wrapper (see agents/agent-runtime/Dockerfile): run with'; \
            echo '# the runtime'"'"'s own loader and libraries, never the toolbox'"'"'s.'; \
            echo 'r="${0%/*}/../root"'; \
            echo 'if [ -n "${AGENT_RUNTIME_OUTER_LDLP+x}" ]; then'; \
            echo '    if [ -n "$AGENT_RUNTIME_OUTER_LDLP" ]; then export LD_LIBRARY_PATH="$AGENT_RUNTIME_OUTER_LDLP"; else unset LD_LIBRARY_PATH; fi'; \
            echo '    unset AGENT_RUNTIME_OUTER_LDLP'; \
            echo 'fi'; \
            if [ "$tool" = ttyd ]; then \
                echo 'export AGENT_RUNTIME_OUTER_LDLP="${LD_LIBRARY_PATH-}"'; \
                echo 'export LD_LIBRARY_PATH="$r/lib:$r/usr/lib"'; \
            fi; \
            echo "exec \"\$r/lib/ld-musl-x86_64.so.1\" --library-path \"\$r/lib:\$r/usr/lib\" \"\$r/$real\" \"\$@\""; \
        } > "$B/$tool"; \
        chmod +x "$B/$tool"; \
    done; \
    printf '#!/bin/sh\nexit 0\n' > "$B/xdg-open"; chmod +x "$B/xdg-open"; \
    test -e "$R/usr/share/terminfo/x/xterm-256color" || test -e "$R/etc/terminfo/x/xterm-256color"; \
    test -e "$R/usr/share/terminfo/t/tmux-256color" || test -e "$R/etc/terminfo/t/tmux-256color"; \
    ! test -e "$R/usr/bin/git"; ! test -e "$R/usr/bin/ssh"

# The agent CLIs -- the only copy any pod uses (agent-tools stopped
# shipping its own in #161). Installed under node:22-alpine, the image
# claude/codex agents actually run on, so any native addon's ABI matches.
FROM node:22-alpine AS fetch-claude-cli
RUN npm install -g --prefix /opt/agent-runtime/claude-cli @anthropic-ai/claude-code

FROM node:22-alpine AS fetch-codex-cli
RUN npm install -g --prefix /opt/agent-runtime/codex-cli @openai/codex

# Prove the isolation at build time: a bare busybox (musl) image with
# none of these binaries, and a deliberately poisoned LD_LIBRARY_PATH.
FROM busybox:musl AS verify
COPY --from=build /opt/agent-runtime /mnt/x/opt/agent-runtime
RUN set -eu; B=/mnt/x/opt/agent-runtime/bin; \
    export LD_LIBRARY_PATH=/nonexistent:/also-missing; \
    "$B/tini" --version; \
    "$B/tmux" -V; \
    "$B/ttyd" --version; \
    ( "$B/ttyd" -p 7999 sleep 30 >/tmp/ttyd.log 2>&1 & ); sleep 2; \
    if ! wget -q -O /tmp/page http://127.0.0.1:7999/; then cat /tmp/ttyd.log; exit 1; fi; \
    grep -qi "ttyd" /tmp/page; \
    "$B/ps" -o lstart= -p 1; \
    "$B/su-exec" nobody true; \
    touch /verified

# Not scratch: the copy initContainer needs sh/cp.
FROM alpine:3.24
# GNU tar as "gtar": its checkpoints let the runtime-copy init container flush
# in steps. "tar" must stay BusyBox: GNU tar can't unpack into the root-owned
# volume as UID 1000, and agents on an older chart unpack with "tar".
RUN apk add --no-cache tar && mv "$(command -v tar)" /usr/local/bin/gtar \
    && ln -sf /bin/busybox /bin/tar && tar --help 2>&1 | grep -q BusyBox
LABEL org.opencontainers.image.licenses="Apache-2.0"
COPY --from=verify /verified /tmp/.agent-runtime-verified
COPY --from=build /opt/agent-runtime /opt/agent-runtime
COPY --from=fetch-claude-cli /opt/agent-runtime/claude-cli /opt/agent-runtime/claude-cli
COPY --from=fetch-codex-cli /opt/agent-runtime/codex-cli /opt/agent-runtime/codex-cli
