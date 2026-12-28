<div align="center">

<img src="https://raw.githubusercontent.com/boystyle2010/backup-manager/main/icon.png" alt="Backup Manager Pro Logo" width="130" height="130" />

# Backup Manager Pro

**Self-Contained Backup, Disaster Recovery & Cloud Sync Engine for CasaOS, Portainer & Docker Homelabs**

[![Auto Update Base & Publish Docker Image](https://github.com/boystyle2010/backup-manager/actions/workflows/auto-update-base.yml/badge.svg)](https://github.com/boystyle2010/backup-manager/actions/workflows/auto-update-base.yml)
[![GHCR Image](https://img.shields.io/badge/GHCR-ghcr.io%2Fboystyle2010%2Fbackup--manager-2496ED?logo=docker&logoColor=white)](https://github.com/boystyle2010/backup-manager/pkgs/container/backup-manager)
[![Go](https://img.shields.io/badge/Go-static%20binary%20%C2%B7%20distroless-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Rclone Powered](https://img.shields.io/badge/Cloud%20Sync-Rclone-38bdf8?logo=icloud&logoColor=white)](https://rclone.org/)
[![Encryption](https://img.shields.io/badge/Security-AES--256--GCM-10b981)](docs/API.md)
[![Changelog](https://img.shields.io/badge/Changelog-Auto%20Updated-f59e0b)](./CHANGELOG.md)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow)](LICENSE)

</div>

---

## Overview

**Backup Manager Pro** is a lightweight, self-contained container backup and disaster recovery solution purpose-built for **CasaOS**, **Portainer**, and **Linux Docker Homelabs**. Its **Liquid Glass UI** matches the rest of the ecosystem (**Home OS**, **AppManager Pro**, **OmniDrive Pro**): same tokens, iOS-style Settings, bottom sheets on the phone, and it follows the Home OS theme, accent and language when opened inside Home OS.

It automatically discovers running and stopped containers, extracts full container specifications (`container_spec.json` including networks, environment variables, port bindings, and volumes), compresses persistent `AppData` directories safely while containers are live, verifies integrity via `SHA-256`, optionally encrypts archives with `AES-256-GCM`, and syncs snapshots to your cloud storage via **Rclone**.

---

## Key Features

- **Dashboard**: one row per app with its tile, size, last backup and a single pill for Backup / Restore / Delete; live progress, snapshot counts, Cloud sync status and SSD usage (`AppData` vs. `Backups`).
- **Smart SSD Disk Guard**: Configurable per-container size limits (e.g., skip containers exceeding `10 GB`) and minimum free SSD space guards (e.g., abort and clean up temporary files if free space drops below `5 GB`).
- **Full Container Recreation**: Restores not only persistent volume data but can also recreate missing Docker networks and redeploy containers from scratch on a fresh OS installation.
- **Dedicated Home Assistant Schedule**: Separate cron scheduling for Home Assistant with automatic pre-backup cleanup of `.sync-conflict` files, `.corrupt` databases, and old logs.
- **End-to-End AES-256 Encryption**: Password-protected, authenticated encryption (`scrypt` + `AES-256-GCM`; older `AES-256-CBC` backups still restore) before uploading snapshots to Google Drive, OneDrive, S3, or WebDAV.
- **Encrypted Recovery Key (`CBMKEY2`)**: Export your Rclone configuration, settings and backup-signing keys as one string protected by your own passphrase (scrypt + AES-256-GCM) for instant setup on new servers.
- **Secure by default**: first-run admin account (scrypt), sessions that end on password change, CSRF protection, login rate limiting, signed backup manifests (tampered Cloud backups are refused), restore paths limited to `RESTORE_ROOTS`, strict security headers, no third-party scripts.
- **Automated Base Updates**: GitHub Actions bot checks daily at **06:00 AM (America/Denver)** for a newer Go toolchain, Rclone releases and Go module updates, runs the full test suite, updating `CHANGELOG.md`, and publishing fresh Docker images to GHCR.
- **Smarter retention**: keep N versions, or daily / weekly / monthly (GFS, Time Machine style), with a separate count for the Cloud and per-app overrides. Junk, cut-off versions and damaged manifests are not counted.
- **Per-app settings**: stop the container during backup (consistent databases), exclude patterns (`cache`, `*.log`), pre/post commands run inside the app's container (e.g. `pg_dumpall`).
- **Backup verification**: scheduled SHA-256 + signature check, test-extract of the newest snapshot, and a Cloud comparison.
- **Notifications**: Telegram, ntfy, Discord or any webhook, on errors only or every run, with a test button.
- **Cloud extras**: connection test with quota, bandwidth limit (timetables supported), second "mirror" remote for 3-2-1, `zstd` compression.
- **Account security**: two-step verification (TOTP + recovery codes), signed-in device list with remote sign-out, scoped API tokens for Home Assistant / scripts.
- **Sign-in from Home OS**: create a link code in Settings → Account & security, paste it into Home OS → Settings → Connected apps → Backup Manager Pro, and Backup Manager opens inside Home OS already signed in (one-time signed tickets).
- **Schedule builder & activity history**: pick days and time instead of writing cron, see the next run, and browse every backup / restore / verification.
- **Automatic-apps list**: choose which apps the schedule backs up from a searchable list (filter on / off, turn all or only the shown apps on or off) — made for servers with 100+ apps.
- **Appearance**: English / Vietnamese, light / dark / auto, accent colour, corner radius, glass strength, four icon variants and a splash screen; Settings → About checks GitHub Releases for a new version.
- **Mobile first**: built for iPhone Safari and the Home OS app frame (safe areas, bottom sheets, large touch targets).

---

## Quick Installation

You can deploy **Backup Manager Pro** directly via **CasaOS Custom Install (Import Docker Compose)**, **Portainer Stacks**, or standard **Docker Compose CLI**.

### Option 1: Docker Compose / CasaOS / Portainer Stack (Recommended)

Use the pre-built image from GitHub Container Registry (`ghcr.io`, amd64 + arm64). The file is ready for CasaOS (icon, title, descriptions), AppManager / Portainer and plain `docker compose`; the `homeos.core: backup` label makes Home OS show it as its Backup Manager app:

```yaml
name: backup-manager
services:
  backup-manager:
    image: ghcr.io/boystyle2010/backup-manager:latest
    container_name: backup-manager
    hostname: backup-manager
    restart: unless-stopped
    cpu_shares: 90
    environment:
      BACKUP_ROOT: /DATA/Backups
      TZ: America/Denver
      # Đăng nhập: lần đầu mở Web UI sẽ yêu cầu tạo tài khoản quản trị (lưu băm scrypt trong BACKUP_ROOT/.auth.json).
      # Hoặc đặt sẵn qua biến môi trường (khi đó không đổi mật khẩu trên giao diện được):
      # ADMIN_USER: admin
      # ADMIN_PASS: changeme_strong_password
      # Sau reverse proxy: IP của proxy (CIDR, phân cách dấu phẩy) và ĐÚNG MỘT header chứa IP client.
      # Không đặt header thì không tin header nào: mọi client dùng chung một khoá đăng nhập (IP của proxy).
      # Proxy phải GHI ĐÈ header này, không chuyển nguyên giá trị client gửi. X-Forwarded-For không dùng được.
      # nginx: proxy_set_header X-Real-IP $remote_addr;   Cloudflare Tunnel: CF-Connecting-IP
      # TRUSTED_PROXIES: 172.17.0.1/32
      # TRUSTED_PROXY_HEADER: X-Real-IP
      # Thư mục được phép ghi đè khi khôi phục (mặc định như dưới):
      # RESTORE_ROOTS: /DATA,/var/lib/docker/volumes
      # Cho phép nhúng iframe từ origin khác (Home OS cùng origin qua /proxy thì không cần):
      # EMBED_ORIGINS: https://home.example.lan
      # Tắt kiểm tra bản mới trên GitHub Releases (Cài đặt → Giới thiệu):
      # UPDATE_CHECK: "0"
      # Tắt hẳn đăng nhập (KHÔNG khuyến nghị: app có quyền root qua docker.sock):
      # AUTH_DISABLED: "1"
    ports:
      - mode: ingress
        target: 8095
        published: "8095"
        protocol: tcp
    volumes:
      - type: bind
        source: /var/run/docker.sock
        target: /var/run/docker.sock
      - type: bind
        source: /DATA
        target: /DATA
        bind:
          propagation: rslave # also see disks that are mounted below /DATA later (see README)
      - type: bind
        source: /var/lib/docker/volumes
        target: /var/lib/docker/volumes
      - type: bind
        source: /DATA/AppData/backup-manager/config
        target: /root/.config/rclone
    labels:
      icon: https://raw.githubusercontent.com/boystyle2010/backup-manager/main/icon.png
      homeos.core: backup
    x-casaos:
      envs:
        - container: BACKUP_ROOT
          description:
            en_us: Folder where backups, settings and the account are stored
            vi_vn: Thư mục lưu bản sao lưu, cài đặt và tài khoản
        - container: TZ
          description:
            en_us: Time zone for schedules
            vi_vn: Múi giờ cho lịch sao lưu
      ports:
        - container: "8095"
          description:
            en_us: Web UI port
            vi_vn: Cổng giao diện web
      volumes:
        - container: /var/run/docker.sock
          description:
            en_us: Docker socket (find, stop and recreate containers)
            vi_vn: Docker socket (tìm, dừng và tạo lại container)
        - container: /DATA
          description:
            en_us: CasaOS data (AppData to back up, Backups folder)
            vi_vn: Dữ liệu CasaOS (AppData cần sao lưu, thư mục Backups)
        - container: /var/lib/docker/volumes
          description:
            en_us: Docker named volumes
            vi_vn: Docker named volume
        - container: /root/.config/rclone
          description:
            en_us: rclone.conf for Cloud sync
            vi_vn: rclone.conf để đồng bộ Cloud

networks:
  default:
    name: backup-manager_default

x-casaos:
  architectures:
    - amd64
    - arm64
  main: backup-manager
  author: boystyle2010
  developer: boystyle2010
  category: Utilities
  hostname: ""
  icon: https://raw.githubusercontent.com/boystyle2010/backup-manager/main/icon.png
  index: /
  is_uncontrolled: false
  port_map: "8095"
  scheme: http
  store_app_id: backup-manager
  title:
    custom: Backup Manager Pro
    en_us: Backup Manager Pro
  tagline:
    en_us: Backup, restore and Cloud sync for your Docker apps
    vi_vn: Sao lưu, khôi phục và đồng bộ Cloud cho các app Docker
  description:
    en_us: Backs up the data and settings of every container, encrypts and syncs them to the Cloud with rclone, and restores or recreates an app in one tap.
    vi_vn: Sao lưu dữ liệu và cấu hình của mọi container, mã hoá và đồng bộ lên Cloud bằng rclone, khôi phục hoặc tạo lại app chỉ với một chạm.
  tips:
    before_install:
      en_us: The app controls Docker through docker.sock. Create the admin account on the first visit.
      vi_vn: App điều khiển Docker qua docker.sock. Tạo tài khoản quản trị ở lần mở đầu tiên.
```

### Option 2: Deploy via CLI

```bash
mkdir -p /DATA/AppData/backup-manager/config
cd /DATA/AppData/backup-manager
curl -fsSL https://raw.githubusercontent.com/boystyle2010/backup-manager/main/docker-compose.yml -o docker-compose.yml
docker compose up -d
```

Once started, open your browser at:
```text
http://<YOUR_SERVER_IP>:8095
```

On the first visit you create the admin account. The app controls Docker through `docker.sock` (root on the host), so keep it behind a login — see the optional variables below.

| Variable | Purpose |
|---|---|
| `ADMIN_USER` / `ADMIN_PASS` | Set the login in the compose file instead of the first-run screen |
| `TRUSTED_PROXIES` | CIDRs of your reverse proxy. Needed together with `TRUSTED_PROXY_HEADER` |
| `TRUSTED_PROXY_HEADER` | The one header in which that proxy puts the client IP, e.g. `X-Real-IP` or `CF-Connecting-IP`. Default: none, so every client behind the proxy shares one login lock. The proxy must **overwrite** the header (nginx: `proxy_set_header X-Real-IP $remote_addr;`), never pass on what the client sent. `X-Forwarded-For` is not supported |
| `RESTORE_ROOTS` | Folders a restore may write to (default `/DATA,/var/lib/docker/volumes`) |
| `EMBED_ORIGINS` | Other origins allowed to show the app in an iframe |
| `UPDATE_CHECK=0` | Do not check GitHub Releases for a new version (Settings → About) |
| `LOGIN_LOCK_SECONDS` | How long 3 failed sign-ins lock an IP (default `300`) |
| `AUTH_DISABLED=1` | Turn the login off (not recommended) |
| `SELF_CONTAINER_NAME` | Name of this container if you changed it (it is never stopped or backed up by itself) |
| `BACKUP_ROOT` | Where backups, settings and the account live (default `/DATA/Backups`) |
| `DOCKER_HOST` | Docker Engine API to use (default `unix:///var/run/docker.sock`) |

**Disks mounted below `/DATA`:** the compose file mounts `/DATA` with `propagation: rslave`, so Backup Manager also sees a disk or
share that you mount there later, and a backup or restore leaves it alone.
- **Existing installs (CasaOS, AppManager, Portainer):** a new image does not change your compose file. Add the two `bind:` lines
  under the `/DATA` volume yourself and apply it, so that the container is recreated. Check it with
  `docker inspect -f '{{range .Mounts}}{{.Destination}} {{.Propagation}}{{println}}{{end}}' backup-manager` (`/DATA rslave`).
- **Without `rslave`:** restart Backup Manager after every disk you mount below `/DATA`, before the next backup or restore.
- **If Docker refuses to start it** (`not a shared or slave mount`): the host does not share its mounts. Remove the two lines
  and restart the container after mounting a disk, as above.

**Known limits:** what a restore cannot do for you, and what to do after a power loss: [docs/KNOWN-LIMITS.md](docs/KNOWN-LIMITS.md).

**Lost the phone and the recovery codes?** On the server, delete `.totp.json` in `BACKUP_ROOT` (e.g. `sudo rm /DATA/Backups/.totp.json`). This turns two-step verification off; sign in with the password and turn it on again. Recovery codes in the old short format (`xxxx-xxxx`, made before 2.0.7) no longer work since 2.1.0.

**Failed sign-ins:** 3 wrong attempts (password, 2FA code, Home OS ticket) lock that IP for 5 minutes. 3 more within
24 hours block an unknown IP for good; it shows up in Settings → History (Security) and is sent as a notification.
An IP that has signed in successfully before is only ever locked for 5 minutes, never blocked. The same goes for the
address of a reverse proxy, because it stands for everybody behind it. In
Settings → Security → Blocked IPs you can **Unblock** an IP, or **Trust** it (someone you know: from then on it is
treated like your own devices). Locked out yourself? Delete `BACKUP_ROOT/.access_guard.json` and restart the container.

Everything the app stores (account, sessions, 2FA, API tokens, Home OS link, settings, history, signing keys) is kept in `BACKUP_ROOT`, next to the backups, so moving or reinstalling the container keeps it. Secrets (notification tokens, link codes, API tokens) are shown once and never sent back to the browser.

**Behind a reverse proxy after an update from 2.0.8 or older:** `TRUSTED_PROXIES` alone no longer trusts any header. Add
`TRUSTED_PROXY_HEADER`, otherwise all clients share one lock.

---

## How to Configure Rclone (Cloud Storage)

Each user configures their own private cloud storage credentials locally. Your `rclone.conf` is stored strictly on your host at `/DATA/AppData/backup-manager/config/rclone.conf` and is never shared.

### Method A: Paste `rclone.conf` Directly in the Web UI (Easiest)

1. Generate your `rclone.conf` on any computer with a web browser by running:
   ```bash
   rclone config
   ```
   *(Follow the interactive prompts to authenticate Google Drive, OneDrive, Dropbox, S3, etc., then run `rclone config file` to view the generated config content).*
2. Open **Backup Manager** (`http://<SERVER_IP>:8095`) -> tap the gear -> **Cloud connection**.
3. Tap **Edit rclone.conf**.
4. Paste your configuration block into the editor, for example:
   ```ini
   [gdrive]
   type = drive
   scope = drive
   token = {"access_token":"...","token_type":"Bearer","refresh_token":"...","expiry":"..."}
   ```
5. Click **Save rclone.conf**.
6. Set **Remote Destination Path** to your remote name and folder (e.g., `gdrive:CasaOS_Backups`) and click **Save Changes**.

### Method B: Generate Config Inside the Container via CLI

If you prefer configuring via SSH on your server:

```bash
docker exec -it backup-manager rclone config
```

### Method C: Recovery Key (`CBMKEY2`)

1. Once your cloud connection and backup policies are configured, go to **Settings** -> **Recovery key**, choose a passphrase (8+ characters) and tap **Export**.
2. Save the `CBMKEY2:...` string in a password manager; keep the passphrase separately.
3. On a new server, open **Settings** -> **Recovery key**, paste the key, enter the passphrase and tap **Import** to recover your cloud connection, schedules and the keys that verify your Cloud backups.
   Old `CBMKEY:` keys from earlier versions can still be imported.

### Encrypted backups made before 2.0.5: clean up the Cloud

Versions before 2.0.5 uploaded `container_spec.json` **unencrypted** next to an encrypted archive. It holds the
container's environment variables, so passwords and tokens in them were readable by anyone with access to that Cloud
folder. Updating stops new uploads but cannot take back a file that is already there:

1. Run **Settings** -> **Verify**. Affected Cloud versions are marked "plaintext container_spec on cloud".
2. Delete those versions from the Cloud (or push to the Cloud once, then delete only their `container_spec.json`: the
   push adds the encrypted `container_spec.json.enc`). Empty the trash / old file versions of the provider too.
3. **Change every password and token** that was in the `Env` of those containers.

---

## Upgrading the Container

Because our GitHub Actions workflow automatically checks and builds updated base images daily:

- **In CasaOS:** Click the three dots (`...`) on the **Backup Manager** app icon and select **Check then update**.
- **In Portainer:** Open the `backup-manager` container -> Click **Recreate** -> Enable **Re-pull image** -> Click **Recreate**.
- **Via CLI:**
  ```bash
  cd /DATA/AppData/backup-manager
  docker compose pull && docker compose up -d
  ```

### Moving from `casaos-backup-manager` (old name)

The project was renamed from `casaos-backup-manager` to `backup-manager`. New images are published as
`ghcr.io/boystyle2010/backup-manager`; the old image name no longer receives updates. Your backups, account and
signing keys live in `BACKUP_ROOT` (`/DATA/Backups`) and are not affected. Only the rclone folder moves:

```bash
docker stop casaos-backup-manager && docker rm casaos-backup-manager
mv /DATA/AppData/casaos-backup-manager /DATA/AppData/backup-manager
cd /DATA/AppData/backup-manager
curl -fsSL https://raw.githubusercontent.com/boystyle2010/backup-manager/main/docker-compose.yml -o docker-compose.yml
docker compose up -d
```

In CasaOS / Portainer: remove the old app, then install it again from the new `docker-compose.yml`.

---

## Developing the UI

The Docker image builds the UI itself. To work on it locally:

```bash
cd web && npm ci && npm run build      # or: npm run watch
cd .. && WEB_ROOT=web BACKUP_ROOT=/tmp/cbm go run ./cmd/backup-manager   # WEB_ROOT: serve the UI from disk
```

Edit the sources, not the build output:

- **Pages:** `web/pages/` (`index.html`, `settings.html`, `login.html` and one partial per Settings page or
  dashboard sheet, joined by `<!-- @include … -->`). `web/*.html` are built.
- **Strings:** `web/i18n/en.json` and `vi.json`. The build stops if a key or a `{placeholder}` is missing in one language.
- **Settings logic:** shared state and saving in `static/js/settings.js`, each page in `static/js/settings/<page>.js`.
- **Styles:** Tailwind 4 utilities first. `static/css/tailwind.input.css` holds the `@theme` tokens (`text-muted`,
  `bg-glass`, `rounded-card`, …) and the variants `light:`, `dark:`, `radius-round|soft|crisp:`; `tokens.css` the runtime
  variables (theme, accent, corner style), `base.css` page-wide rules, `glass.css` only the glass components.

`web/*.html`, `web/static/js/strings.js`, `web/static/vendor/` and `web/static/css/app.css` are build output and are not committed.

The UI only uses the JSON API described in [`docs/API.md`](docs/API.md) and relative URLs, so it works at `/`, behind the Home OS proxy, and with any backend that follows that contract.

## Server

One static Go binary (`cmd/backup-manager`, packages in `internal/`) with the UI built in, plus rclone, on distroless:
no shell, no Python, no openssl or zstd binaries. Version 2.0 replaced the Python / FastAPI server with the same API and
the same files in `BACKUP_ROOT`, so updating keeps the account, 2FA, API tokens, settings and every backup.

```bash
cd web && npm ci && npm run build && cd ..
go run ./cmd/backup-manager                         # LISTEN_ADDR=0.0.0.0:8095, same variables as above
docker build -t backup-manager .
```

Tests: `go test ./...` runs the unit tests and the black-box HTTP suite in `tests/parity` (fake Docker Engine API,
local rclone remote; `rclone` and `zstd` on the PATH). `PARITY_RACE=1` builds the server with the race detector.
`tests/parity/testdata/python-root.tar.gz` is a `BACKUP_ROOT` written by the last Python release; the suite checks the
Go server takes it over. `tests/docker-e2e.sh <image>` backs up and restores a real container (CI runs it).

---

## Releases

Pushing to `main` (changes under `cmd/`, `internal/`, `web/`, `go.mod`, `Dockerfile`, …) runs the workflow: it runs the tests, bumps the patch version (or uses `ARG APP_VERSION` from the `Dockerfile` when that line changed), writes `CHANGELOG.md`, builds the amd64 + arm64 image, pushes it to `ghcr.io/boystyle2010/backup-manager` (and `:latest` of the old `casaos-backup-manager` name) and creates the GitHub release.

---

## Project Structure

```text
backup-manager/
├── .github/workflows/
│   ├── auto-update-base.yml  # Daily CI/CD bot: updates Go / rclone / modules, CHANGELOG.md & GHCR image
│   └── tests.yml             # Tests on every branch push
├── cmd/backup-manager/       # Server entry point (+ healthcheck subcommand)
├── internal/                 # Go packages: auth, engine, docker, rclone, settings, safety, httpapi, …
├── tests/
│   ├── parity/               # Black-box HTTP suite (+ a BACKUP_ROOT from the Python release)
│   └── docker-e2e.sh         # Backup / restore against a real Docker daemon (CI)
├── web/                      # Static UI (no server templates), embedded in the binary
│   ├── pages/                # Page sources: index / settings / login + one partial per page or sheet
│   ├── i18n/                 # UI strings: en.json, vi.json (same keys, checked at build)
│   ├── package.json          # npm run build: vendor libs, i18n, pages, Tailwind v4
│   ├── scripts/              # vendor.mjs, i18n.mjs (→ static/js/strings.js), pages.mjs (→ *.html)
│   └── static/
│       ├── css/              # tailwind.input.css (@theme, variants), tokens / base / glass.css (app.css is built)
│       ├── js/               # api, boot, app, settings (+ settings/<page>.js), login, i18n, icon sprite
│       └── icons/            # Icon variants (sky, violet, sunset, graphite)
├── docs/
│   ├── API.md                # HTTP API contract between the UI and the server
│   ├── SECURITY-REVIEW.md    # Code & security review notes
│   └── PLAN-GO-TAILWIND.md   # Plan for the Go backend + Tailwind 4 clean-up
├── LICENSE                   # MIT
├── icon.svg / icon.png       # App icon (512x512, Home OS style)
├── Dockerfile                # Image: UI build → static Go binary → rclone (SHA256SUMS) → distroless
├── go.mod / go.sum           # Go modules
├── docker-compose.yml        # Ready-to-use deployment stack
├── CHANGELOG.md              # Release & dependency history (written by CI, do not edit)
└── README.md                 # Project documentation
```

---

## License

Released under the [MIT License](LICENSE) — free to use, modify and distribute, provided the copyright notice is kept. The software is provided "as is", without warranty.

Copyright (c) 2026 boystyle2010. The app icon is original work by the author. Third-party components (Go modules, Alpine.js, Tailwind CSS, Plus Jakarta Sans, Rclone) keep their own licenses.
