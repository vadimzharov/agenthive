FROM debian:trixie-slim
LABEL org.opencontainers.image.licenses="Apache-2.0"

RUN apt-get update && apt-get install -y --no-install-recommends \
    chromium \
    fonts-liberation \
    fonts-noto-cjk \
    fonts-noto-color-emoji \
    openbox \
    novnc \
    python3-websockify \
    tigervnc-standalone-server \
    tini \
    && mkdir -p /usr/share/agenthive-browser \
    && chromium --version > /usr/share/agenthive-browser/chromium-version \
    && rm -rf /var/lib/apt/lists/*

RUN groupadd -g 1000 browser && useradd -u 1000 -g 1000 -m -d /home/browser browser

COPY entrypoint.sh /usr/local/bin/agenthive-browser-entrypoint
COPY index.html /usr/share/novnc/index.html
COPY openbox-rc.xml /etc/xdg/openbox/rc.xml
RUN chmod 0755 /usr/local/bin/agenthive-browser-entrypoint \
    && dpkg-query -W -f='${Version}\n' tigervnc-standalone-server > /usr/share/agenthive-browser/tigervnc-version

USER 1000:1000
WORKDIR /home/browser

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/agenthive-browser-entrypoint"]
