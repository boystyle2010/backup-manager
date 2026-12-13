"""Authentication, sessions and login rate limiting.

Kept framework-light (plain functions + dicts) so the same rules can be ported to Go 1:1.

Credential sources, in order:
  1. AUTH_DISABLED=true            -> no login (only behind another auth layer; logged loudly)
  2. ADMIN_PASS (+ ADMIN_USER) env -> fixed account from Compose
  3. <BACKUP_ROOT>/.auth.json      -> account created on first run (scrypt hash)
  4. none of the above             -> "setup" mode: the login page asks to create the admin account
"""
import os
import hmac
import json
import time
import base64
import hashlib
import secrets
import ipaddress
import threading
from pathlib import Path

SESSION_COOKIE = "cbm_sess"
_TRUE = ("1", "true", "yes", "on")


class AuthStore:
    def __init__(self, data_dir: Path):
        self.data_dir = data_dir
        self.auth_file = data_dir / ".auth.json"
        self.env_user = os.getenv("ADMIN_USER", "admin").strip() or "admin"
        self.env_pass = os.getenv("ADMIN_PASS", "")
        self.disabled = os.getenv("AUTH_DISABLED", "").strip().lower() in _TRUE
        self._lock = threading.Lock()
        self._secret = self._load_secret()
        self._fails: dict[str, list[float]] = {}
        self._global_fails: list[float] = []
        self._trusted = _parse_networks(os.getenv("TRUSTED_PROXIES", ""))
        if self.disabled:
            print("[SECURITY WARNING] AUTH_DISABLED=true: the web UI and API are open to anyone who can reach this port.")

    # ---------- secrets ----------
    def _load_secret(self) -> str:
        f = self.data_dir / ".session_secret"
        if not f.exists():
            _write_private(f, secrets.token_hex(32))
        return f.read_text().strip()

    # ---------- mode / account ----------
    def mode(self) -> str:
        if self.disabled:
            return "disabled"
        if self.env_pass:
            return "env"
        if self._stored():
            return "stored"
        return "setup"

    def _stored(self) -> dict | None:
        try:
            data = json.loads(self.auth_file.read_text())
            if data.get("user") and data.get("hash") and data.get("salt"):
                return data
        except Exception:
            pass
        return None

    def username(self) -> str:
        if self.mode() == "stored":
            return self._stored()["user"]
        return self.env_user

    def _fingerprint(self) -> str:
        """Changes whenever the credentials change -> every old session is invalidated."""
        m = self.mode()
        if m == "env":
            return hashlib.sha256(f"env:{self.env_user}:{self.env_pass}".encode()).hexdigest()
        if m == "stored":
            s = self._stored()
            return hashlib.sha256(f"stored:{s['user']}:{s['hash']}:{s.get('ver', 0)}".encode()).hexdigest()
        return "none"

    def check_password(self, username: str, password: str) -> bool:
        m = self.mode()
        user_ok_target = self.username()
        if m == "env":
            u_ok = hmac.compare_digest(username.strip().lower().encode(), user_ok_target.lower().encode())
            p_ok = hmac.compare_digest(password.encode(), self.env_pass.encode())
            return u_ok and p_ok
        if m == "stored":
            s = self._stored()
            u_ok = hmac.compare_digest(username.strip().lower().encode(), s["user"].lower().encode())
            p_ok = hmac.compare_digest(_hash_pw(password, s["salt"]), s["hash"])
            return u_ok and p_ok
        return False

    def create_first_account(self, username: str, password: str) -> bool:
        """Only succeeds while no account exists (checked under a lock)."""
        with self._lock:
            if self.mode() != "setup":
                return False
            self._save_account(username, password, ver=1)
            return True

    def change_password(self, new_password: str):
        with self._lock:
            s = self._stored()
            if not s:
                raise ValueError("Password is managed by ADMIN_PASS in docker-compose")
            self._save_account(s["user"], new_password, ver=int(s.get("ver", 1)) + 1)

    def _save_account(self, username: str, password: str, ver: int):
        salt = secrets.token_hex(16)
        _write_private(self.auth_file, json.dumps({
            "user": username.strip(),
            "salt": salt,
            "hash": _hash_pw(password, salt),
            "ver": ver,
            "created": int(time.time()),
        }))

    # ---------- sessions ----------
    def _key(self) -> bytes:
        return hashlib.sha256(f"{self._secret}:{self._fingerprint()}".encode()).digest()

    def create_session(self, ttl: int) -> str:
        exp = int(time.time()) + ttl
        payload = base64.urlsafe_b64encode(f"{self.username()}|{exp}".encode()).decode("ascii")
        sig = hmac.new(self._key(), payload.encode("ascii"), hashlib.sha256).hexdigest()
        return f"{payload}.{sig}"

    def verify_session(self, token: str) -> bool:
        if self.mode() in ("disabled",):
            return True
        if self.mode() == "setup" or not token or "." not in token or len(token) > 512:
            return False
        try:
            payload, sig = token.rsplit(".", 1)
            expected = hmac.new(self._key(), payload.encode("ascii"), hashlib.sha256).hexdigest()
            if not hmac.compare_digest(sig, expected):
                return False
            user, exp = base64.urlsafe_b64decode(payload.encode("ascii")).decode().rsplit("|", 1)
            return hmac.compare_digest(user.encode(), self.username().encode()) and int(exp) > time.time()
        except Exception:
            return False

    # ---------- rate limit ----------
    def client_ip(self, peer: str, headers) -> str:
        """X-Forwarded-For / CF-Connecting-IP are only trusted when the direct peer is in TRUSTED_PROXIES."""
        if peer and _ip_in(peer, self._trusted):
            fwd = headers.get("cf-connecting-ip") or headers.get("x-real-ip") or headers.get("x-forwarded-for", "").split(",")[0]
            fwd = (fwd or "").strip()
            if fwd:
                return fwd
        return peer or "unknown"

    def is_locked(self, ip: str) -> bool:
        now = time.time()
        with self._lock:
            self._global_fails = [t for t in self._global_fails if now - t < 300]
            recent = [t for t in self._fails.get(ip, []) if now - t < 300]
            if recent:
                self._fails[ip] = recent
            else:
                self._fails.pop(ip, None)
            if len(self._fails) > 5000:  # bounded memory
                self._fails.clear()
            return len(recent) >= 10 or len(self._global_fails) >= 100

    def record_fail(self, ip: str):
        now = time.time()
        with self._lock:
            self._fails.setdefault(ip, []).append(now)
            self._global_fails.append(now)

    def clear_fails(self, ip: str):
        with self._lock:
            self._fails.pop(ip, None)


def _hash_pw(password: str, salt: str) -> str:
    return hashlib.scrypt(password.encode(), salt=bytes.fromhex(salt), n=2 ** 14, r=8, p=1, dklen=32).hex()


def _write_private(path: Path, text: str):
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(text)
    os.replace(tmp, path)
    try:
        os.chmod(path, 0o600)
    except OSError:
        pass


def _parse_networks(raw: str):
    nets = []
    for part in raw.replace(";", ",").split(","):
        part = part.strip()
        if not part:
            continue
        try:
            nets.append(ipaddress.ip_network(part, strict=False))
        except ValueError:
            print(f"[auth] ignoring invalid TRUSTED_PROXIES entry: {part}")
    return nets


def _ip_in(ip: str, nets) -> bool:
    try:
        addr = ipaddress.ip_address(ip)
    except ValueError:
        return False
    return any(addr in n for n in nets)


def validate_new_credentials(username: str, password: str) -> str | None:
    """Returns an error code (for i18n on the client) or None."""
    if not username or len(username) > 64 or not all(c.isalnum() or c in "._-@" for c in username):
        return "bad_username"
    if len(password) < 8 or len(password) > 256:
        return "weak_password"
    return None
