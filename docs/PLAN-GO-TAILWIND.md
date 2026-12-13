# Plan: Go backend + Tailwind 4

Notes for moving Backup Manager Pro from Python/FastAPI to Go, and for finishing the Tailwind 4 move in the UI.
Nothing here is started yet. The UI (`web/`) and the API contract (`docs/API.md`) stay the same, so users
see no change except a smaller, faster image.

## Ground rules

- **The API contract is the spec.** `docs/API.md` is what the Go server must serve: same paths, JSON shapes,
  status codes, cookie (`cbm_sess`), CSRF header (`X-CBM-CSRF: 1`), Bearer tokens, Home OS tickets.
  Any change goes into `docs/API.md` first.
- **On-disk data stays compatible.** The Go server reads and writes the same files in `BACKUP_ROOT`
  (`settings.json`, `.auth.json`, `.sessions.json`, `.totp.json`, `.api_tokens.json`, `.homeos_link.json`,
  `history.json`, `apps_config.json`, signing keys, `manifest.json`, archives, `CBMKEY2` recovery keys).
  Updating from the Python image must keep the account, 2FA, tokens and every backup.
  Password hashes are scrypt — use `golang.org/x/crypto/scrypt` with the same parameters.
- **Split long files as we go.** No Go file over ~400 lines; one package per area. `app/main.py` is
  already ~2500 lines and must not be ported as one file (see the layout below).
- **Work on a branch, step by step.** Python stays on `main` until the Go server passes the parity tests.
- **Same ecosystem conventions:** vector icons only, mobile first (iPhone Safari), sample values in compose.

## Go layout (splitting the Python files)

```text
cmd/backup-manager/main.go        # flags/env, wiring, http.Server, graceful shutdown (short)
internal/
  config/      env.go              # BACKUP_ROOT, RESTORE_ROOTS, TRUSTED_PROXIES, EMBED_ORIGINS, …
               settings.go         # settings.json load/save/validate, *_set flags, secrets never returned
  store/       atomic.go           # atomic JSON write, file locks (replaces atomic_write_json)
  auth/        users.go            # setup, login, scrypt, password change     (from auth.py)
               sessions.go         # cbm_sess, registry, devices, sign-out
               totp.go             # RFC 6238 + recovery codes
               tokens.go           # API tokens + TOKEN_ROUTES scopes
               homeos.go           # link code + v1 ticket verify, nonce cache
               ratelimit.go        # login rate limit, trusted proxies
  httpapi/     router.go           # routes, middleware (auth, CSRF, headers, prefix/cookie path)
               auth_handlers.go    # /api/login, /api/logout, /api/auth/*
               apps_handlers.go    # /api/apps, per-app settings
               backup_handlers.go  # /api/backup, /api/backup-batch, /api/task*
               restore_handlers.go # /api/restore
               cloud_handlers.go   # /api/cloud/*, /api/rclone/*
               verify_handlers.go  # /api/verify/*
               settings_handlers.go# /api/settings, /api/recovery-key
               misc_handlers.go    # overview, report, history, notify test, update, health
  engine/      backup.go           # one app: spec, hooks, stop/start, archive, manifest
               archive.go          # tar + gzip/zstd + AES-256-CBC (openssl-compatible format)
               restore.go          # extract, path checks, recreate container/network
               spec.go             # container_spec.json from the Docker API
               tasks.go            # task progress / single-run lock
  docker/      client.go           # Docker SDK wrapper, self-container guard
  rclone/      rclone.go           # exec rclone: copy, lsf, about, bwlimit, mirror
  retention/   retention.go        # count + GFS                              (from retention.py)
  verify/      verify.go           # SHA-256, signature, test extract, cloud compare
  safety/      validate.go         # names, cron, paths                       (from safety.py)
               signing.go          # manifest signing keys
               recoverykey.go      # CBMKEY2 (scrypt + AES-256-GCM), CBMKEY import
  schedule/    schedule.go         # cron jobs; keep the Sun=0 fix (see cron_trigger in safety.py)
  notify/      notify.go           # Telegram, ntfy (RFC 2047 title), Discord, webhook
  history/     history.go          # history.json
  update/      update.go           # GitHub Releases check
web/                               # unchanged, embedded with embed.FS
```

Rules of thumb: handlers only parse input and call a package; the engine never touches HTTP; every
package has its own `_test.go`.

## Steps

1. **Parity tests first.** Turn the current Python checks (backup/restore e2e with fake Docker, API test,
   Home OS SSO test) into a black-box HTTP test suite that runs against either server.
2. **Skeleton:** router, middleware, static files via `embed.FS`, `/api/health`, auth + sessions + CSRF.
3. **Read-only pages:** overview, apps, history, settings GET, report.
4. **Engine:** backup → restore → verify → retention, byte-compatible archives and manifests
   (a Python backup must restore with Go and the other way round).
5. **Cloud:** rclone wrapper, mirror, bwlimit, cloud index cache.
6. **Scheduler, notifications, update check, recovery key, Home OS ticket** (reuse the Go ticket code
   from Home OS `appmanager.SignTicket` for tests).
7. **Image:** multi-stage Dockerfile (Node for the UI, Go build, slim runtime with rclone, zstd, openssl
   only if still needed). Keep `ARG APP_VERSION` and the CI release flow unchanged.
8. Run both images side by side on a test server, then switch `main`.

## Tailwind 4

Tailwind v4 (`@tailwindcss/cli`) already builds `web/static/css/app.css` from `tailwind.input.css`.
What is left:

- Move the design tokens in `glass.css` (colours, radius, blur, accent, shadows) into `@theme` so they are
  Tailwind utilities (`bg-glass`, `rounded-card`, …) and the same names as Home OS / AppManager / OmniDrive.
- Replace hand-written classes with utilities where it makes the HTML shorter; keep `@layer components`
  only for the glass surfaces, sheets and the pill buttons.
- Use `@custom-variant` for the theme (`dark`, accent) instead of attribute selectors.
- Remove unused CSS after the move (v4 scans the HTML/JS sources automatically).

## Splitting the UI files

The HTML pages are long too (`settings.html` ~950 lines, `index.html` ~600). Split before or during the Go work:

- One partial per Settings page (`web/partials/settings/notify.html`, …) and per sheet on the dashboard;
  join them at build time (a small Node script next to `scripts/vendor.mjs`), so the output is still plain
  static HTML that `embed.FS` serves.
- `settings.js` (~530 lines): one Alpine component file per page, imported by a small `settings.js`.
- `i18n.js`: move strings to `i18n/en.json` and `i18n/vi.json`, keep the key-parity check.
