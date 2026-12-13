# Changelog

## 1.1.1
_Released: 2026-12-13_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.0` ➡️ **`v1.1.1`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.0` • `Uvicorn 0.56.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.1` (`sha256:aa9ad7e126472e7e8be7ee5fca10453fb4d10de9e4492912652ff9a39c3e1d70`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Fix start-up when an old compose file mounts a folder on /app
- The app code now lives in /opt/backup-manager inside the image. Old installs that still mount
- README: the old /app mount can be removed

---

## 1.1.0
_Released: 2026-12-13_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.0.19` ➡️ **`v1.1.0`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.0` • `Uvicorn 0.56.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.0` (`sha256:370ecdc2d3287a6901c3c0dfa3a3e2ef62c1bf40e427416c01db6ffcb222ddf8`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Backup Manager Pro 1.1.0: Settings v2, two-step sign-in, sign-in from Home OS, new name backup-manager
- Notifications: Telegram, ntfy, Discord or webhook, with a test button
- Scheduled backup verification (SHA-256, signature, test extract, Cloud comparison)
- GFS retention (daily / weekly / monthly), separate Cloud count, per-app overrides
- Per-app settings: stop during backup, exclude patterns, pre/post commands
- Cloud: connection test with quota, bandwidth limit, mirror remote, zstd compression
- Schedule builder with next run, activity history, searchable automatic-apps list
- Two-step verification, signed-in devices, scoped API tokens, one-time sign-in from Home OS
- Appearance options, icon variants, splash screen, update check in About
- Fix: a Sunday schedule ran on Monday
- New image name ghcr.io/boystyle2010/backup-manager (the old name still gets :latest)
- CI: a version set by hand in the Dockerfile now gets its CHANGELOG block and release notes

---

## 1.0.18
_Released: 2026-12-10_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.0.17` ➡️ **`v1.0.18`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.167.0` • `Uvicorn 0.56.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/casaos-backup-manager:v1.0.18` (`sha256:ecf52ccddc8904e5cd1dd751208fae3ba16092ad616feaac856376be190443f4`)
- **Latest Tag:** `ghcr.io/boystyle2010/casaos-backup-manager:latest`

### 🚀 What's Changed
- **Python Package (`fastapi`):** Updated from `0.166.0` ➡️ **`0.167.0`**

---

## 1.0.16
_Released: 2026-12-07_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.0.15` ➡️ **`v1.0.16`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.0`
- **Core Python Stack:** `FastAPI 0.165.2` • `Uvicorn 0.56.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/casaos-backup-manager:v1.0.16` (`sha256:c83406be49091be0f5e311e811d633085419fc45bb7925ddb54d6a02a706b95e`)
- **Latest Tag:** `ghcr.io/boystyle2010/casaos-backup-manager:latest`

### 🚀 What's Changed
- **Python Package (`uvicorn`):** Updated from `0.55.0` ➡️ **`0.56.0`**

---

## 1.0.14
_Released: 2026-12-03_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.0.13` ➡️ **`v1.0.14`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.0`
- **Core Python Stack:** `FastAPI 0.165.1` • `Uvicorn 0.55.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/casaos-backup-manager:v1.0.14` (`sha256:39274f0a64ec974e811235e5b3767147ca8ff124be9888bcc3cf3b788b42bc43`)
- **Latest Tag:** `ghcr.io/boystyle2010/casaos-backup-manager:latest`

### 🚀 What's Changed
- **Python Package (`fastapi`):** Updated from `0.165.0` ➡️ **`0.165.1`**
