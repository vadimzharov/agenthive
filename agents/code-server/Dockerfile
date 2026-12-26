FROM --platform=linux/amd64 golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS password-gate-build
WORKDIR /src
COPY gate/ ./gate/
RUN GO111MODULE=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o /out/code-server-gate ./gate

FROM alpine:3.23

ARG CODE_SERVER_VERSION=4.150.0

LABEL org.opencontainers.image.licenses="MIT"

COPY entrypoint.sh /usr/local/bin/code-server-entrypoint
COPY --from=password-gate-build /out/code-server-gate /usr/local/bin/code-server-gate

# safe.directory: the workspace volume's root belongs to root, so git refuses
# the agent's repositories as "dubious ownership" for UID 1000. The agent
# container trusts every directory the same way (agent-entrypoint.sh).
RUN apk add --no-cache bash ca-certificates git libc6-compat libstdc++ nodejs npm openssh-client tini \
    && apk add --no-cache --virtual .build-deps build-base krb5-dev nodejs-dev python3 \
    && CFLAGS="-fno-lto" CXXFLAGS="-fno-lto" LDFLAGS="-fno-lto" npm_config_nodedir=/usr \
       npm install --global "code-server@${CODE_SERVER_VERSION}" \
    && cd "$(npm root -g)/code-server/lib/vscode/node_modules/node-pty" \
    && CFLAGS="-fno-lto" CXXFLAGS="-fno-lto" LDFLAGS="-fno-lto" npm_config_nodedir=/usr \
       node "$(dirname "$(dirname "$(readlink -f "$(command -v npm)")")")/node_modules/node-gyp/bin/node-gyp.js" rebuild \
    && rm -rf prebuilds/linux-* \
    && NPM_ROOT="$(npm root -g)" node -e 'const pty = require(process.env.NPM_ROOT + "/code-server/lib/vscode/node_modules/node-pty"); let output = ""; const child = pty.spawn("/bin/sh", ["-c", "echo pty-ok"], {cwd: process.cwd(), env: process.env}); const timeout = setTimeout(() => { child.kill(); console.error("node-pty self-test timed out"); process.exit(1); }, 10000); child.onData(data => { output += data; if (output.includes("pty-ok")) { clearTimeout(timeout); child.kill(); process.exit(0); } }); child.onExit(({exitCode}) => { if (!output.includes("pty-ok")) { clearTimeout(timeout); console.error("node-pty self-test failed, exit " + exitCode); process.exit(1); } });' \
    && apk del .build-deps \
    && git config --system --add safe.directory '*' \
    && chmod 755 /usr/local/bin/code-server-entrypoint \
    && addgroup -g 1000 coder \
    && adduser -D -u 1000 -G coder -h /home/coder coder \
    && mkdir -p /home/coder/.local/share/code-server \
    && chown -R 1000:1000 /home/coder

USER 1000:1000
WORKDIR /home/coder
ENV SHELL=/bin/bash

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/code-server-entrypoint"]
