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
# Only published pages: top-level pages are listed one by one and the
# section folders (use/, admin/, concepts/, api/) are copied whole, so
# repo-only pages (architecture.md, design/, ...) stay out of the image.
COPY docs/index.md ./docs/
COPY docs/get-started/ ./docs/get-started/
COPY docs/use/ ./docs/use/
COPY docs/examples/ ./docs/examples/
COPY docs/admin/ ./docs/admin/
COPY docs/concepts/ ./docs/concepts/
COPY docs/reference/ ./docs/reference/
COPY docs/api/ ./docs/api/
COPY docs/assets/ ./docs/assets/
COPY docs/stylesheets/ ./docs/stylesheets/
COPY docs/images/ ./docs/images/
COPY docs/js/iframe-worker-shim.js docs/js/iframe-worker-LICENSE.txt docs/js/scalar.standalone.js docs/js/scalar.style.css docs/js/scalar-LICENSE.txt ./docs/js/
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
RUN for target in linux/amd64 darwin/amd64 darwin/arm64; do \
      os=${target%/*}; arch=${target#*/}; \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
        -ldflags "-s -w -X github.com/vadimzharov/agenthive/internal/version.Version=${VERSION}" \
        -o /out/ah-${os}-${arch} ./cmd/ah; \
    done

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/agenthive ./agenthive
COPY --from=build /out/ah-linux-amd64 ./cli/ah-linux-amd64
COPY --from=build /out/ah-darwin-amd64 ./cli/ah-darwin-amd64
COPY --from=build /out/ah-darwin-arm64 ./cli/ah-darwin-arm64
COPY --from=web-build /src/dist ./web/dist
COPY --from=docs-build /src/docs-site ./docs
USER nonroot:nonroot
ENV WEB_DIR=/app/web/dist DOCS_DIR=/app/docs
LABEL org.opencontainers.image.licenses="Apache-2.0"
EXPOSE 8080
ENTRYPOINT ["/app/agenthive"]
