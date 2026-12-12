#!/bin/sh
set -eu
# Cleanup after apk --initdb: shared by minimal and k8s targets.
# Runs inside the apk-root stage, at /opt/agent-tools-root.

# Remove the root-only lib/apk/exec directory left by apk --initdb; it
# has mode 0700 owned by root and causes cp -R / tar to fail as UID 1000.
rm -rf /opt/agent-tools-root/lib/apk/exec

# apk writes *absolute* symlinks into the alternate root
# (usr/bin/go -> /usr/lib/go/bin/go). Once the tree is copied/mounted
# under /opt/agent-tools/root (or /mnt/agent-tools-image/...) those
# targets don't exist in the vendor image, so the links dangle (issue
# #55). Rewrite every absolute link whose target exists *inside* the
# root into an equivalent relative one, so it resolves under any prefix.
cd /opt/agent-tools-root
find . -type l | while IFS= read -r link; do
    target="$(readlink "$link")"
    case "$target" in /*) ;; *) continue ;; esac
    [ -e ".$target" ] || [ -L ".$target" ] || continue
    dir="$(dirname "${link#./}")"
    up=""
    if [ "$dir" != "." ]; then
        up="$(echo "$dir" | sed 's#[^/][^/]*#..#g')/"
    fi
    ln -sfn "${up}${target#/}" "$link"
done

# Verify no absolute in-root symlinks remain.
find . -type l | while IFS= read -r link; do
    target="$(readlink "$link")"
    case "$target" in /*) if [ -e ".$target" ]; then echo "absolute in-root symlink left: $link -> $target"; exit 1; fi ;; esac
done

# apk --initdb's alpine-baselayout pulls in a handful of device special
# files (null/zero/random/urandom/console). Copying them into a pod's
# emptyDir tries mknod, which fails under gVisor. Delete at build time.
rm -rf /opt/agent-tools-root/dev
