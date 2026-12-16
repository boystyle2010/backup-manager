"""Input validation, manifest signing and recovery-key encryption.

Pure functions with no FastAPI dependency so they are easy to unit test and to port to Go.
"""
import os
import re
import hmac
import json
import base64
import hashlib
import secrets
from pathlib import Path

from apscheduler.triggers.cron import CronTrigger

SAFE_NAME_RE = re.compile(r"^[A-Za-z0-9_.-]{1,128}$")
ARCNAME_RE = re.compile(r"^mount_\d{1,4}$")
# rclone remote "name:path" — name per rclone rules, path without control chars; never starts with "-" (flag injection)
REMOTE_RE = re.compile(r"^[A-Za-z0-9_][A-Za-z0-9_. -]{0,63}:[^\x00-\x1f\x7f]{0,400}$")
ARCHIVE_FILES = {"appdata.tar.gz", "appdata.tar.gz.enc", "appdata.tar.zst", "appdata.tar.zst.enc"}
ENC_PASSWORD_MAX = 256
RCLONE_CONF_MAX = 256 * 1024


class ValidationError(ValueError):
    pass


def is_safe_name(val) -> bool:
    return isinstance(val, str) and val not in (".", "..") and bool(SAFE_NAME_RE.fullmatch(val))


# ---------------- settings ----------------
def _bool(v, key):
    if isinstance(v, bool):
        return v
    raise ValidationError(f"{key}: expected true/false")


def _num(v, key, lo, hi, integer=False):
    if isinstance(v, bool) or not isinstance(v, (int, float)):
        raise ValidationError(f"{key}: expected a number")
    if not (lo <= v <= hi):
        raise ValidationError(f"{key}: must be between {lo} and {hi}")
    return int(v) if integer else float(v)


_DOW_NAMES = ["sun", "mon", "tue", "wed", "thu", "fri", "sat", "sun"]


def cron_trigger(expr: str, **kw) -> CronTrigger:
    """CronTrigger from a standard 5-field crontab.

    APScheduler 3 numbers weekdays 0 = Monday, while crontab uses 0 (or 7) = Sunday, so
    "0 3 * * 0" would fire on Mondays. Numeric weekdays are rewritten to names (sun, mon, ...)
    which both agree on. Step values ("*/2") are left as they are.
    """
    parts = expr.strip().split()
    if len(parts) == 5:
        parts[4] = re.sub(r"(?<![/\d])([0-7])(?!\d)", lambda m: _DOW_NAMES[int(m.group(1))], parts[4])
    return CronTrigger.from_crontab(" ".join(parts), **kw)


def _cron(v, key):
    if not isinstance(v, str) or len(v) > 100:
        raise ValidationError(f"{key}: invalid cron expression")
    try:
        cron_trigger(v)
    except Exception:
        raise ValidationError(f"{key}: invalid cron expression")
    return v.strip()


def sanitize_settings(body: dict, current: dict) -> dict:
    """Returns a new settings dict = current + validated user-editable keys. Unknown keys are ignored;
    server-managed keys (last_cloud_sync, last_cloud_error) can never be set by the client."""
    if not isinstance(body, dict):
        raise ValidationError("settings: expected an object")
    out = dict(current)
    for key, val in body.items():
        if key in ("schedule_enabled", "ha_schedule_enabled", "ha_auto_clean", "encryption_enabled"):
            out[key] = _bool(val, key)
        elif key in ("schedule", "ha_schedule"):
            out[key] = _cron(val, key)
        elif key == "backup_mode":
            if val not in ("local", "local_cloud", "cloud"):
                raise ValidationError("backup_mode: invalid value")
            out[key] = val
        elif key == "retention_count":
            out[key] = _num(val, key, 1, 100, integer=True)
        elif key == "max_app_size_gb":
            out[key] = _num(val, key, 0.1, 10000)
        elif key == "min_free_ssd_gb":
            out[key] = _num(val, key, 0, 10000)
        elif key == "excluded_auto_apps":
            if not isinstance(val, list) or len(val) > 1000 or not all(is_safe_name(x) for x in val):
                raise ValidationError("excluded_auto_apps: invalid list")
            out[key] = sorted(set(val))
        elif key == "rclone_remote":
            if not isinstance(val, str):
                raise ValidationError("rclone_remote: expected text")
            val = val.strip().rstrip("/")
            if val and not REMOTE_RE.fullmatch(val):
                raise ValidationError("rclone_remote: use the form remote:folder")
            out[key] = val
        elif key == "encryption_password":
            # null / missing = keep the stored password (it is never sent to the browser)
            if val is None:
                continue
            if not isinstance(val, str) or len(val) > ENC_PASSWORD_MAX:
                raise ValidationError("encryption_password: too long")
            out[key] = val
        # ---- retention ----
        elif key == "retention_mode":
            if val not in ("count", "gfs"):
                raise ValidationError("retention_mode: invalid value")
            out[key] = val
        elif key in ("gfs_daily", "gfs_weekly", "gfs_monthly"):
            out[key] = _num(val, key, 0, 120, integer=True)
        elif key == "cloud_retention_count":
            out[key] = _num(val, key, 0, 500, integer=True)   # 0 = same rule as the SSD
        # ---- compression / cloud transfer ----
        elif key == "compression":
            if val not in ("gzip", "zstd"):
                raise ValidationError("compression: invalid value")
            out[key] = val
        elif key == "rclone_bwlimit":
            if not isinstance(val, str) or not BWLIMIT_RE.match(val.strip()):
                raise ValidationError("rclone_bwlimit: use e.g. 10M, off, or 08:00,2M 23:00,off")
            out[key] = val.strip()
        elif key == "rclone_remote_2":
            if not isinstance(val, str):
                raise ValidationError("rclone_remote_2: expected text")
            val = val.strip().rstrip("/")
            if val and not REMOTE_RE.fullmatch(val):
                raise ValidationError("rclone_remote_2: use the form remote:folder")
            out[key] = val
        # ---- verification ----
        elif key in ("verify_enabled", "verify_cloud", "verify_extract"):
            out[key] = _bool(val, key)
        elif key == "verify_schedule":
            out[key] = _cron(val, key)
        # ---- notifications ----
        elif key == "notify_on":
            if val not in ("off", "errors", "always"):
                raise ValidationError("notify_on: invalid value")
            out[key] = val
        elif key == "notify_lang":
            if val not in ("vi", "en"):
                raise ValidationError("notify_lang: invalid value")
            out[key] = val
        elif key == "notify_telegram_chat":
            if not isinstance(val, str) or (val.strip() and not re.fullmatch(r"-?\d{1,20}|@[A-Za-z0-9_]{4,64}", val.strip())):
                raise ValidationError("notify_telegram_chat: numeric chat id or @channel")
            out[key] = val.strip()
        elif key == "notify_ntfy_url":
            out[key] = _url(val, key)
        elif key in NOTIFY_SECRETS:
            # secrets: null = keep, "" = remove; never sent back to the browser
            if val is None:
                continue
            if not isinstance(val, str) or len(val) > 512 or "\x00" in val or "\n" in val:
                raise ValidationError(f"{key}: invalid value")
            val = val.strip()
            if val and key == "notify_telegram_token" and not re.fullmatch(r"\d{3,15}:[A-Za-z0-9_-]{20,80}", val):
                raise ValidationError("notify_telegram_token: looks wrong (123456:ABC...)")
            if val and key in ("notify_discord_webhook", "notify_webhook_url"):
                _url(val, key)
            out[key] = val
    if out.get("encryption_enabled") and not out.get("encryption_password"):
        raise ValidationError("encryption_password: required when encryption is on")
    return out


SECRET_KEYS = ("encryption_password",)
NOTIFY_SECRETS = ("notify_telegram_token", "notify_ntfy_token", "notify_discord_webhook", "notify_webhook_url")
BWLIMIT_RE = re.compile(r"^(|off|\d+(\.\d+)?[BKMGTP]?(:\d+(\.\d+)?[BKMGTP]?)?|(\d{2}:\d{2},(off|\d+(\.\d+)?[BKMGTP]?)\s*){1,8})$", re.I)


def _url(val, key) -> str:
    if not isinstance(val, str) or len(val) > 512:
        raise ValidationError(f"{key}: invalid URL")
    val = val.strip()
    if val and not re.fullmatch(r"https?://[^\s\x00]{3,500}", val):
        raise ValidationError(f"{key}: must start with http:// or https://")
    return val


def public_settings(settings: dict) -> dict:
    """Settings as sent to the browser: secrets removed (only "<key>_set" flags)."""
    hidden = SECRET_KEYS + NOTIFY_SECRETS
    pub = {k: v for k, v in settings.items() if k not in hidden}
    for k in hidden:
        pub[k + "_set"] = bool(settings.get(k))
    return pub


# ---------------- per-app settings ----------------
APP_CMD_MAX = 1000


def sanitize_app_settings(body: dict) -> dict:
    """Settings of one app (apps_config.json). Commands run INSIDE that app's own container (docker exec)."""
    if not isinstance(body, dict):
        raise ValidationError("app settings: expected an object")
    out = {}
    out["stop_during_backup"] = _bool(body.get("stop_during_backup", False), "stop_during_backup")
    out["auto"] = _bool(body.get("auto", True), "auto")
    ex = body.get("excludes", [])
    if not isinstance(ex, list) or len(ex) > 50:
        raise ValidationError("excludes: at most 50 patterns")
    clean = []
    for pat in ex:
        if not isinstance(pat, str):
            raise ValidationError("excludes: text only")
        pat = pat.strip().strip("/")
        if not pat:
            continue
        if len(pat) > 200 or "\x00" in pat or pat.startswith("..") or "/../" in "/" + pat + "/":
            raise ValidationError(f"excludes: invalid pattern {pat[:40]}")
        clean.append(pat)
    out["excludes"] = clean
    for k in ("pre_cmd", "post_cmd"):
        v = body.get(k, "")
        if not isinstance(v, str) or len(v) > APP_CMD_MAX or "\x00" in v:
            raise ValidationError(f"{k}: at most {APP_CMD_MAX} characters")
        out[k] = v.strip()
    rc = body.get("retention_count", 0)
    out["retention_count"] = _num(rc, "retention_count", 0, 100, integer=True)  # 0 = global rule
    return out


def valid_rclone_conf(text) -> str:
    if not isinstance(text, str) or len(text) > RCLONE_CONF_MAX or "\x00" in text:
        raise ValidationError("rclone.conf: invalid or too large")
    return text.strip() + "\n"


# ---------------- restore paths ----------------
def restore_roots() -> list[str]:
    raw = os.getenv("RESTORE_ROOTS", "/DATA,/var/lib/docker/volumes")
    return [r.rstrip("/") for r in (p.strip() for p in raw.split(",")) if r.startswith("/") and len(r) > 1]


def safe_restore_target(source: str, backup_root: Path) -> bool:
    """A manifest (possibly downloaded from the cloud) may only restore into a normalised absolute path under
    one of RESTORE_ROOTS and never into the backup folder itself.

    The folders ABOVE the target are resolved with realpath(): a symlink planted in a parent folder cannot
    redirect the write outside RESTORE_ROOTS (or into BACKUP_ROOT). Symlinks that stay inside the allowed
    folders (e.g. /DATA/AppData -> /DATA/disk2/AppData) keep working. The target itself is never followed:
    restore removes a symlink there and writes a real folder / file."""
    if not isinstance(source, str) or not source.startswith("/") or "\x00" in source:
        return False
    norm = os.path.normpath(source)
    if norm != source.rstrip("/") or "/../" in source + "/" or norm == "/":
        return False
    roots = restore_roots()
    br = str(backup_root).rstrip("/")
    real = os.path.join(os.path.realpath(os.path.dirname(norm)), os.path.basename(norm))
    for path, root_list, b in ((norm, roots, br),
                               (real, [os.path.realpath(r) for r in roots], os.path.realpath(br))):
        if path == b or path.startswith(b + "/"):
            return False
        if not any(path.startswith(root + "/") for root in root_list):
            return False
    return True


def check_manifest_shape(manifest: dict, app_name: str, version_id: str):
    if not isinstance(manifest, dict):
        raise ValidationError("manifest: invalid")
    if manifest.get("app_name") != app_name or manifest.get("version_id") != version_id:
        raise ValidationError("manifest: app / version do not match the folder")
    if manifest.get("archive_file") not in ARCHIVE_FILES:
        raise ValidationError("manifest: unexpected archive file name")
    for m in manifest.get("mounts_map", []) or []:
        if not isinstance(m, dict) or not ARCNAME_RE.fullmatch(str(m.get("arcname", ""))):
            raise ValidationError("manifest: invalid mount entry")


# ---------------- manifest signing ----------------
class ManifestSigner:
    """HMAC-SHA256 over the security-relevant manifest fields + the container spec hash.
    Keys live in <BACKUP_ROOT>/.manifest_keys (first = signing key); extra keys come from imported recovery keys."""

    def __init__(self, key_file: Path):
        self.key_file = key_file
        if not self._read():
            self._write([secrets.token_hex(32)])

    def _read(self) -> list[str]:
        try:
            keys = json.loads(self.key_file.read_text())
            return [k for k in keys if isinstance(k, str) and re.fullmatch(r"[0-9a-f]{64}", k)]
        except Exception:
            return []

    def _write(self, keys: list[str]):
        from auth import _write_private
        _write_private(self.key_file, json.dumps(keys))

    def keys(self) -> list[str]:
        return self._read()

    def add_keys(self, keys):
        cur = self._read()
        for k in keys or []:
            if isinstance(k, str) and re.fullmatch(r"[0-9a-f]{64}", k) and k not in cur:
                cur.append(k)
        self._write(cur)

    @staticmethod
    def _payload(manifest: dict) -> bytes:
        fields = {k: manifest.get(k) for k in ("app_name", "version_id", "archive_file", "encrypted", "sha256", "spec_sha256", "mounts_map")}
        return json.dumps(fields, sort_keys=True, separators=(",", ":")).encode()

    def sign(self, manifest: dict) -> str:
        return hmac.new(bytes.fromhex(self._read()[0]), self._payload(manifest), hashlib.sha256).hexdigest()

    def verify(self, manifest: dict) -> bool:
        sig = manifest.get("sig")
        if not isinstance(sig, str):
            return False
        payload = self._payload(manifest)
        return any(hmac.compare_digest(hmac.new(bytes.fromhex(k), payload, hashlib.sha256).hexdigest(), sig) for k in self._read())


def file_sha256(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


# ---------------- recovery key ----------------
KEY_V2 = "CBMKEY2:"


def _kdf(passphrase: str, salt: bytes) -> bytes:
    return hashlib.scrypt(passphrase.encode(), salt=salt, n=2 ** 15, r=8, p=1, maxmem=64 * 1024 * 1024, dklen=32)


def encrypt_recovery_key(payload: dict, passphrase: str) -> str:
    from cryptography.hazmat.primitives.ciphers.aead import AESGCM
    salt, nonce = secrets.token_bytes(16), secrets.token_bytes(12)
    ct = AESGCM(_kdf(passphrase, salt)).encrypt(nonce, json.dumps(payload).encode(), KEY_V2.encode())
    return KEY_V2 + base64.urlsafe_b64encode(salt + nonce + ct).decode().rstrip("=")


def decrypt_recovery_key(raw: str, passphrase: str) -> dict:
    """Accepts the encrypted v2 format and the old plain base64 "CBMKEY:" format."""
    raw = (raw or "").strip()
    if len(raw) > 2 * 1024 * 1024:
        raise ValidationError("recovery key too large")
    if raw.startswith(KEY_V2):
        from cryptography.hazmat.primitives.ciphers.aead import AESGCM
        from cryptography.exceptions import InvalidTag
        b = raw[len(KEY_V2):]
        blob = base64.urlsafe_b64decode(b + "=" * (-len(b) % 4))
        if len(blob) < 16 + 12 + 16:
            raise ValidationError("recovery key damaged")
        try:
            pt = AESGCM(_kdf(passphrase or "", blob[:16])).decrypt(blob[16:28], blob[28:], KEY_V2.encode())
        except InvalidTag:
            raise ValidationError("wrong passphrase")
        data = json.loads(pt)
    else:
        if raw.startswith("CBMKEY:"):
            raw = raw[len("CBMKEY:"):]
        data = json.loads(base64.b64decode(raw.encode()).decode())
    if not isinstance(data, dict):
        raise ValidationError("recovery key invalid")
    return data
