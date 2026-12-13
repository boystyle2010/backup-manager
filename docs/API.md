# Backup Manager — HTTP API contract

The web UI in `web/` is plain static files that talk to the server only through this JSON API.
Any backend (today FastAPI in `app/main.py`, later Go) that serves `web/` and implements the routes
below works with the UI unchanged.

## Conventions

- All URLs in the UI are **relative** (`api/overview`, `static/...`, `login`, `settings`), so the app
  works at `/` and behind the Home OS proxy at `/proxy/<id>/`. Server redirects use absolute paths
  (`/login?rd=/`); the Home OS proxy adds its prefix to `Location`.
- Requests and responses are JSON. Errors: HTTP status + `{"detail": "<text or code>"}`.
  Machine codes the UI translates: `setup_required`, `already_configured`, `bad_username`,
  `weak_password`.
- **CSRF:** every `POST/PUT/PATCH/DELETE` under `/api/` must carry the header `X-CBM-CSRF: 1`, and is
  refused (403) when `Sec-Fetch-Site: cross-site`. The UI sends it in `static/js/api.js`.
- **Session:** cookie `cbm_sess` (HttpOnly, SameSite=Lax, `Secure` on HTTPS, `Path` = the
  `X-Forwarded-Prefix` from Home OS when it matches `/proxy/<id>`, else `/`).
  Value: `base64url(user|expiry).<hmac-sha256>` with the HMAC key derived from a server secret **and** the current
  credentials, so changing the password ends every session.
- Without a valid session: `/api/*` → 401, pages → 302 `/login?rd=<path>`.
  Public: `/login`, `/api/login`, `/api/logout`, `/api/health`, `/api/auth/status`,
  `/api/auth/setup`, `/manifest.json`, `/static/*`.
- Security headers on every response: `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: same-origin`, CSP `default-src 'self'` (+ `frame-ancestors 'self' $EMBED_ORIGINS`),
  `X-Frame-Options: SAMEORIGIN` (dropped when `EMBED_ORIGINS` is set), `Cache-Control: no-store` on `/api/*`.
- Login rate limit: 10 failures / 5 min per client IP, 100 / 5 min overall → 429.
  `X-Forwarded-For` / `X-Real-IP` count only when the peer is in `TRUSTED_PROXIES`.

## Pages

| Route | File |
|---|---|
| `GET /` | `web/index.html` |
| `GET /settings` | `web/settings.html` (sub-pages by hash: `#policy`, `#schedule`, `#encryption`, `#cloud`, `#recovery`, `#appearance`, `#security`, `#about`) |
| `GET /login` | `web/login.html` (302 to `/` when already signed in or auth disabled) |
| `GET /static/*` | `web/static/*` |
| `GET /manifest.json` | PWA manifest |

## Auth

| Method & path | Body | Response |
|---|---|---|
| `GET /api/health` | – | `{"status":"ok"}` |
| `GET /api/auth/status` | – | `{mode: "disabled"\|"env"\|"stored"\|"setup", setup_required, logged_in, can_change_password, version}` |
| `POST /api/auth/setup` | `{username, password}` (password ≥ 8) | `{ok:true}` + session cookie. 409 `already_configured` once an account exists |
| `POST /api/login` | `{username, password, remember}` | `{ok:true}` + cookie (30 days with `remember`, else 24 h). 401 / 409 `setup_required` / 429 |
| `POST /api/auth/password` | `{current_password, new_password}` | `{ok:true}` + new cookie (only in `stored` mode) |
| `POST /api/logout` | – | `{ok:true}`, clears cookie |

Credential modes: `ADMIN_PASS` env → `env`; else `BACKUP_ROOT/.auth.json` (scrypt) → `stored`;
else `setup` (first run creates the account); `AUTH_DISABLED=1` → `disabled`.

## Data

`GET /api/overview?refresh_cloud=<bool>` →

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
  "task": { /* see Tasks */ }
}
```

`GET /api/cloud/apps` → `{"apps": ["name", ...]}` (folders under `<remote>/apps`, safe names only).

## Settings

`POST /api/settings` — partial update; only these keys are accepted, anything else is ignored:

| Key | Type / rule |
|---|---|
| `schedule_enabled`, `ha_schedule_enabled`, `ha_auto_clean`, `encryption_enabled` | bool |
| `schedule`, `ha_schedule` | 5-field cron |
| `backup_mode` | `local` \| `local_cloud` \| `cloud` |
| `retention_count` | int 1–100 |
| `max_app_size_gb` | number 0.1–10000 |
| `min_free_ssd_gb` | number 0–10000 |
| `excluded_auto_apps` | list of names `^[A-Za-z0-9_.-]{1,128}$` |
| `rclone_remote` | `remote:path`, must not start with `-` |
| `encryption_password` | string; omit or `null` = keep current; required when turning encryption on |

→ `{"status":"saved","settings":{...public settings}}`, 400 `{detail}` on a bad value.

`GET /api/rclone/config` → `{config_text, path}` · `POST /api/rclone/config` `{config_text}` (≤ 256 KB) → `{status, remotes}`.

### Recovery key

- `POST /api/recovery-key/export` `{passphrase}` (≥ 8) → `{recovery_key}`
  Format `CBMKEY2:` + base64url(`salt[16] | nonce[12] | AES-256-GCM(ciphertext)`), key = scrypt(passphrase, salt, n=2^15, r=8, p=1),
  AAD = `CBMKEY2:`. Plaintext JSON: `{rclone_conf, settings, manifest_keys}` (settings include the archive encryption password).
- `POST /api/recovery-key/import` `{recovery_key, passphrase}` → `{status:"restored", remotes}`.
  Legacy `CBMKEY:` (unencrypted base64) is still accepted.

### Updates

`GET /api/update/check?force=<bool>` →
`{current, enabled, repo_url, latest, url, notes, published_at, has_update, checked_at}`.
The server reads the public latest GitHub Release of this repository (`vX.Y.Z`), caches it 6 h
(`force` refreshes at most once a minute) and sends nothing about the install. `UPDATE_CHECK=0` turns it off
(`enabled: false`). 502 `update_check_failed` when GitHub cannot be reached and nothing is cached.

## Tasks (one at a time)

| Method & path | Body | Notes |
|---|---|---|
| `POST /api/backup/{app}` | – | `app` = name or `ALL` |
| `POST /api/backup-batch` | `{app_names: [...]}` (1–500) | |
| `POST /api/restore` | `{app_name, version_id, source: "ssd"\|"cloud", recreate_container, allow_unverified}` | |
| `DELETE /api/backup/{app}/{version}?target=ssd\|cloud\|both` | – | `version` = id or `ALL` |
| `POST /api/cloud/sync-up` | `{app_name: "ALL"\|name}` | push SSD → Cloud |
| `POST /api/cloud/pull-catalog` | `{app_name}` | refresh the Cloud catalog |
| `GET /api/task-status` | – | `{active, task_type, title, detail, progress, status, updated_at}` |
| `POST /api/task/cancel` | – | |
| `POST /api/report/ack` | – | mark the last report as read |

`status`: `running` · `success` · `error` · `cancelled` · `needs_confirm`
(restore of an unsigned legacy backup: ask the user, then repeat with `allow_unverified: true`).
Busy → 400.

## Backup layout & integrity

```
BACKUP_ROOT/
  .auth.json  .session_secret  .manifest_keys      (0600)
  settings.json  cloud_index_cache.json  last_run_report.json (0600)
  apps/<app>/<version>/
    manifest.json          {app_name, version_id, timestamp_str, image, archive_file, encrypted,
                            sha256, spec_sha256, size_mb, mounts_map[{arcname, source, destination}],
                            synced_cloud, sig}
    container_spec.json    docker inspect of the container (0600)
    appdata.tar.gz[.enc]   one top-level dir per mount: mount_0, mount_1, ...
```

- `sig` = hex HMAC-SHA256 over the canonical JSON of
  `{app_name, version_id, archive_file, encrypted, sha256, spec_sha256, mounts_map}` (`json.dumps(sort_keys=True, separators=(",", ":"))`) with the first key in
  `.manifest_keys` (exported inside the recovery key so another machine can verify Cloud backups).
- Restore refuses: a bad signature, a spec whose sha256 differs, names outside
  `^[A-Za-z0-9_.-]{1,128}$`, `archive_file` other than `appdata.tar.gz[.enc]`, `arcname` other than
  `mount_N`, and any mount `source` outside `RESTORE_ROOTS` (default `/DATA,/var/lib/docker/volumes`)
  or inside `BACKUP_ROOT`.

## Home OS embedding

The UI detects Home OS (`window.__homeosShim`, the parent's `--glass-blur`, or `?embed=homeos`),
copies its theme / accent / language / glass level, sets `html.in-homeos`, posts
`{type:"homeos:ready", source:"backup-manager"}` to the parent and `{type:"homeos:close"}` from its back button.
