# Changelog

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

---

## 2.0.7
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.6` ➡️ **`v2.0.7`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.7` (`sha256:6b94d7cfb5454810eb846020fc991ccf785e12fed0f0c3f5191b4483d10542ea`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** fix: close the medium-severity backup gaps

---

## 2.0.6
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.5` ➡️ **`v2.0.6`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.6` (`sha256:be41cc157f4096e9b6f9a474b3e6705ade3b635e59ae2a30bc5e81d2bb881a43`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** fix: name damaged-config codes and keep env login
- 503 JSON adds code and codes (auth_damaged, settings_damaged); health stays {status:ok}
- ADMIN_PASS and AUTH_DISABLED ignore a damaged .auth.json; stored mode still fail-closes
- settings.json with no known key is damaged; a known key still keeps unknown siblings
- batch summary says Lỗi for hard failures and Bỏ qua only for oversize

---

## 2.0.5
_Released: 2026-12-24_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.4` ➡️ **`v2.0.5`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.5` (`sha256:d4a53441b918ba50e6984d35554dc886b8a804b89c33760b43b30f06824f1c5b`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** fix: fail closed on damaged auth, settings and signing keys
- .auth.json or settings.json that is truncated, the wrong type, empty or a directory returns 503 and does not fall back to setup or defaults; /api/health stays 200 and does not name the file
- Scheduler and retention do not start while auth or settings are damaged
- Login lock is held across the password check, with at most two concurrent scrypts
- Encrypted backups store container_spec.json.enc only; spec_sha256 is the ciphertext hash and the plaintext spec is not uploaded
- Older plaintext specs still restore and verify; a damaged .manifest_keys blocks only backup, restore and verify and is repaired by importing a recovery key
- Recovery-key import asks for the account password again unless auth is disabled
- Self backup and self restore are refused, including a backup-scoped token
- AppData mounts match the container name or compose project exactly
- Archive extract goes through os.Root so a symlink cannot create a directory outside the destination
