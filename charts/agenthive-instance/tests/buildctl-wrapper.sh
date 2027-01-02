#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
awk '/^  buildctl: \|$/ {on=1; next} on && /^\{\{- end \}\}/ {exit} on {sub(/^    /, ""); print}' "$root/charts/agenthive-instance/templates/buildctl-wrapper-configmap.yaml" > "$tmp/wrapper"
cat > "$tmp/buildctl" <<'SH'
#!/bin/sh
printf '<%s>\n' "$@" > "$CALL_ARGS"
SH
chmod +x "$tmp/wrapper" "$tmp/buildctl"
export PATH="$tmp:/usr/bin:/bin" CALL_ARGS="$tmp/args"
export HTTP_PROXY='http://proxy with space:3128' HTTPS_PROXY='http://secure-proxy:3128' NO_PROXY='.svc,localhost'
export http_proxy="$HTTP_PROXY" https_proxy="$HTTPS_PROXY" no_proxy="$NO_PROXY"
export BUILDKIT_TLS_DIR='/tmp/tls dir'
"$tmp/wrapper" --addr 'tcp://buildkit:1234' build --frontend dockerfile.v0
for want in '<--tlsdir>' '<build-arg:HTTP_PROXY=http://proxy with space:3128>' '<build-arg:HTTPS_PROXY=http://secure-proxy:3128>' '<build-arg:NO_PROXY=.svc,localhost>' '<build-arg:http_proxy=http://proxy with space:3128>' '<build-arg:https_proxy=http://secure-proxy:3128>' '<build-arg:no_proxy=.svc,localhost>'; do
  grep -F "$want" "$CALL_ARGS" >/dev/null || { echo "missing $want" >&2; exit 1; }
done
"$tmp/wrapper" du
if grep -F 'build-arg:' "$CALL_ARGS" >/dev/null; then echo 'du received proxy build args' >&2; exit 1; fi
"$tmp/wrapper" --addr 'tcp://buildkit:1234' build --opt 'build-arg:HTTP_PROXY=caller value'
grep -F '<build-arg:HTTP_PROXY=caller value>' "$CALL_ARGS" >/dev/null
test "$(grep -c '<build-arg:HTTP_PROXY=' "$CALL_ARGS")" -eq 1
echo 'buildctl wrapper tests passed'
