#!/bin/sh
set -eu

: "${WEB_AUTHENTICATION_USERNAME:=admin}"
: "${WEB_AUTHENTICATION_PASSWORD:?WEB_AUTHENTICATION_PASSWORD must be set}"
export WEB_AUTHENTICATION_USERNAME WEB_AUTHENTICATION_PASSWORD
export HOME=/home/browser
export USER_DATA_DIR=/tmp/chrome-data
export TMPDIR=/tmp
export XDG_CACHE_HOME=/tmp/chrome-cache
export XDG_CONFIG_HOME=/tmp/chrome-config
export CHROME_CRASHPAD_DIR=/tmp/chrome-crashpad

mkdir -p "$USER_DATA_DIR" "$XDG_CACHE_HOME" "$XDG_CONFIG_HOME" "$CHROME_CRASHPAD_DIR"
rm -f /tmp/.X99-lock /tmp/.X11-unix/X99
mkdir -m 1777 -p /tmp/.X11-unix

Xvfb :99 -screen 0 1280x800x24 -nolisten tcp &
xvfb_pid=$!
openbox --display :99 &
wm_pid=$!
x11vnc -display :99 -localhost -nopw -forever -shared &
x11vnc_pid=$!
websockify --web /usr/share/novnc --web-auth --auth-plugin BasicHTTPAuth \
    --auth-source "$WEB_AUTHENTICATION_USERNAME:$WEB_AUTHENTICATION_PASSWORD" \
    5800 localhost:5900 &
websockify_pid=$!

cleanup() {
    kill "$xvfb_pid" "$wm_pid" "$x11vnc_pid" "$websockify_pid" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

while :; do
    if ! kill -0 "$xvfb_pid" 2>/dev/null || ! kill -0 "$x11vnc_pid" 2>/dev/null || ! kill -0 "$websockify_pid" 2>/dev/null; then
        exit 1
    fi
    DISPLAY=:99 chromium \\
        --no-sandbox \\
        --disable-gpu \\
        --user-data-dir="$USER_DATA_DIR" \\
        --remote-debugging-address=127.0.0.1 \\
        --remote-debugging-port=9222 \\
        --no-first-run \\
        --no-default-browser-check \\
        about:blank &
    chromium_pid=$!
    while kill -0 "$chromium_pid" 2>/dev/null; do
        if ! kill -0 "$xvfb_pid" 2>/dev/null || ! kill -0 "$x11vnc_pid" 2>/dev/null || ! kill -0 "$websockify_pid" 2>/dev/null; then
            kill "$chromium_pid" 2>/dev/null || true
            wait "$chromium_pid" || true
            exit 1
        fi
        sleep 1
    done
    wait "$chromium_pid" || true
    echo "[entrypoint] Chromium exited, relaunching in 1s" >&2
    sleep 1
done
