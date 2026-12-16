# Changelog

## 2.0.0
_Released: 2026-12-16_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.12` ➡️ **`v2.0.0`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Go Toolchain:** `go 1.27.5` *(static binary on `gcr.io/distroless/static-debian12`)*
- **Rclone Engine:** `v1.76.1` *(checked against the release's SHA256SUMS)*
- **Go Modules:** `github.com/klauspost/compress v1.21.0` • `github.com/robfig/cron/v3 v3.0.1` • `golang.org/x/crypto v0.62.0`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v2.0.0` (`sha256:8c850286c20710f198b240441d635c08685828d1f38f111a981276204d607be3`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **New server in Go:** one static binary with the web UI built in, on a distroless image (no shell, no Python). Smaller image, starts at once. Same API and same files in `BACKUP_ROOT`: the account, 2FA, API tokens, settings, history and every backup are kept when you update.
- **Encryption:** new backups use AES-256-GCM (a wrong password and a damaged file are told apart before anything is extracted). Older AES-256-CBC backups still restore.
- **Sign-in protection:** 3 wrong tries lock an IP for 5 minutes; an unknown IP that keeps trying is blocked and shown in History, with a notice to contact the admin. Unblock or trust an IP in Settings → Account & security.
- **Safer restore:** folders above each mount are resolved before the `RESTORE_ROOTS` check; restores keep file owner and mode; backups with absolute symlinks restore correctly.
- **Safe stop:** `docker stop` or an update during a backup cancels it, starts the app again and removes partial files (`stop_grace_period: 30s` in `docker-compose.yml`).
- **Fixes:** settings saves no longer overwrite a change made at the same moment; notification errors never show the webhook URL; tasks that hung are ended; the update check no longer slows pages while GitHub is unreachable.
- **Web UI:** Tailwind 4 throughout, same look.

---

## 1.1.11
_Released: 2026-12-14_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.10` ➡️ **`v1.1.11`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.1` • `Uvicorn 0.57.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.11` (`sha256:9eb71c5075fb0475bf24813f0c4026f9e60abf1ca4e29ae59584c3b2144de7ce`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Settings slides in as a sheet; rectangular tab counters; header warning moved
- Settings opens as a sheet over the main page and slides back out, instead of loading a separate page
- Apps/Backups tab counters keep their accent colour but are rectangular again
- The last-run warning icon sits next to the title, so the summary line keeps its full width

---

## 1.1.10
_Released: 2026-12-14_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.9` ➡️ **`v1.1.10`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.1` • `Uvicorn 0.57.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.10` (`sha256:ad30df16cd30ed1cd834e00d142b60dd80eb4bfcf732bbdf8c4396c18c3ff540`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Main page polish and smoother Settings open / close
- Search fields: the magnifier was drawn under the glass input; now shown (main page and Settings → apps)
- Apps / Backups tab counts in the accent colour (solid on the active tab) instead of a slate chip that blended in
- Last-run status moved from a dot on the app icon to a warning icon (or green dot) before the summary line
- Settings: Close goes back in history so the main page comes back from the page cache, cross-fade between the two pages (View Transitions), the main page refreshes its data when shown again; back / close are not blocked by the tap guard

---

## 1.1.9
_Released: 2026-12-14_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.8` ➡️ **`v1.1.9`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.1` • `Uvicorn 0.57.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.9` (`sha256:0c63c38544327a59fee453c82c7c117cf72aea17083071716282bfce15960991`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Policy: Store backups back at the top, in the order SSD only, Cloud only, SSD + Cloud
- Store backups is the first section of Policy again
- Options ordered SSD only, Cloud only, SSD + Cloud

---

## 1.1.8
_Released: 2026-12-14_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.7` ➡️ **`v1.1.8`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.1` • `Uvicorn 0.57.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.8` (`sha256:1467a5450ae7df1269ef26cb61fe8dbe6b9896ab429444f01283becb26f874ef`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Release 1.1.8: retention over SSD + Cloud, even schedule rows, Policy order
- Retention: one rule over every version on SSD and Cloud, so a limit of 3 keeps 3 versions in all
- Schedule / Verification: even rows, hidden while switched off; Store backups moved to the end of Policy; no change made by the tap that opens a page
- CI: the hand-edited CHANGELOG check compares with main before the push, not HEAD~1 (a merge made it skip the 1.1.7 block, and the next push re-released 1.1.7)

---

## 1.1.7
_Released: 2026-12-14_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.6` ➡️ **`v1.1.7`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.1` • `Uvicorn 0.57.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.7` (`sha256:0cec6c839afa7190260ddfe26f0dd1917318fe47d779d58b6cd40ea7b53d16f4`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** Retention counts SSD + Cloud together; even schedule rows; Policy order
- Retention: one rule over every version (SSD + Cloud), applied to both sides; before, each side kept its own N newest and a version present on one side only left N+1 or more versions
- Schedule / Verification builders: one even row per setting, hidden while the switch is off (a !block class kept them visible), smaller weekday buttons, Next run row with the cron expression
- Home Assistant schedule rows in the same style, shorter labels
- Policy: Store backups moved to the end
- Settings: a tap that opens a page no longer also presses the control under the finger on the new page
