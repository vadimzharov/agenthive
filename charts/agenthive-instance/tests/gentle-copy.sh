#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
src="$tmp/source tree"
expected="$tmp/expected"
actual="$tmp/actual"
mkdir -p "$src/empty folder" "$src/dir with spaces" "$expected" "$actual"
printf 'linked payload\n' > "$src/dir with spaces/original file"
ln "$src/dir with spaces/original file" "$src/dir with spaces/hard link"
ln -s 'original file' "$src/dir with spaces/symlink"
chmod 0640 "$src/dir with spaces/original file"
dd if=/dev/zero of="$src/large file" bs=1M count=33 2>/dev/null
mkdir -p "$src/lib/apk/exec"
printf 'excluded\n' > "$src/lib/apk/exec/must-not-copy"

# This is the original stream behavior used as the fidelity reference.
tar -C "$src" --exclude=./lib/apk/exec -cf - . | tar -C "$expected" -xf -
# Exercise the shared script exactly as rendered into each init container.
. "$script_dir/../files/gentle-copy.sh"
copy_tree "$src" "$actual" --exclude=./lib/apk/exec

( cd "$expected" && tar -cf "$tmp/expected.tar" . )
( cd "$actual" && tar -cf "$tmp/actual.tar" . )
cmp "$tmp/expected.tar" "$tmp/actual.tar"
test "$(stat -c '%a' "$actual/dir with spaces/original file")" = 640
test "$(stat -c '%i' "$actual/dir with spaces/original file")" = "$(stat -c '%i' "$actual/dir with spaces/hard link")"
test -L "$actual/dir with spaces/symlink"
test -d "$actual/empty folder"
test ! -e "$actual/lib/apk/exec/must-not-copy"
