# Builds the AgentHive control-plane image: a static Go binary plus
# the static admin UI (web/, a React+Vite+Tailwind app) next to it. The
# agenthive-instance chart it installs is embedded into the binary itself
# (see charts/embed.go) -- nothing extra to COPY for that.
FROM node:20-alpine AS web-build
WORKDIR /src
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=linux/amd64 python:3.14.10-slim@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604 AS docs-build
WORKDIR /src
COPY mkdocs.yml ./mkdocs.yml
COPY docs/requirements.lock ./requirements.lock
COPY docs/index.md docs/installation.md docs/ui-guide.md docs/create-edit-agent.md docs/external-urls.md docs/security.md docs/agent-lifecycle.md docs/harness.md docs/storage.md ./docs/
COPY docs/guides/getting-started.md docs/guides/conventions.md docs/guides/working-with-agents.md docs/guides/tasks.md docs/guides/scripting-example.md docs/guides/terminal-browser-shell-logs.md docs/guides/administration-api.md ./docs/guides/
COPY docs/api/index.md ./docs/api/index.md
COPY docs/images/ ./docs/images/
COPY docs/js/iframe-worker-shim.js docs/js/iframe-worker-LICENSE.txt docs/js/scalar.standalone.js docs/js/scalar.style.css docs/js/scalar-LICENSE.txt ./docs/js/
COPY docs/api/reference.html.template ./docs/api/reference.html.template
COPY api/openapi/openapi.yaml ./api/openapi/openapi.yaml
COPY docs/mkdocs_hooks.py ./docs/mkdocs_hooks.py
RUN pip install --no-cache-dir --require-hashes -r requirements.lock \
    && AGENTHIVE_OPENAPI_SPEC=/src/api/openapi/openapi.yaml mkdocs build --strict

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Release builds pass the git tag (v0.1.0); dev builds pass sha-<shortsha>.
# Shown at GET /api/version and in the startup log line.
ARG VERSION=dev
RUN CGO_ENABLED=0 go build \
    -ldflags "-s -w -X github.com/vadimzharov/agenthive/internal/version.Version=${VERSION}" \
    -o /out/agenthive ./cmd/agenthive

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/agenthive ./agenthive
COPY --from=web-build /src/dist ./web/dist
COPY --from=docs-build /src/docs-site ./docs
USER nonroot:nonroot
ENV WEB_DIR=/app/web/dist DOCS_DIR=/app/docs
EXPOSE 8080
ENTRYPOINT ["/app/agenthive"]
