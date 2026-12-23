#!/bin/sh
# Stages the agent image's own opencode binary for the code-server IDE
# (#1041). Runs as an init container from the agent's image, with the shell
# the agent container itself starts with.
#
# Always exits 0: a missing or unusable binary must never block the agent
# pod. The reason goes to $S/reason, and the wrapper prints it.
#
# The binary is copied together with its ELF interpreter and the shared
# libraries ldd reports, and the wrapper starts it through that
# interpreter, so it runs in the IDE container whatever libc that has:
# AgentHive's code-server image and the official opencode image are both
# Alpine (musl) today, but an admin can pick either image.
S=${OPENCODE_IDE_DIR:-/opt/agenthive/opencode}

reason() {
	printf '%s\n' "$1" >"$S/reason"
	exit 0
}

mkdir -p "$S/bin" "$S/lib" 2>/dev/null || exit 0
rm -f "$S/reason" "$S/interp"

# The wrapper first, so the IDE can explain a missing binary.
if ! printf '%s\n' "$OPENCODE_IDE_WRAPPER" >"$S/bin/opencode" || ! chmod 755 "$S/bin/opencode"; then
	reason "the wrapper could not be written"
fi

bin=$(command -v opencode 2>/dev/null)
case "$bin" in
/*) ;;
*) reason "opencode not found on PATH" ;;
esac
[ -f "$bin" ] || reason "opencode on PATH is not a regular file"
# A standalone binary starts with the ELF magic (\177ELF); npm's launcher is
# a Node script.
magic=$(head -c 4 "$bin" 2>/dev/null | tail -c 3)
[ "$magic" = ELF ] || reason "opencode is a script, not a standalone binary"
if ! cp "$bin" "$S/bin/opencode-real" || ! chmod 755 "$S/bin/opencode-real"; then
	rm -f "$S/bin/opencode-real"
	reason "copying opencode failed"
fi

# Interpreter and libraries. A static binary, or an image without ldd, runs
# the binary directly.
deps=$(ldd "$bin" 2>/dev/null) || exit 0
printf '%s\n' "$deps" | while read -r name arrow path rest; do
	case "$name:$arrow" in
	/*:\(*)
		# "/lib/ld-musl-x86_64.so.1 (0x...)": the interpreter.
		base=${name##*/}
		cp -L "$name" "$S/lib/$base" 2>/dev/null && printf '%s\n' "$base" >"$S/interp"
		;;
	*:"=>")
		# "libstdc++.so.6 => /usr/lib/libstdc++.so.6 (0x...)".
		case "$path" in
		/*) cp -L "$path" "$S/lib/$name" 2>/dev/null ;;
		esac
		;;
	esac
done
exit 0
