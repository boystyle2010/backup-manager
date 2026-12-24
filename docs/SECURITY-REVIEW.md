# Code & security review — December 2026

First full read of the Python server (`app/`) and the UI (`web/`), done while starting the Go port
(`docs/PLAN-GO-TAILWIND.md`). Each finding says whether it was fixed, and the Go server must keep the fix.

## Fixed

| # | Kind | Problem | Fix |
|---|---|---|---|
| 1 | Bug | **Restore failed for any backup that holds an absolute symlink** (e.g. `config/tz -> /usr/share/zoneinfo/...`): `tarfile` filter `"data"` raises `AbsoluteLinkError`. | `restore_tar_filter`: the `"data"` rules, but a symlink may point anywhere. Writing *through* a link is still refused (every member path is resolved with `realpath`); tested with absolute, relative and `..` cases. |
| 2 | Bug | `run_cancellable_cmd` read stdout/stderr only after the process ended. Past ~64 KB of output (rclone logging many errors) the child blocked on the full pipe and the task **hung until its timeout (up to 1 h)**. | Output goes to temp files; the last 1 MB is returned. |
| 3 | Security | Encryption on + `openssl` failed → the backup **silently continued unencrypted** and was uploaded to the Cloud. | The backup now fails instead. |
| 4 | Security | A failed restore of an encrypted backup could leave `decrypted_temp.tar.*` (plaintext) in `BACKUP_ROOT`; the next "Push all to Cloud" uploaded it. | Always deleted in `finally`; temp names (`decrypted_temp.*`, `extract_tmp/**`, `.verify_dec*`, `*.tmp`, …) are excluded from every upload. |
| 5 | Bug | A failed restore left the app's container **stopped**. | Restarted in `finally` when the restore had stopped it. |
| 6 | Bug | "Is a task running?" and "start the task" were two steps: two quick clicks, or a schedule firing during a manual task, could run **two tasks at once** (shared progress / cancel). | `claim_task()` checks and claims under a lock (API + scheduler). |

| 7 | Bug | Restore dropped file **owner and mode** (Python `tarfile` filter `"data"` clears them): databases running as another user (postgres 999, mysql) could not open their files after a restore. | Owner, group and mode are kept (`numeric_owner`), also when the data is copied across filesystems. FIFOs and device files in an archive are skipped. |
| 8 | Bug | Name checks used `re.match` with `$`, so `"app\n"` passed. | `fullmatch` for app / version / remote names. |
| 9 | Security | Encrypted restore wrote the **decrypted archive to disk** before extracting. | Go server: decrypt → decompress → extract as one stream (no plaintext temp file); a wrong password or a changed file stops before anything is written (AES-GCM). |
| 10 | Bug | The UI could see a task as "done" before its history entry existed (race). | Go server: the final task state is published only after history and notifications are written; a newer task's progress can never be overwritten by an older one. |

## Reviewed, no change needed

- **Sign-in:** scrypt (n=2^14), cookie HMAC keyed by a server secret *and* the credentials (password change ends every session),
  server-side session list, constant-time compares, 0.5 s delay and rate limit on failures.
- **CSRF:** custom header `X-CBM-CSRF: 1` on every unsafe `/api/` call + `Sec-Fetch-Site: cross-site` refused; no CORS.
- **2FA:** RFC 6238, each step usable once, recovery codes stored as salted HMAC-SHA256 (old codes: plain sha256, still accepted) and used up.
- **Home OS tickets:** HMAC, ≤ 120 s, nonce replay cache, `next` limited to paths inside the app (no open redirect).
- **API tokens:** sha256 at rest, scope checked per route, cannot reach account or settings routes.
- **Input:** names `^[A-Za-z0-9_.-]{1,128}$`, rclone remotes cannot start with `-`, `--bwlimit` passed as one argument,
  manifests from the Cloud are signature-checked, restore targets limited to `RESTORE_ROOTS`.
- **UI:** no server data goes through `innerHTML` (the three uses build fixed markup; the icon id is whitelisted).

All of the above is covered by the parity suite (`tests/parity`), which ran against both servers until the Python one was removed.

## Open points (not changed; need a decision)

1. ~~Global lockout~~ — **done:** 3 failures lock an IP for 5 min, repeated failures block an unknown IP (History,
   notification, Unblock / Trust in Settings → Security). The overall brake only applies to unknown IPs.
2. **Unsigned (legacy) backups:** after "restore anyway", `container_spec.json` is trusted as is and can recreate a container
   with any binds or `privileged`. The UI asks first; the message could say this more plainly.
3. **Recovery key import** adds its manifest signing keys and per-app `pre_cmd`/`post_cmd`. Only import keys you made.
4. ~~Restore paths~~ — **done:** folders above each mount are resolved with `realpath` before the `RESTORE_ROOTS` /
   `BACKUP_ROOT` check (links inside the allowed folders still work), every refused mount is listed with a hint, and
   restore stops if old data could not be removed (a leftover symlink could redirect the copy).
5. ~~Archive encryption~~ — **done:** new backups use AES-256-GCM (`CBMENC1`, see `docs/API.md`), so a wrong
   password and a changed or cut file are told apart and caught before anything is extracted. Older
   `openssl enc -aes-256-cbc -pbkdf2` archives are still read. Both servers wrote and read the same format (tested before the switch).
6. **The admin account is root on the host** (docker.sock, `pre_cmd` in any container, rclone backends such as sftp
   that run an `ssh` command). That is by design; turning on 2FA is the main protection.

## For the Go port

Status: the Go server keeps all of the fixes below and the parity suite checks them.

- Archive extraction must keep fix 1 (links allowed, nothing written through a link, `..` and absolute names refused).
- Run external commands with output to files or a reader goroutine (fix 2), fail closed on encryption (fix 3),
  and clean up plaintext + restart the app on every restore path (fixes 4, 5). One task at a time with an atomic claim (fix 6).

## Pre-release review of the Go server

Found by reading every package against the rules in `docs/PLAN-GO-TAILWIND.md` and by new tests (every package
now has a `_test.go`; the parity suite also runs with `PARITY_RACE=1`, which builds the server with `-race`):

- **Stop during a backup** (`docker stop`, host reboot) left the app stopped: archiving only checked for cancel
  between files, so a large file kept the process busy past Docker's grace period. Copies now check cancel on every
  read, shutdown cancels the running task and waits up to 25 s for its cleanup (the app is started again, partial
  files removed), and `docker-compose.yml` sets `stop_grace_period: 30s`. Test: `TestShutdownDuringBackup`.
- **Saving settings** could overwrite a change written at the same moment by a background task (e.g. a new version
  number). Load, validate and write now happen under one lock (`settings.Store.Change`).
- **Notification errors** could include the webhook URL (Discord/Slack URLs are the secret) in the log and in
  History. Errors now never contain the URL, and every secret value is replaced by `***`.
- **Child processes** (rclone, and the `ssh` it may start) no longer receive `ADMIN_USER` / `ADMIN_PASS`.
- **Update check**: while GitHub was unreachable every page load waited for the 8 s timeout; failures are now
  retried at most once a minute.
- **Go 1.27.5** (1.24 is out of support); `govulncheck` runs in CI.
- `tar.TypeRegA` (deprecated) dropped; Go's tar reader already reports such entries as `TypeReg`.
