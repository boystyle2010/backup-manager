# Changelog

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

---

## 2.0.4
_Released: 2026-12-18_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.3` ➡️ **`v2.0.4`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian13`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.4` (`sha256:b770b895a839d6b1752a1ff3888ef7cf2a4088c4dddf2542c78a8fb21a4043df`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Test: OpenSSL compat no longer fails 1 run in ~60 on a wrong password

---

## 2.0.3
_Released: 2026-12-18_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.2` ➡️ **`v2.0.3`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian12`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.3` (`sha256:540182fad62a1073c8df13c66c48d631fd67b7b213d2a4ea8f583fa12a833780`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** feat: Allow zoom switch for the home-screen app

---

## 2.0.2
_Released: 2026-12-16_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.1` ➡️ **`v2.0.2`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian12`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.2` (`sha256:ed77113aadf8584ae46cdd7995a29c5428295b0942c6f1df4be850523356b8c0`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- Settings: the home page's Close button sits where it does on the sub-pages (no jump when opening a page)
- Release workflow: a merge into main lists the merged commits as release notes (v2.0.1 got the generic fallback)

---

## 2.0.1
_Released: 2026-12-16_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v2.0.0` ➡️ **`v2.0.1`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian12`)*
- **Rclone Engine:** `v1.76.1`
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.1` (`sha256:c6ac3f957324d303adda71ac122c759a19a9bc843a6c701c5e903e19671f98c5`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **AppManager Pro backups:** its own `app-backups/` (copies of other apps' data) and `trivy/` (scanner and its database) are no longer archived with it, and a restore leaves them in place. Shown under the app's settings as "Always skipped".
- **About:** laid out like OmniDrive Pro: update status, version, platform, the timings of the last app start (connection, server, download, this device) and project links.
- **Settings:** larger Back and Close buttons on every sub-page.
