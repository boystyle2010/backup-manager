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
ARCHIVE_FILES = {"appdata.tar.gz", "appdata.tar.gz.enc"}
ENC_PASSWORD_MAX = 256
RCLONE_CONF_MAX = 256 * 1024


class ValidationError(ValueError):
    pass


def is_safe_name(val) -> bool:
    return isinstance(val, str) and val not in (".", "..") and bool(SAFE_NAME_RE.match(val))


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


def _cron(v, key):
    if not isinstance(v, str) or len(v) > 100:
        raise ValidationError(f"{key}: invalid cron expression")
    try:
        CronTrigger.from_crontab(v.strip())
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
            if val and not REMOTE_RE.match(val):
                raise ValidationError("rclone_remote: use the form remote:folder")
            out[key] = val
        elif key == "encryption_password":
            # null / missing = keep the stored password (it is never sent to the browser)
            if val is None:
                continue
            if not isinstance(val, str) or len(val) > ENC_PASSWORD_MAX:
                raise ValidationError("encryption_password: too long")
            out[key] = val
    if out.get("encryption_enabled") and not out.get("encryption_password"):
        raise ValidationError("encryption_password: required when encryption is on")
    return out


def public_settings(settings: dict) -> dict:
    """Settings as sent to the browser: secrets removed."""
    pub = {k: v for k, v in settings.items() if k != "encryption_password"}
    pub["encryption_password_set"] = bool(settings.get("encryption_password"))
    return pub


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
    one of RESTORE_ROOTS and never into the backup folder itself."""
    if not isinstance(source, str) or not source.startswith("/") or "\x00" in source:
        return False
    norm = os.path.normpath(source)
    if norm != source.rstrip("/") or "/../" in source + "/":
        return False
    br = str(backup_root).rstrip("/")
    if norm == br or norm.startswith(br + "/"):
        return False
    return any(norm.startswith(root + "/") for root in restore_roots())


def check_manifest_shape(manifest: dict, app_name: str, version_id: str):
    if not isinstance(manifest, dict):
        raise ValidationError("manifest: invalid")
    if manifest.get("app_name") != app_name or manifest.get("version_id") != version_id:
        raise ValidationError("manifest: app / version do not match the folder")
    if manifest.get("archive_file") not in ARCHIVE_FILES:
        raise ValidationError("manifest: unexpected archive file name")
    for m in manifest.get("mounts_map", []) or []:
        if not isinstance(m, dict) or not ARCNAME_RE.match(str(m.get("arcname", ""))):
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
