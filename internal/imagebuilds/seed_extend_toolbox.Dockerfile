# TOOLBOX_IMAGE is set by AgentHive from the recipe's base toolbox (below)
ARG TOOLBOX_IMAGE
FROM ${TOOLBOX_IMAGE}

# Alpine packages go into the toolbox's own root, not into /.
# Keep Alpine 3.24: the agent images use the same musl ABI.
RUN apk add --no-cache --root /opt/agent-tools-root \
      postgresql-client \
   && rm -rf /opt/agent-tools-root/dev

# Static binaries go into /opt/agent-tools/bin.
# RUN wget -qO /opt/agent-tools/bin/<tool> <url> && chmod +x /opt/agent-tools/bin/<tool>
