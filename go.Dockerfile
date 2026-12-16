# Go image of Backup Manager Pro (docs/PLAN-GO-TAILWIND.md, step 7). Same UI, API and BACKUP_ROOT as the
# Python image (Dockerfile); one static binary, rclone and nothing else. No shell, no Python, no openssl /
# zstd binaries (zstd and both encryption formats are built in).
#
#   docker build -f go.Dockerfile -t backup-manager:go .

# ---- Stage 1: build the web UI (Tailwind v4 + vendored Alpine/fonts; no CDN at runtime) ----
FROM --platform=$BUILDPLATFORM node:lts-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build && rm -rf node_modules package.json package-lock.json scripts pages i18n static/css/tailwind.input.css

# ---- Stage 2: build the server (the UI is embedded in the binary) ----
FROM --platform=$BUILDPLATFORM golang:1.24-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /web/ web/
COPY web/embed.go web/
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/backup-manager ./cmd/backup-manager

# ---- Stage 3: rclone (checked against the release's SHA256SUMS) ----
FROM --platform=$BUILDPLATFORM debian:bookworm-slim AS rclone
ARG TARGETARCH
ARG RCLONE_VERSION=v1.76.1
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates unzip \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /tmp/rc
RUN set -e; ZIP="rclone-${RCLONE_VERSION}-linux-${TARGETARCH}.zip"; \
    curl -fsSLO "https://downloads.rclone.org/${RCLONE_VERSION}/${ZIP}"; \
    curl -fsSL "https://downloads.rclone.org/${RCLONE_VERSION}/SHA256SUMS" | grep " ${ZIP}\$" | sha256sum -c -; \
    unzip -q "${ZIP}"; install -m 0755 "rclone-${RCLONE_VERSION}-linux-${TARGETARCH}/rclone" /out-rclone

# ---- Stage 4: runtime (CA certificates, time zones, root: docker.sock and file owners) ----
FROM gcr.io/distroless/static-debian12

ARG APP_VERSION=1.1.11
ARG RCLONE_VERSION=v1.76.1

LABEL org.opencontainers.image.title="Backup Manager Pro" \
      org.opencontainers.image.description="Self-contained Backup and Recovery Manager for CasaOS" \
      org.opencontainers.image.version="${APP_VERSION}" \
      org.opencontainers.image.source="https://github.com/boystyle2010/backup-manager" \
      io.casaos.icon="https://raw.githubusercontent.com/boystyle2010/backup-manager/main/icon.png"

ENV APP_VERSION=${APP_VERSION} \
    PATH=/usr/local/bin:/usr/bin:/bin

COPY --from=rclone /out-rclone /usr/local/bin/rclone
COPY --from=build /out/backup-manager /usr/local/bin/backup-manager

EXPOSE 8095

HEALTHCHECK --interval=30s --timeout=10s --start-period=10s --retries=3 \
    CMD ["/usr/local/bin/backup-manager", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/backup-manager"]
