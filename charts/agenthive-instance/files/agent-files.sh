#!/bin/sh

# Copy staged seed/replace files listed in a tab-separated manifest.
agenthive_copy_files() {
    manifest=${AGENTHIVE_AGENT_FILES_MANIFEST:-/etc/agent-entrypoint/agent-files.tsv}
    source_dir=${AGENTHIVE_AGENT_FILES_SOURCE:-/etc/agenthive/agent-files}
    while IFS="$(printf '\t')" read -r key dest mode; do
        [ -n "$key" ] || continue
        if ! mkdir -p "$(dirname "$dest")"; then
            echo "agent file copy failed for $key at $dest" >&2
            return 1
        fi
        source="$source_dir/$key"
        if [ "$mode" = seed ] && [ -e "$dest" ]; then
            continue
        fi
        if [ "$mode" = replace ]; then
            tmp="${dest}.agenthive-tmp-$$"
            if ! cp "$source" "$tmp" || ! chmod 0644 "$tmp" || ! mv "$tmp" "$dest"; then
                rm -f "$tmp"
                echo "agent file copy failed for $key at $dest" >&2
                return 1
            fi
        elif [ "$mode" = seed ]; then
            if ! cp "$source" "$dest" || ! chmod 0644 "$dest"; then
                echo "agent file copy failed for $key at $dest" >&2
                return 1
            fi
        else
            echo "agent file copy failed for $key at $dest: unknown mode" >&2
            return 1
        fi
    done < "$manifest"
}
