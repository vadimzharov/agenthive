#!/bin/sh
ulimit -c 0

# Up to code-server image v0.1.0 the IDE volume was mounted at code-server's
# user-data directory; it is now mounted at /home/coder, so an existing
# volume shows its old contents at the home root. Move code-server's own
# entries to the user-data directory once, before code-server starts, so
# settings and extensions survive the upgrade. Never overwrites anything.
old=/home/coder
new=/home/coder/.local/share/code-server
if [ -d "$old/User" ] && [ ! -e "$new/User" ]; then
	mkdir -p "$new"
	for entry in User extensions machineid logs heartbeat languagepacks.json \
		CachedProfilesData CachedExtensionVSIXs clp; do
		if [ -e "$old/$entry" ] && [ ! -e "$new/$entry" ]; then
			mv "$old/$entry" "$new/$entry" &&
				echo "code-server-entrypoint: moved $old/$entry to $new/$entry" >&2
		fi
	done
fi

if [ "${AGENTHIVE_SURFACE_AUTH:-}" = agenthive ]; then
	exec /sbin/tini -- /usr/local/bin/code-server-gate "$@"
fi

exec /sbin/tini -- code-server "$@"
