#!/bin/sh
# opencode in the code-server IDE (#1041), first on the IDE's PATH.
#
# Runs the agent image's own opencode binary (staged by stage.sh) and
# attaches it to the agent's opencode server, so the IDE and the agent's web
# UI share the same sessions. Nothing here starts a second server on the
# agent's data: `serve`, `web`, `acp`, `pr` and a TUI start with arguments
# are refused.
S=${OPENCODE_IDE_DIR:-/opt/agenthive/opencode}
URL=${AGENTHIVE_OPENCODE_URL:-http://127.0.0.1:4096}

unavailable() {
	echo "opencode isn't available in the IDE: the agent image ${AGENTHIVE_OPENCODE_IMAGE:-} has no compatible opencode binary ($1)" >&2
	exit 1
}

real() {
	if [ -s "$S/interp" ]; then
		exec "$S/lib/$(cat "$S/interp")" --library-path "$S/lib" "$S/bin/opencode-real" "$@"
	fi
	exec "$S/bin/opencode-real" "$@"
}

refuse() {
	echo "opencode: '$1' would start a second opencode server on the agent's data." >&2
	echo "Run 'opencode' to attach to the agent's server (add --session <id> or --continue), or 'opencode run \"<prompt>\"' for a one-off prompt." >&2
	exit 2
}

if [ ! -x "$S/bin/opencode-real" ]; then
	if [ -s "$S/reason" ]; then
		unavailable "$(cat "$S/reason")"
	fi
	unavailable "nothing was staged"
fi
if ! (real --version) >/dev/null 2>&1; then
	unavailable "it doesn't run in this container"
fi

has_url() {
	for a in "$@"; do
		case "$a" in
		http://* | https://*) return 0 ;;
		esac
	done
	return 1
}

is_v1() {
	case "$(real --version 2>/dev/null)" in
	1.* | v1.* | "opencode 1."* | "opencode v1."*) return 0 ;;
	esac
	return 1
}

case "${1-}" in
"")
	if ! is_v1; then
		real --server "$URL"
	fi
	real attach "$URL"
	;;
attach)
	shift
	if ! is_v1; then
		server=$URL
		case "${1-}" in
		http://* | https://*) server=$1; shift ;;
		esac
		real --server "$server" "$@"
	fi
	if has_url "$@"; then
		real attach "$@"
	fi
	real attach "$URL" "$@"
	;;
run)
	shift
	if ! is_v1; then
		for a in "$@"; do
			case "$a" in
			--server | --server=*) real run "$@" ;;
			esac
		done
		real run --server "$URL" "$@"
	fi
	for a in "$@"; do
		case "$a" in
		--attach | --attach=*) real run "$@" ;;
		esac
	done
	real run --attach "$URL" "$@"
	;;
serve | web | acp | pr)
	refuse "$1"
	;;
-v | --version | -h | --help | models | stats | export | import | session | providers | auth | mcp | agent | plugin | plug | debug | db | generate | upgrade | uninstall | github | console)
	real "$@"
	;;
*)
	refuse "$1"
	;;
esac
