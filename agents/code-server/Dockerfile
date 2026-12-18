FROM alpine:3.23

ARG CODE_SERVER_VERSION=4.150.0

LABEL org.opencontainers.image.licenses="MIT"

COPY entrypoint.sh /usr/local/bin/code-server-entrypoint

RUN apk add --no-cache bash ca-certificates libc6-compat libstdc++ nodejs npm tini \
    && apk add --no-cache --virtual .build-deps build-base krb5-dev nodejs-dev python3 \
    && CFLAGS="-fno-lto" CXXFLAGS="-fno-lto" LDFLAGS="-fno-lto" npm_config_nodedir=/usr \
       npm install --global "code-server@${CODE_SERVER_VERSION}" \
    && cd "$(npm root -g)/code-server/lib/vscode/node_modules/node-pty" \
    && CFLAGS="-fno-lto" CXXFLAGS="-fno-lto" LDFLAGS="-fno-lto" npm_config_nodedir=/usr \
       node "$(npm root -g)/npm/node_modules/node-gyp/bin/node-gyp.js" rebuild \
    && rm -rf prebuilds/linux-* \
    && apk del .build-deps \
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
