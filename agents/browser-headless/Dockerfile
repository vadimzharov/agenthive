FROM debian:trixie-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    chromium \
    fonts-liberation \
    fonts-noto-cjk \
    fonts-noto-color-emoji \
    tini \
    && mkdir -p /usr/share/agenthive-browser \
    && chromium --version > /usr/share/agenthive-browser/chromium-version \
    && rm -rf /var/lib/apt/lists/*

RUN groupadd -g 1000 browser && useradd -u 1000 -g 1000 -m -d /home/browser browser

COPY entrypoint.sh /usr/local/bin/agenthive-browser-entrypoint
RUN chmod 0755 /usr/local/bin/agenthive-browser-entrypoint \
    && chromium_sandbox="$(readlink -f /usr/lib/chromium/chrome-sandbox)" \
    && chown root:root "$chromium_sandbox" \
    && chmod 4755 "$chromium_sandbox"

USER 1000:1000
WORKDIR /home/browser

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/agenthive-browser-entrypoint"]
