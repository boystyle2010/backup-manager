# ---- Stage 1: build the web UI (Tailwind v4 + vendored Alpine/fonts; no CDN at runtime) ----
FROM --platform=$BUILDPLATFORM node:lts-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build && rm -rf node_modules package.json package-lock.json scripts pages i18n static/css/tailwind.input.css

# ---- Stage 2: runtime ----
FROM python:3.15-slim

ARG TARGETARCH
ARG APP_VERSION=1.1.11
ARG RCLONE_VERSION=v1.76.1

LABEL org.opencontainers.image.title="Backup Manager Pro" \
      org.opencontainers.image.description="Self-contained Backup and Recovery Manager for CasaOS" \
      org.opencontainers.image.version="${APP_VERSION}" \
      org.opencontainers.image.source="https://github.com/boystyle2010/backup-manager" \
      io.casaos.icon="https://raw.githubusercontent.com/boystyle2010/backup-manager/main/icon.png"

ENV APP_VERSION=${APP_VERSION} \
    WEB_ROOT=/opt/backup-manager/web

RUN apt-get update && apt-get upgrade -y && apt-get install -y --no-install-recommends \
    curl \
    unzip \
    tar \
    zstd \
    openssl \
    ca-certificates \
    && ARCH="${TARGETARCH:-$(dpkg --print-architecture)}" \
    && echo "Installing Rclone ${RCLONE_VERSION} for architecture: ${ARCH}" \
    && curl -fsSL "https://downloads.rclone.org/${RCLONE_VERSION}/rclone-${RCLONE_VERSION}-linux-${ARCH}.deb" -o /tmp/rclone.deb \
    && dpkg -i /tmp/rclone.deb \
    && rm -f /tmp/rclone.deb \
    && rm -rf /var/lib/apt/lists/*

# Code lives in /opt/backup-manager, not /app: very old compose files mounted a host folder on /app,
# which would hide the new code and run an outdated main.py.
WORKDIR /opt/backup-manager
COPY requirements.txt .
RUN pip install --no-cache-dir --upgrade pip && \
    pip install --no-cache-dir -r requirements.txt

COPY app/ /opt/backup-manager/
COPY --from=web /web/ /opt/backup-manager/web/

EXPOSE 8095

HEALTHCHECK --interval=30s --timeout=10s --start-period=20s --retries=3 \
    CMD curl -sS -o /dev/null --max-time 5 http://127.0.0.1:8095/api/health || exit 1

CMD ["uvicorn", "main:app", "--app-dir", "/opt/backup-manager", "--host", "0.0.0.0", "--port", "8095"]
