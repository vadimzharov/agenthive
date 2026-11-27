#!/bin/sh
set -eu

export HOME=/home/browser
export USER_DATA_DIR=/tmp/chrome-data
export TMPDIR=/tmp
export XDG_CACHE_HOME=/tmp/chrome-cache
export XDG_CONFIG_HOME=/tmp/chrome-config
export CHROME_CRASHPAD_DIR=/tmp/chrome-crashpad

mkdir -p "$USER_DATA_DIR" "$XDG_CACHE_HOME" "$XDG_CONFIG_HOME" "$CHROME_CRASHPAD_DIR"
rm -f "$USER_DATA_DIR"/Singleton*

while true; do
    chromium \
        --headless=new \
        --disable-gpu \
        --disable-crash-reporter \
        --no-sandbox \
        --crash-dumps-dir="$CHROME_CRASHPAD_DIR" \
        --user-data-dir="$USER_DATA_DIR" \
        --remote-debugging-address=127.0.0.1 \
        --remote-debugging-port=9222 \
        --no-first-run \
        --no-default-browser-check \
        about:blank &
    chromium_pid=$!
    wait "$chromium_pid" || true
    echo "[entrypoint] Chromium exited, relaunching in 1s" >&2
    sleep 1
done
