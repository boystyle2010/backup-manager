# Changelog

## 2.1.2
_Released: 2026-12-28_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.1.1` ➡️ **`v2.1.2`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.1.2` (`sha256:ea7634a427b644c395f2a59091762e88b1396787a0abc25ba70385e357d4c0eb`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** fix: never lose a real version or live data
- Retention: only valid, signed versions with an archive are counted. Junk, damaged manifests and cached ghosts no longer push real ones out, and nothing is purged when the primary remote cannot be read.
- Version ids: every backup gets a folder of its own; two backups in the same second no longer share or delete one.
- Backup and restore: disks mounted inside an app folder and folders of other apps are neither packed nor touched.
- Cloud pull and restore from the Cloud: checked in a staging folder first (signature, size, SHA-256), the mirror is tried when the primary fails, and a good local version is never overwritten.
- Version names that are not a date and time are neither uploaded nor taken from the Cloud.
- Compose: /DATA is now mounted with rslave so disks mounted later are seen. Existing installs have to add this themselves, see the README.

---

## 2.1.1
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.1.0` ➡️ **`v2.1.1`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.1.1` (`sha256:d8e9bf5402918267ca108e04477c283aa350eb41ce635eb869b3e7e91ba50e53`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- fix: count only usable recovery codes
- fix: warn about a container that never runs, count only usable recovery codes

---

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
