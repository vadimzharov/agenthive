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

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/agenthive ./cmd/agenthive

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/agenthive ./agenthive
COPY --from=web-build /src/dist ./web/dist
USER nonroot:nonroot
ENV WEB_DIR=/app/web/dist
EXPOSE 8080
ENTRYPOINT ["/app/agenthive"]
