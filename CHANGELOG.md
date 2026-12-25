# Changelog

## 2.1.0
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.11` ➡️ **`v2.1.0`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.1.0` (`sha256:2963228b7ab58bf6ef6303e230db158187f4e815aa907389d16c32a0b82a9b6b`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- feat: warn when a restored container dies right after its start
- feat: refuse recovery codes in the old format (2.1.0)

---

## 2.0.11
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.10` ➡️ **`v2.0.11`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.11` (`sha256:097c41b9b91ef7127eff732dca3bee9ae517ba3f35faaca7633f3ea54ee45e13`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- fix: recreate with the full configuration, undo data when the new container fails

---

## 2.0.10
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.9` ➡️ **`v2.0.10`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.10` (`sha256:9ba7517252b2739a36b66a6c316cc15a94029eac0d3214070a2708dfabf8f9e5`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- fix: undo a failed restore, keep anonymous volumes, tighten folders

---

## 2.0.9
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.8` ➡️ **`v2.0.9`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.9` (`sha256:e8787f0821694342bf363814bc9a0358cd451a1c52e3cd80c1788a9b4ab369ee`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- docs: proxy header, Cloud cleanup of plaintext specs, backup layout
- fix: trust one configured proxy header and never block a proxy for good
- fix: keep every backup restorable and restores reversible

---

## 2.0.8
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.7` ➡️ **`v2.0.8`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.8` (`sha256:1a9244bce3254f9e0e9b883b3a2364cdbdd501c889c28496a254fb77cde99ff6`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** fix: hold the task slot for delete and cloud refresh
