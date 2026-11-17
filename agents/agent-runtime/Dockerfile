# "agent-runtime" -- the minimal counterpart of agents/agent-tools (issue
# #102). Not a runnable image either: it fills an agent pod's agent-tools
# volume exactly the way agent-tools does (the agent-tools-copy
# initContainer, or an image volume), for instances whose full toolbox is
# turned off. Same internal layout as agent-tools on purpose --
# /opt/agent-tools (CLIs, stubs) and /opt/agent-tools-root (an apk
# alternate root) -- so the chart's PATH/LD_LIBRARY_PATH/TERMINFO_DIRS and
# the `tini` command path work unchanged with either image; see
# charts/agenthive-instance's agenthive-instance.agentToolsImage helper.
#
# Contents are only what an agent pod needs to boot and serve its
# terminal, plus the agent CLI itself:
#   - tini (PID 1), su-exec (the entrypoints' root -> agent-user drop)
#   - tmux, ttyd, ncurses terminfo (the claude/codex UI, opencode's
#     optional terminal)
#   - ca-certificates
#   - procps-ng: Codex CLI (0.169+) starts its background app-server and
#     records its start time with `ps -o lstart=`, which busybox ps
#     doesn't support -- without it `codex` exits at once ("failed to read
#     start time for pid-managed app server")
#   - the Claude Code and Codex CLIs (claude/codex run on plain
#     node:22-alpine; opencode's vendor image ships its own binary)
# Deliberately NOT included: git, openssh-client, curl, compilers,
# package managers, kubectl/helm/buildctl/crane. The point of this image is
# that the agent can chat and edit files in /workspace and nothing more;
# AgentHive refuses repo clones, SSH credentials and the tool-driven
# capabilities for such an instance (internal/instances/toolbox.go).
#
# Same Alpine branch as agent-tools and the vendor images (see that
# Dockerfile's header for why the musl ABI has to line up).
FROM alpine:3.24 AS fetch-apkroot
RUN mkdir -p /opt/agent-tools-root/etc/apk \
    && cp -r /etc/apk/repositories /etc/apk/keys /opt/agent-tools-root/etc/apk/ \
    && apk add --no-cache --root /opt/agent-tools-root --initdb \
        tini \
        su-exec \
        tmux \
        ttyd \
        ncurses-terminfo \
        ca-certificates \
        procps-ng
# Same absolute-symlink rewrite as agent-tools (issue #55): apk writes
# absolute links into the alternate root, which dangle once the tree is
# mounted under a prefix.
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
    find . -type l | while IFS= read -r link; do \
        target="$(readlink "$link")"; \
        case "$target" in /*) if [ -e ".$target" ]; then echo "absolute in-root symlink left: $link -> $target"; exit 1; fi ;; esac; \
    done
# Same reason as agent-tools: device nodes from alpine-baselayout break
# the initContainer's `cp -a` under gVisor.
RUN rm -rf /opt/agent-tools-root/dev
# The chart's `command` runs $toolsRoot/sbin/tini; the terminal needs a
# terminfo entry for ttyd's xterm-256color and tmux's own TERM. And the
# point of the image: no git, no ssh.
RUN set -eu; \
    cd /opt/agent-tools-root; \
    test -x sbin/tini; \
    test -x sbin/su-exec || test -x usr/bin/su-exec || test -x bin/su-exec; \
    test -x usr/bin/tmux; test -x usr/bin/ttyd; \
    ps_bin="$(ls bin/ps usr/bin/ps 2>/dev/null | head -1)"; test -n "$ps_bin" && ! test -L "$ps_bin"; \
    test -e usr/share/terminfo/x/xterm-256color || test -e etc/terminfo/x/xterm-256color; \
    test -e usr/share/terminfo/t/tmux-256color || test -e etc/terminfo/t/tmux-256color; \
    ! test -e usr/bin/git; ! test -e usr/bin/ssh

# Same xdg-open stub as agent-tools -- `opencode web` spams ENOENT
# without one.
FROM alpine:3.24 AS stubs
RUN mkdir -p /opt/agent-tools/bin \
    && printf '#!/bin/sh\nexit 0\n' > /opt/agent-tools/bin/xdg-open \
    && chmod +x /opt/agent-tools/bin/xdg-open

# The agent CLIs, installed exactly as agent-tools installs them (under
# node:22-alpine, the image claude/codex agents actually run on).
FROM node:22-alpine AS fetch-claude-cli
RUN npm install -g --prefix /opt/agent-tools/claude-cli @anthropic-ai/claude-code

FROM node:22-alpine AS fetch-codex-cli
RUN npm install -g --prefix /opt/agent-tools/codex-cli @openai/codex

# Not scratch: the copy initContainer needs sh/cp (see agent-tools).
FROM alpine:3.24
COPY --from=stubs /opt/agent-tools /opt/agent-tools
COPY --from=fetch-apkroot /opt/agent-tools-root /opt/agent-tools-root
COPY --from=fetch-claude-cli /opt/agent-tools/claude-cli /opt/agent-tools/claude-cli
COPY --from=fetch-codex-cli /opt/agent-tools/codex-cli /opt/agent-tools/codex-cli
