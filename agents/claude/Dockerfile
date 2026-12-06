# Minimal container for running Claude Code (the `claude` CLI) as a
# fleet-manager-provisioned agent, accessed via a terminal-in-browser
# sidecar (ttyd+tmux in the chart) rather than a native web UI -- Claude
# Code has no bundled HTTP server the way opencode does. Mirrors
# opencode-docker's own Dockerfile conventions where they apply: non-root
# uid 1000, git+openssh-client for the agent's own git operations, tini as
# PID 1.
FROM node:22-alpine
LABEL org.opencontainers.image.licenses="Apache-2.0"

RUN apk add --no-cache \
      git \
      openssh-client \
      tini \
      tmux \
      ttyd \
      curl \
      bash \
      su-exec \
      # BuildKit's client CLI, no daemon bundled here -- talks to the
      # chart's own buildkitd Deployment (or an external one) over
      # BUILDKIT_HOST, same as opencode-container's own image. See the
      # chart's skills/buildkitd SKILL.md (mounted under
      # ~/.claude/skills/buildkitd when skills.buildkitd.enabled) for how
      # it's meant to be used.
      buildctl \
      # go-containerregistry's client -- the buildkitd/registry skills'
      # own verification step (`crane digest`/`crane ls`), not just a
      # build tool.
      crane \
      # For the k8s-sandbox skill -- auto-detects in-cluster config (the
      # mounted agent-sa token) with zero setup, confirmed against a real
      # cluster (both this and a raw curl fallback). No kubeconfig ever
      # written into this image.
      kubectl \
    && npm install -g @anthropic-ai/claude-code \
    && deluser node \
    && addgroup -g 1000 claude \
    && adduser -D -u 1000 -G claude -h /home/claude claude

ENV HOME=/home/claude
WORKDIR /workspace

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

ENTRYPOINT ["tini", "--", "/usr/local/bin/entrypoint.sh"]
