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
rm -f "$USER_DATA_DIR"/Singleton*
rm -f /tmp/.X99-lock /tmp/.X11-unix/X99
mkdir -m 1777 -p /tmp/.X11-unix

Xvfb :99 -screen 0 1280x800x24 -nolisten tcp &
xvfb_pid=$!

# Wait for X11 display socket (up to 10s) before starting clients
_wait=0
while [ ! -e /tmp/.X11-unix/X99 ] && [ "$_wait" -lt 10 ]; do
    sleep 0.25
    _wait=$(( _wait + 1 ))
done
if [ ! -e /tmp/.X11-unix/X99 ]; then
    echo "[entrypoint] Xvfb did not create display socket in time" >&2
    exit 1
fi

openbox --display :99 &
wm_pid=$!
x11vnc -display :99 -localhost -nopw -forever -shared &
x11vnc_pid=$!

# Wait for x11vnc to listen on 5900 (up to 10s)
_wait=0
while ! head -c 1 >/dev/tcp/localhost/5900 2>/dev/null && [ "$_wait" -lt 10 ]; do
    sleep 0.25
    _wait=$(( _wait + 1 ))
done
if ! head -c 1 >/dev/tcp/localhost/5900 2>/dev/null; then
    echo "[entrypoint] x11vnc did not listen on 5900 in time" >&2
    exit 1
fi

websockify --web /usr/share/novnc --web-auth --auth-plugin BasicHTTPAuth \
    --auth-source "$WEB_AUTHENTICATION_USERNAME:$WEB_AUTHENTICATION_PASSWORD" \
    5800 localhost:5900 &
websockify_pid=$!

watch_services() {
    while :; do
        if ! kill -0 "$xvfb_pid" 2>/dev/null || ! kill -0 "$x11vnc_pid" 2>/dev/null || ! kill -0 "$websockify_pid" 2>/dev/null; then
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
    kill "$watcher_pid" "$xvfb_pid" "$wm_pid" "$x11vnc_pid" "$websockify_pid" 2>/dev/null || true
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
        about:blank &
    chromium_pid=$!
    wait "$chromium_pid" || true
    echo "[entrypoint] Chromium exited, relaunching in 1s" >&2
    sleep 1
done
