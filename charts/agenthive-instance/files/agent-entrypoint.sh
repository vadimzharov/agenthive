#!/bin/sh
set -eu
export LANG=C.UTF-8 LC_ALL=C.UTF-8
mkdir -p "${AGENT_CONFIG_DIR:-$HOME/.config}" "${AGENT_DATA_DIR:-$HOME/.local/share}" "${AGENT_UPLOADS_DIR:-$HOME/.cache/agenthive-uploads}"
if command -v git >/dev/null 2>&1; then
  git config --global --get-all safe.directory 2>/dev/null | grep -qxF '*' || git config --global --add safe.directory '*'
fi
cd "${AGENT_WORKDIR:-/workspace}" 2>/dev/null || cd /workspace
. /etc/agent-entrypoint/setup.sh
. /etc/agent-entrypoint/agent-commands.sh
if [ -n "${AGENT_TASK_INSTRUCTIONS:-}" ]; then
  . /etc/agent-entrypoint/task-wait.sh
  agent_task
fi
if [ "${AGENT_INTERACTIVE_KIND:-terminal}" = web ] && [ "${AGENT_TERMINAL_ENABLED:-false}" = true ]; then
  if [ -n "${TTYD_CREDENTIAL:-}" ]; then
    ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -p 7681 -c "$TTYD_CREDENTIAL" /etc/agent-entrypoint/agenthive-session &
  else
    ttyd --writable -t rendererType=dom -t macOptionClickForcesSelection=true -a -p 7681 /etc/agent-entrypoint/agenthive-session &
  fi
fi
agent_interactive
