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
export XDG_DATA_HOME=/tmp/chrome-data

mkdir -p "$USER_DATA_DIR" "$XDG_CACHE_HOME" "$XDG_CONFIG_HOME" "$CHROME_CRASHPAD_DIR" /tmp/openbox-cache
rm -f "$USER_DATA_DIR"/Singleton*
rm -f /tmp/.X99-lock /tmp/.X11-unix/X99
mkdir -m 1777 -p /tmp/.X11-unix

Xvnc :99 -localhost -rfbport 5900 -SecurityTypes None -AcceptSetDesktopSize -geometry 1920x1080 -depth 24 &
xvnc_pid=$!

_wait=0
while [ ! -e /tmp/.X11-unix/X99 ] && [ "$_wait" -lt 40 ]; do
    sleep 0.25
    _wait=$(( _wait + 1 ))
done
if [ ! -e /tmp/.X11-unix/X99 ]; then
    echo "[entrypoint] Xvnc did not create display socket in time" >&2
    exit 1
fi

# Xvnc's VNC clipboard is backed by the X cut buffer, while Chromium's
# Ctrl+C writes the CLIPBOARD selection. Bridge the two so keyboard copies
# reach noVNC's clipboard panel as well as mouse selections.
DISPLAY=:99 autocutsel -selection CLIPBOARD &
autocutsel_pid=$!

DISPLAY=:99 openbox --sm-disable &
wm_pid=$!
sleep 1

websockify --web /usr/share/novnc --web-auth --auth-plugin BasicHTTPAuth \
    --auth-source "$WEB_AUTHENTICATION_USERNAME:$WEB_AUTHENTICATION_PASSWORD" \
    5800 localhost:5900 &
websockify_pid=$!

watch_services() {
    while :; do
        if ! kill -0 "$xvnc_pid" 2>/dev/null || ! kill -0 "$autocutsel_pid" 2>/dev/null || ! kill -0 "$wm_pid" 2>/dev/null || ! kill -0 "$websockify_pid" 2>/dev/null; then
            echo "[entrypoint] a required browser service exited" >&2
            kill -TERM "$$"
            exit 1
        fi
        sleep 1
    done
}

watch_services &
watcher_pid=$!
cleanup() {
    kill "$watcher_pid" "$xvnc_pid" "$autocutsel_pid" "$wm_pid" "$websockify_pid" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 1' INT TERM

sleep 1
while :; do
    DISPLAY=:99 chromium \
        --no-sandbox \
        --disable-gpu \
        --disable-crash-reporter \
        --crash-dumps-dir="$CHROME_CRASHPAD_DIR" \
        --user-data-dir="$USER_DATA_DIR" \
        --remote-debugging-address=127.0.0.1 \
        --remote-debugging-port=9222 \
        --no-first-run \
        --no-default-browser-check \
        --start-maximized \
        about:blank &
    chromium_pid=$!
    wait "$chromium_pid" || true
    echo "[entrypoint] Chromium exited, relaunching in 1s" >&2
    sleep 1
done
