# Backup Manager — HTTP API contract

The web UI in `web/` is plain static files that talk to the server only through this JSON API.
The Go server (`cmd/backup-manager`) serves the built `web/` and implements the routes below; `tests/parity` checks
them over HTTP. (Until 2.0 a Python / FastAPI server served the same contract; the files it wrote in `BACKUP_ROOT` are
read as is.) The server reaches Docker through `DOCKER_HOST` (default `unix:///var/run/docker.sock`).

## Conventions

- All URLs in the UI are **relative** (`api/overview`, `static/...`, `login`, `settings`), so the app
  works at `/` and behind the Home OS proxy at `/proxy/<id>/`. Server redirects use absolute paths
  (`/login?rd=/`); the Home OS proxy adds its prefix to `Location`.
- Requests and responses are JSON. Errors: HTTP status + `{"detail": "<text or code>"}`.
  Machine codes the UI translates: `setup_required`, `already_configured`, `bad_username`,
  `weak_password`, `bad_password`, `totp_required`, `totp_invalid`, `no_channels`, `no_remote`,
  `no_rclone_conf`, `too_many_tokens`, `bad_token_request`, `not_available`.
- **CSRF:** every `POST/PUT/PATCH/DELETE` under `/api/` must carry the header `X-CBM-CSRF: 1`, and is
  refused (403) when `Sec-Fetch-Site: cross-site`. The UI sends it in `static/js/api.js`.
- **Session:** cookie `cbm_sess` (HttpOnly, SameSite=Lax, `Secure` on HTTPS, `Path` = the
  `X-Forwarded-Prefix` from Home OS when it matches `/proxy/<id>`, else `/`).
  Value: `base64url(user|expiry|sid).<hmac-sha256>` with the HMAC key derived from a server secret **and** the current
  credentials, so changing the password ends every session. `sid` must also exist in `BACKUP_ROOT/.sessions.json`
  (device list: created, last_seen, ip, user agent; max 50), so a single device can be signed out.
- **API tokens:** `Authorization: Bearer cbm_…` instead of the cookie (no CSRF header needed). Stored as sha256 in
  `.api_tokens.json`. Scope `read`: `GET /api/{health,task-status,overview,history}`; scope `backup`: read +
  `POST /api/backup/{app}` and `POST /api/backup-batch`. Invalid token → 401, route outside the scope → 403.
- Without a valid session: `/api/*` → 401, pages → 302 `/login?rd=<path>`.
  Public: `/login`, `/api/login`, `/api/logout`, `/api/health`, `/api/auth/status`,
  `/api/auth/setup`, `/api/auth/homeos`, `/manifest.json`, `/static/*`.
- Security headers on every response: `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: same-origin`, CSP `default-src 'self'` (+ `frame-ancestors 'self' $EMBED_ORIGINS`),
  `X-Frame-Options: SAMEORIGIN` (dropped when `EMBED_ORIGINS` is set), `Cache-Control: no-store` on `/api/*`.
- Failed sign-ins (password, 2FA code, password change, Home OS ticket) per client IP: 3 failures → locked for
  `LOGIN_LOCK_SECONDS` (default 300) → 429 `too_many_attempts`. 3 more failures within 24 h from an IP that never
  signed in → blocked until an admin unblocks it: every `/api/*` except `/api/health` and `/api/auth/status`
  → 403 `ip_blocked`. Known IPs are only ever locked. 100 failures / 5 min from unknown IPs → all unknown IPs
  locked. Lock, block and unblock are written to History (kind `security`) and blocks are notified.
  State: `BACKUP_ROOT/.access_guard.json` (delete it to clear every block).
  The client IP is the TCP peer. Only when the peer is in `TRUSTED_PROXIES` and `TRUSTED_PROXY_HEADER` names a header
  (default: none), the IP in that one header counts; it must be there once and hold a single IP. The proxy must
  overwrite it. `X-Forwarded-For` and `Forwarded` are refused. Without the header every client is the proxy's address.
  A proxy address (in `TRUSTED_PROXIES`, or a private / loopback peer that sends forwarding headers) is only ever
  locked, never blocked. At most 2000 IPs stay blocked; the oldest block is lifted first.

## Pages

| Route | File |
|---|---|
| `GET /` | `web/index.html` (built from `web/pages/`) |
| `GET /settings` | `web/settings.html` (sub-pages by hash: `#policy`, `#schedule`, `#autoapps`, `#encryption`, `#verify`, `#cloud`, `#recovery`, `#notify`, `#history`, `#appearance`, `#security`, `#about`) |
| `GET /login` | `web/login.html` (302 to `/` when already signed in or auth disabled) |
| `GET /static/*` | `web/static/*` |
| `GET /manifest.json` | PWA manifest |

## Auth

| Method & path | Body | Response |
|---|---|---|
| `GET /api/health` | – | `{"status":"ok"}` |
| `GET /api/auth/status` | – | `{mode: "disabled"\|"env"\|"stored"\|"setup", setup_required, logged_in, blocked, totp, can_change_password, version}` (`blocked`: this IP is blocked → the login page shows only a notice) |
| `POST /api/auth/setup` | `{username, password}` (password ≥ 8) | `{ok:true}` + session cookie. 409 `already_configured` once an account exists |
| `POST /api/login` | `{username, password, remember, code}` | `{ok:true}` + cookie (30 days with `remember`, else 24 h). 401 / 409 `setup_required` / 429. With two-step verification on: 401 `totp_required` when `code` is empty, 401 `totp_invalid` when wrong. `code` = 6 digits or a recovery code (`xxxxxxxxxxxxxxxx-xxxxxxxxxxxxxxxx`; the older `xxxx-xxxx` codes are refused since 2.1.0) |
| `POST /api/auth/password` | `{current_password, new_password}` | `{ok:true}` + new cookie (only in `stored` mode) |
| `POST /api/logout` | – | `{ok:true}`, signs out this device, clears cookie |
| `GET /api/auth/security` | – | `{sessions:[{id, created, last_seen, exp, ip, ua, current}], totp:{enabled, since, recovery_left, recovery_old}, tokens:[{id, name, scope, prefix, created, last_used}], can_manage, blocked_ips:[{ip, since, reason, until}], this_ip}` (`until` null = blocked, else locked until that epoch time) |
| `DELETE /api/auth/blocked-ips/{ip}?trust=1` | – | `{ok, found}` (400 `bad_ip`); unblocks (and unlocks) the IP, `trust=1` also marks it known so it is never blocked again |
| `DELETE /api/auth/sessions/{sid}` | – | `{ok, self}` |
| `POST /api/auth/sessions/revoke-others` | – | `{ok}` |
| `POST /api/auth/2fa/begin` | `{password}` | `{secret, uri}` (`otpauth://totp/…`, SHA-1, 6 digits, 30 s); 400 `bad_password` |
| `POST /api/auth/2fa/confirm` | `{code}` | `{ok, recovery_codes:[8 × 32 hex with a dash]}` (shown once). Codes are stored as `v2:<saltHex>:<hmac-sha256>`. The old unsalted SHA-256 of a 32-bit code (v1) is refused since 2.1.0; `recovery_old` counts those, `recovery_left` only the ones that work |
| `POST /api/auth/2fa/disable` | `{password, code}` | `{ok}` |
| `POST /api/auth/tokens` | `{name (1–40), scope: "read"\|"backup", password}` | `{token}` (shown once; max 20). `password` is the account password (omitted when auth is disabled). 400 `bad_password` |
| `DELETE /api/auth/tokens/{id}` | – | `{ok}` |
| `POST /api/auth/homeos-link` | `{password}` | `{code}` — "Sign-in from Home OS" link code `hos_…` (shown once; a new one replaces the old) |
| `DELETE /api/auth/homeos-link` | `{password}` | `{ok}`. `password` is the account password (omitted when auth is disabled) |
| `GET /api/auth/homeos?ticket=&next=` | – (public) | 302 to `next` with a new session cookie, or to `/login?rd=next` when the ticket is bad. Ticket (signed by Home OS, same format as AppManager Pro): `v1.<b64url JSON {iss:"homeos", user, iat, exp, nonce}>.<b64url HMAC-SHA256(code, "v1." + JSON part)>`, `exp − iat ≤ 120 s`, each nonce once. `next` must be a path in this app (no `//`, `\`, `/api/`) |

Credential modes: `ADMIN_PASS` env → `env`; else `BACKUP_ROOT/.auth.json` (scrypt) → `stored`;
else `setup` (first run creates the account); `AUTH_DISABLED=1` → `disabled`.

## Data

`GET /api/overview?refresh_cloud=<bool>` → `refresh_cloud` takes the single task slot while it
lists the remote (same slot as backup, restore, delete, retention). If that slot is busy, or this
request loses the race, the cached catalog is returned and `cloud_refresh_busy` is true. The overview
itself still returns 200. A refresh cats at most 64 unknown manifests; the rest wait for the next refresh.

```jsonc
{
  "version": "2.0.0",
  "auth": {"mode": "stored", "user": "admin", "can_change_password": true},
  "auth_enabled": true,
  "disk": {"total_gb", "used_gb", "free_gb", "percent", "backup_size_mb", "appdata_size_mb"},
  "containers": [{"id", "name", "image", "status", "network_mode",
                  "data_mounts": [{"type", "source", "destination"}],
                  "backup_count", "ssd_count", "cloud_count", "has_ssd", "has_cloud", "latest_backup"}],
  "app_names": [], "ssd_apps": [], "cloud_apps": [],
  "backups": [{"app_name", "version_id", "timestamp_str", "image", "archive_file", "encrypted",
               "size_mb", "mounts_map", "on_ssd", "on_cloud", "signed"}],
  "settings": { /* see Settings; never contains encryption_password */ "encryption_password_set": true },
  "last_report": {"report_id", "unread_by_admin", "succeeded": [], "skipped": []},
  "rclone": {"configured": true, "remotes": ["gdrive"]},   // never the rclone.conf text
  "task": { /* see Tasks */ },
  "schedule_next": {"auto_backup_all": "2026-12-14 03:00:00", "auto_backup_ha": "…", "verify": "…"},
  "verify": {"at", "status", "checked", "problems", "trigger"},        // last verification, without items
  "apps_config": {"<app>": { /* per-app settings, only apps that differ from the defaults */ }},
  "notify_channels": ["telegram", "ntfy", "discord", "webhook"],     // configured ones
  "zstd_available": true,
  "cloud_refresh_busy": false
}
```

`GET /api/cloud/apps` → `{"apps": ["name", ...]}` (folders under `<remote>/apps`, safe names only).

## Settings

`POST /api/settings` — partial update; only these keys are accepted, anything else is ignored.
Changing `encryption_enabled`, or sending a new `encryption_password`, also requires `password`
(the account password). A schedule-only save does not. Skipped when auth is disabled.
`encryption_password: null` keeps the stored password and does not ask again.

| Key | Type / rule |
|---|---|
| `schedule_enabled`, `ha_schedule_enabled`, `ha_auto_clean`, `encryption_enabled` | bool |
| `schedule`, `ha_schedule` | 5-field cron |
| `backup_mode` | `local` \| `local_cloud` \| `cloud` |
| `retention_count` | int 1–100 |
| `max_app_size_gb` | number 0.1–10000 |
| `min_free_ssd_gb` | number 0–10000 |
| `excluded_auto_apps` | list of names `^[A-Za-z0-9_.-]{1,128}$` |
| `rclone_remote`, `rclone_remote_2` (mirror, `""` = off) | `remote:path`, must not start with `-` |
| `rclone_bwlimit` | rclone `--bwlimit`: `""`, `off`, `10M`, `10M:2M` or a timetable `08:00,2M 23:00,off` |
| `encryption_password` | string; omit or `null` = keep current; required when turning encryption on |
| `retention_mode` | `count` (keep `retention_count` newest) \| `gfs` (newest per day / ISO week / month) |
| `gfs_daily`, `gfs_weekly`, `gfs_monthly` | int 0–120 |
| `cloud_retention_count` | int 0–500 (0 = same rule as SSD) |
| `compression` | `gzip` \| `zstd` (new backups only) |
| `verify_enabled`, `verify_cloud`, `verify_extract` | bool |
| `verify_schedule` | 5-field cron |
| `notify_on` | `off` \| `errors` \| `always` · `notify_lang`: `vi` \| `en` |
| `notify_telegram_chat` | chat id · `notify_ntfy_url`: http(s) topic URL |
| `notify_telegram_token`, `notify_ntfy_token`, `notify_discord_webhook`, `notify_webhook_url` | write-only secrets: `null`/omitted = keep, `""` = remove; never returned (`<key>_set` flags instead) |

Cron is standard crontab: day-of-week `0`/`7` = Sunday (converted for APScheduler, which counts from Monday).

Per-app: `GET /api/apps/{app}/settings` → `{stop_during_backup, excludes[], pre_cmd, post_cmd, retention_count, auto,
builtin_excludes[]}` (`builtin_excludes`: folders always skipped for this app, e.g. AppManager Pro's `app-backups` and
`trivy`; a restore leaves them where they are, while folders in `excludes` are cleared as before);
`POST` the same keys (excludes ≤ 50 patterns relative to the mount, no `..`; commands ≤ 1000 chars, run with
`sh -c` inside the app's own container, 15 min max; a failing `pre_cmd` skips the app; `retention_count` 0 = global).
Stored in `BACKUP_ROOT/apps_config.json`; `auto` edits `excluded_auto_apps`.

→ `{"status":"saved","settings":{...public settings}}`, 400 `{detail}` on a bad value.

`GET /api/rclone/config` → `{config_text, path}`. Header `X-Cbm-Password` is the account password
(not required when auth is disabled). `POST /api/rclone/config` `{config_text}` (≤ 256 KB) → `{status, remotes}`.

### Recovery key

- `POST /api/recovery-key/export` `{passphrase, password}` (`passphrase` ≥ 8) → `{recovery_key}`.
  `password` is the account password (omitted when auth is disabled).
  Format `CBMKEY2:` + base64url(`salt[16] | nonce[12] | AES-256-GCM(ciphertext)`), key = scrypt(passphrase, salt, n=2^15, r=8, p=1),
  AAD = `CBMKEY2:`. Plaintext JSON: `{rclone_conf, settings, manifest_keys}` (settings include the archive encryption password).
- `POST /api/recovery-key/import` `{recovery_key, passphrase, password}` → `{status:"restored", remotes}`.
  `password` is the account password (omitted when auth is disabled).
  Legacy `CBMKEY:` (unencrypted base64) is still accepted.

### Updates

`GET /api/update/check?force=<bool>` →
`{current, enabled, repo_url, latest, url, notes, published_at, has_update, checked_at}`.
The server reads the public latest GitHub Release of this repository (`vX.Y.Z`), caches it 6 h
(`force` refreshes at most once a minute) and sends nothing about the install. `UPDATE_CHECK=0` turns it off
(`enabled: false`). 502 `update_check_failed` when GitHub cannot be reached and nothing is cached.

### Monitoring

| Method & path | Body | Response |
|---|---|---|
| `POST /api/notify/test` | – | `{results: {<channel>: "ok" \| "<error>"}}`; 400 `no_channels` |
| `POST /api/cloud/test` | `{which: 1\|2}` (primary / mirror) | `{ok, ms, remote, about: {total, used, free} \| null}` or `{ok:false, error}` |
| `POST /api/verify/run` | – | starts a `verify` task |
| `GET /api/verify/report` | – | `{at, status, checked, problems, warnings, trigger, items:[{app, version, where: "ssd"\|"cloud"\|"mirror", ok, issues[], warnings[], notes[]}]}`. `warnings` (Cloud items): `not encrypted on cloud`; they do not change `ok`, `problems` or `status`. Not given for rclone `crypt` remotes |
| `GET /api/history?limit=&kind=` | – | `{items:[{id, kind: backup\|restore\|verify\|cloud_sync\|cloud_pull\|security, status, title, detail, trigger, started, duration_s, size_mb, items[]}]}` (newest first, 300 kept) |
| `DELETE /api/history` | – | `{ok}` |

Notification payloads: Telegram `sendMessage`, ntfy POST (Title as RFC 2047 / Priority / Tags headers), Discord webhook `content`,
generic webhook POST JSON `{event, level, title, message, app, version, …, source: "backup-manager"}`.

## Tasks (one at a time)

| Method & path | Body | Notes |
|---|---|---|
| `POST /api/backup/{app}` | – | `app` = name or `ALL` |
| `POST /api/backup-batch` | `{app_names: [...]}` (1–500) | |
| `POST /api/restore` | `{app_name, version_id, source: "ssd"\|"cloud", recreate_container, allow_unverified, allow_missing}` | Every mount is checked before the first one is replaced. A mounted file that the backup left out by name (`.old`, `.db-wal`, …; versions up to 2.0.8) → `needs_confirm`; other missing mounts (sockets, paths gone while packing) are left as they are and named in the result. `recreate_container` renames the old container to `<app>-cbm-old-<hex>` and removes it only after the new one has started; on failure it gets its name back. The new container gets all of `Config` and `HostConfig` and every network with its aliases and fixed IP; a MAC address only when `Config.MacAddress` has it. Missing networks are created with default settings. Anonymous volumes are attached again. The old data is deleted only after the container has started: if that fails, data and container are both put back. With no old container (a new machine) the restored data stays. A started container is watched for 5 s: if it dies, restarts or is still not running, the result says so (nothing is undone). If a mount cannot be replaced, the ones before it get their old data back; the result names other running containers that share a restored path and need a restart |
| `DELETE /api/backup/{app}/{version}?target=ssd\|cloud\|both` | – | `version` = id or `ALL`. Holds the single task slot until the purge finishes (400 with the usual busy detail if another task holds it). `{status, target}`: `deleted` / `deleted_all` when every requested side is gone (cloud not configured counts as success); `half_deleted` when one of ssd/cloud succeeded and the other failed; `delete_failed` when every requested side failed. Cloud purge is synchronous |
| `POST /api/cloud/sync-up` | `{app_name: "ALL"\|name}` | push SSD → Cloud |
| `POST /api/cloud/pull-catalog` | `{app_name}` | bring the versions that are missing on the SSD from the Cloud (primary, then mirror), checked before they are stored. Task `status: "error"` when any was refused; the others are kept |
| `GET /api/task-status` | – | `{active, task_type, title, detail, progress, status, updated_at}` |
| `POST /api/task/cancel` | – | |
| `POST /api/report/ack` | – | mark the last report as read |

`status`: `running` · `success` · `error` · `cancelled` · `needs_confirm`
(restore of an unsigned legacy backup: ask the user, then repeat with `allow_unverified: true`; or a mounted file is missing: repeat with `allow_missing: true`).
Busy → 400.

## Backup layout & integrity

```
BACKUP_ROOT/
  .auth.json  .session_secret  .manifest_keys      (0600)
  settings.json  cloud_index_cache.json  last_run_report.json (0600)
  .cloud-staging/          downloads that are not checked yet (emptied at start)
  apps/<app>/<version>/    <version> = YYYYmmdd_HHMMSS, the second it was made in, or the next free one
    manifest.json          {app_name, version_id, timestamp_str, image, archive_file, encrypted,
                            sha256, spec_sha256, size_mb, mounts_map[{arcname, source, destination}],
                            skipped_mounts[path] (only when there are any), synced_cloud, sig}
    container_spec.json    docker inspect of the container (0600); encrypted backups: container_spec.json.enc instead
    .incomplete            only while the version is being made
    appdata.tar.gz[.enc]   one top-level dir per mount: mount_0, mount_1, ...
    appdata.tar.zst[.enc]  same, when compression = zstd (manifest "compression": "zstd")
  apps_config.json  history.json  verify_report.json  .sessions.json  .totp.json  .api_tokens.json  .homeos_link.json
```

- `sig` = hex HMAC-SHA256 over the canonical JSON of
  `{app_name, version_id, archive_file, encrypted, sha256, spec_sha256, mounts_map}` (`json.dumps(sort_keys=True, separators=(",", ":"))`) with the first key in
  `.manifest_keys` (exported inside the recovery key so another machine can verify Cloud backups).
- `apps/` is 0700 (tightened at start). `BACKUP_ROOT` and the rclone folder are created 0700; existing ones keep their mode.
- `manifest.json` is written last and atomically: a folder without it is unfinished. The next backup of that app removes
  unfinished folders that have `.incomplete`, and those without it when they hold only this app's files, are a day old and a newer
  complete version exists. Only complete versions named with a real `YYYYmmdd_HHMMSS` date and time are uploaded (the result names the others), and of those only `manifest.json`, the
  `archive_file` and the spec (`.enc` for an encrypted backup).
- Retention counts a version by these signs: a version id as name, a manifest of the right shape whose signature
  verifies (or that has none, from an old release), and an archive that is there and not empty. It does not read
  the archive: damage inside it is found by the verification, not here. Anything else is neither
  counted nor deleted, apart from folders without a manifest that are older than every kept version. Unsigned versions never
  push a signed one out. If the primary remote cannot be read, no remote is purged and only the versions on the SSD count
  there; an unreadable mirror is left alone.
- Backup and restore stop at every mount point inside a mount, and at sub-folders that another container mounts for writing
  and that are backed up with it. These are not packed (`skipped_mounts`, and named in the result), and a restore leaves them
  in place, also when an older archive holds a copy. Mounts made on the host after the Backup Manager container started are
  only seen when `/DATA` is mounted with `rslave` propagation, as in `docker-compose.yml`.
- Whatever comes from the Cloud (pull, or restore with `source: "cloud"`) lands in `.cloud-staging` first. A version whose
  name is not a real `YYYYmmdd_HHMMSS` date and time is refused before any download, signed or not. Then: manifest and signature,
  then size (`max_app_size_gb`, `min_free_ssd_gb`), then the archive with its SHA-256 and the spec. Only a version that passed is
  moved to `apps/`, in one rename. A copy that fails is tried from the mirror. A good version on the SSD is never replaced; a
  damaged one only by a signed copy.
- `spec_sha256` is the hash of `container_spec.json.enc` (encrypted, since 2.0.5) or of the plaintext spec (all others). For
  an encrypted backup made before 2.0.5 the Cloud push adds an `.enc` whose **decrypted** content has the signed hash. It is
  only made when the current password opens that archive and the spec inside it is identical, so one backup never needs
  two passwords. With no spec file, restore uses the copy inside the archive if it has the signed hash.
- A backup of more than 5,000,000 entries or 16 TiB is refused, because restore refuses it.
- `.enc` archives (manifest `"encryption": "aes-256-gcm"`): header `"CBMENC1\n"`, log2 N, r, p (1 byte each),
  16-byte salt, 7-byte nonce prefix, chunk size (4 bytes BE) = 38 bytes; key = scrypt(password, salt, N, r, p, 32).
  Then 1 MiB chunks, each AES-256-GCM sealed with nonce = prefix ‖ index (4 BE) ‖ last-flag (1) and the header as
  additional data, so reordered, cut or extended files fail. Older archives (no `encryption` field) are
  `openssl enc -aes-256-cbc -salt -pbkdf2` (10000 iterations) and are still read.
- Restore refuses: a bad signature, a spec whose sha256 differs, names outside
  `^[A-Za-z0-9_.-]{1,128}$`, `archive_file` other than `appdata.tar.{gz,zst}[.enc]`, `arcname` other than
  `mount_N`, and any mount `source` outside `RESTORE_ROOTS` (default `/DATA,/var/lib/docker/volumes`)
  or inside `BACKUP_ROOT`.

## Home OS embedding

The UI detects Home OS (`window.__homeosShim`, the parent's `--glass-blur`, or `?embed=homeos`),
copies its theme / accent / language / glass level, sets `html.in-homeos`, posts
`{type:"homeos:ready", source:"backup-manager"}` to the parent and `{type:"homeos:close"}` from its back button.
