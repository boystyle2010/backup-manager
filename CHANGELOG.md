# Changelog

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

---

## 1.1.6
_Released: 2026-12-14_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.5` ➡️ **`v1.1.6`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.1` • `Uvicorn 0.57.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.6` (`sha256:23c0eb98321c965fe8d6784f41295242f3fc053f63dc6520716c2e096c9d7335`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Python Package (`fastapi`):** Updated from `0.168.0` ➡️ **`0.168.1`**
- **Python Package (`uvicorn`):** Updated from `0.56.0` ➡️ **`0.57.0`**

---

## 1.1.5
_Released: 2026-12-13_

### 📦 Component & Version Matrix
- **Docker Image Release:** Bumped from `v1.1.4` ➡️ **`v1.1.5`**
- **Supported Architectures:** `linux/amd64` & `linux/arm64` *(Multi-Arch GHCR Manifest)*
- **Python Base Image:** `python:3.15-slim`
- **Rclone Engine:** `v1.76.1`
- **Core Python Stack:** `FastAPI 0.168.0` • `Uvicorn 0.56.0` • `Docker SDK 7.2.0` • `Pydantic 2.14.4` • `APScheduler 3.11.3`

### 🔐 Package Integrity (GHCR Multi-Arch)
- **Image Tag:** `ghcr.io/boystyle2010/backup-manager:v1.1.5` (`sha256:a59858bebda3ecf27f45a7e20c6686adc1136c47fef5aab1e1e953af352aee80`)
- **Latest Tag:** `ghcr.io/boystyle2010/backup-manager:latest`

### 🚀 What's Changed
- **Update:** chore(release): v1.1.5 (2026-12-13) [skip ci]
