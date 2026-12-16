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
        self.guard_file = data_dir / ".access_guard.json"
        self._guard = None
        # on_event(kind, ip, info) is set by the server to write the activity history / send a notification
        self.on_event = None
        self._trusted = _parse_networks(os.getenv("TRUSTED_PROXIES", ""))
        self.sessions_file = data_dir / ".sessions.json"
        self.totp_file = data_dir / ".totp.json"
        self.tokens_file = data_dir / ".api_tokens.json"
        self.homeos_file = data_dir / ".homeos_link.json"
        self._ticket_nonces: dict[str, int] = {}
        self._sessions = None
        self._sessions_flushed = 0.0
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
            self._sessions = {}
            self._save_sessions()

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
    # The cookie is signed (key = server secret + credential fingerprint) AND must name a session that still
    # exists in .sessions.json, so a single device can be signed out from Settings -> Security.
    def _key(self) -> bytes:
        return hashlib.sha256(f"{self._secret}:{self._fingerprint()}".encode()).digest()

    def _load_sessions(self) -> dict:
        if self._sessions is None:
            try:
                data = json.loads(self.sessions_file.read_text())
                self._sessions = data if isinstance(data, dict) else {}
            except Exception:
                self._sessions = {}
        return self._sessions

    def _save_sessions(self):
        _write_private(self.sessions_file, json.dumps(self._sessions or {}))
        self._sessions_flushed = time.time()

    def create_session(self, ttl: int, ip: str = "", ua: str = "") -> str:
        now = int(time.time())
        exp = now + ttl
        sid = secrets.token_hex(12)
        with self._lock:
            sess = self._load_sessions()
            for k in [k for k, v in sess.items() if v.get("exp", 0) < now]:
                sess.pop(k, None)
            if len(sess) >= 50:  # bounded: drop the oldest
                for k in sorted(sess, key=lambda k: sess[k].get("last_seen", 0))[: len(sess) - 49]:
                    sess.pop(k, None)
            sess[sid] = {"created": now, "exp": exp, "last_seen": now, "ip": ip[:64], "ua": ua[:200]}
            self._save_sessions()
        payload = base64.urlsafe_b64encode(f"{self.username()}|{exp}|{sid}".encode()).decode("ascii")
        sig = hmac.new(self._key(), payload.encode("ascii"), hashlib.sha256).hexdigest()
        return f"{payload}.{sig}"

    def verify_session(self, token: str, ip: str = "") -> str:
        """Returns the session id ("" when invalid). Auth disabled -> "disabled"."""
        if self.mode() in ("disabled",):
            return "disabled"
        if self.mode() == "setup" or not token or "." not in token or len(token) > 512:
            return ""
        try:
            payload, sig = token.rsplit(".", 1)
            expected = hmac.new(self._key(), payload.encode("ascii"), hashlib.sha256).hexdigest()
            if not hmac.compare_digest(sig, expected):
                return ""
            user, exp, sid = base64.urlsafe_b64decode(payload.encode("ascii")).decode().rsplit("|", 2)
            if not hmac.compare_digest(user.encode(), self.username().encode()) or int(exp) <= time.time():
                return ""
            with self._lock:
                sess = self._load_sessions()
                info = sess.get(sid)
                if not info:
                    return ""
                now = int(time.time())
                if now - info.get("last_seen", 0) > 60:
                    info["last_seen"] = now
                    if ip:
                        info["ip"] = ip[:64]
                    if time.time() - self._sessions_flushed > 300:
                        self._save_sessions()
            return sid
        except Exception:
            return ""

    def list_sessions(self) -> list:
        now = int(time.time())
        with self._lock:
            sess = self._load_sessions()
            return sorted(
                [{"id": k, **v} for k, v in sess.items() if v.get("exp", 0) > now],
                key=lambda x: x.get("last_seen", 0), reverse=True,
            )

    def revoke_session(self, sid: str):
        with self._lock:
            if self._load_sessions().pop(sid, None) is not None:
                self._save_sessions()

    def revoke_all_sessions(self, keep: str = ""):
        with self._lock:
            sess = self._load_sessions()
            for k in [k for k in sess if k != keep]:
                sess.pop(k, None)
            self._save_sessions()

    # ---------- two-factor (TOTP, RFC 6238) ----------
    def _totp(self) -> dict:
        try:
            data = json.loads(self.totp_file.read_text())
            return data if isinstance(data, dict) else {}
        except Exception:
            return {}

    def totp_enabled(self) -> bool:
        return bool(self._totp().get("enabled") and self._totp().get("secret"))

    def totp_begin(self) -> str:
        """Creates a pending secret; it only becomes active after totp_confirm() with a valid code."""
        secret = base64.b32encode(secrets.token_bytes(20)).decode("ascii").rstrip("=")
        with self._lock:
            data = self._totp()
            data["pending"] = secret
            data["pending_at"] = int(time.time())
            _write_private(self.totp_file, json.dumps(data))
        return secret

    def totp_confirm(self, code: str) -> list | None:
        """Activates the pending secret. Returns 8 one-time recovery codes (shown once) or None."""
        with self._lock:
            data = self._totp()
            pending = data.get("pending")
            if not pending or time.time() - data.get("pending_at", 0) > 1800:
                return None
            step = _totp_match(pending, code)
            if step is None:
                return None
            codes = [f"{secrets.token_hex(2)}-{secrets.token_hex(2)}" for _ in range(8)]
            _write_private(self.totp_file, json.dumps({
                "enabled": True, "secret": pending, "last_step": step, "since": int(time.time()),
                "recovery": [hashlib.sha256(c.encode()).hexdigest() for c in codes],
            }))
            return codes

    def totp_verify(self, code: str) -> bool:
        """Checks a 6-digit code (±30 s, each code usable once) or a recovery code (used up)."""
        code = (code or "").strip().replace(" ", "").lower()
        with self._lock:
            data = self._totp()
            if not data.get("enabled"):
                return True
            if len(code) == 9 and "-" in code:
                h = hashlib.sha256(code.encode()).hexdigest()
                rec = data.get("recovery", [])
                if h in rec:
                    rec.remove(h)
                    data["recovery"] = rec
                    _write_private(self.totp_file, json.dumps(data))
                    return True
                return False
            step = _totp_match(data.get("secret", ""), code)
            if step is None or step <= int(data.get("last_step", 0)):
                return False
            data["last_step"] = step
            _write_private(self.totp_file, json.dumps(data))
            return True

    def totp_status(self) -> dict:
        data = self._totp()
        return {"enabled": self.totp_enabled(), "since": data.get("since"), "recovery_left": len(data.get("recovery", []))}

    def totp_disable(self):
        with self._lock:
            try:
                self.totp_file.unlink()
            except FileNotFoundError:
                pass

    # ---------- Sign-in from Home OS (one-time tickets) ----------
    # Same contract as AppManager Pro / OmniDrive Pro / Ubuntu Update: the user creates a link code
    # here ("hos_…") and pastes it into Home OS → Settings → Connected apps → Backup Manager.
    # Home OS then opens /api/auth/homeos?ticket=…&next=… where ticket =
    #   v1.<base64url JSON {iss:"homeos", user, iat, exp, nonce}>.<base64url HMAC-SHA256(code, "v1." + JSON part)>
    # valid at most 120 s, each nonce once.
    def _homeos(self) -> dict:
        try:
            data = json.loads(self.homeos_file.read_text())
            return data if isinstance(data, dict) else {}
        except Exception:
            return {}

    def homeos_status(self) -> dict:
        d = self._homeos()
        return {"enabled": bool(d.get("code")), "created": d.get("created"), "last_used": d.get("last_used")}

    def homeos_create(self) -> str:
        code = "hos_" + secrets.token_urlsafe(32)
        with self._lock:
            _write_private(self.homeos_file, json.dumps({"code": code, "created": int(time.time()), "last_used": None}))
            self._ticket_nonces.clear()
        return code

    def homeos_remove(self):
        with self._lock:
            try:
                self.homeos_file.unlink()
            except FileNotFoundError:
                pass

    def homeos_verify(self, ticket: str) -> bool:
        d = self._homeos()
        code = d.get("code") or ""
        if not code or not isinstance(ticket, str) or len(ticket) > 2048:
            return False
        parts = ticket.split(".")
        if len(parts) != 3 or parts[0] != "v1":
            return False
        want = hmac.new(code.encode(), ("v1." + parts[1]).encode(), hashlib.sha256).digest()
        try:
            got = base64.urlsafe_b64decode(parts[2] + "=" * (-len(parts[2]) % 4))
            claims = json.loads(base64.urlsafe_b64decode(parts[1] + "=" * (-len(parts[1]) % 4)))
        except Exception:
            return False
        if not hmac.compare_digest(want, got) or not isinstance(claims, dict):
            return False
        now = int(time.time())
        iat, exp, nonce = claims.get("iat"), claims.get("exp"), claims.get("nonce")
        if claims.get("iss") != "homeos" or not isinstance(iat, int) or not isinstance(exp, int):
            return False
        if not isinstance(nonce, str) or not 16 <= len(nonce) <= 128:
            return False
        if exp < now or iat > now + 30 or exp - iat > 120:
            return False
        with self._lock:
            self._ticket_nonces = {n: e for n, e in self._ticket_nonces.items() if e >= now}
            if nonce in self._ticket_nonces:
                return False                  # replayed
            self._ticket_nonces[nonce] = exp
            d["last_used"] = now
            _write_private(self.homeos_file, json.dumps(d))
        return True

    # ---------- API tokens (for Home Assistant / scripts) ----------
    def _tokens(self) -> list:
        try:
            data = json.loads(self.tokens_file.read_text())
            return data if isinstance(data, list) else []
        except Exception:
            return []

    def list_tokens(self) -> list:
        return [{k: t.get(k) for k in ("id", "name", "scope", "prefix", "created", "last_used")} for t in self._tokens()]

    def create_token(self, name: str, scope: str) -> str:
        raw = "cbm_" + secrets.token_urlsafe(32)
        with self._lock:
            toks = self._tokens()
            if len(toks) >= 20:
                raise ValueError("too_many_tokens")
            toks.append({"id": secrets.token_hex(6), "name": name[:40], "scope": scope, "prefix": raw[:10],
                         "hash": hashlib.sha256(raw.encode()).hexdigest(), "created": int(time.time()), "last_used": None})
            _write_private(self.tokens_file, json.dumps(toks))
        return raw

    def revoke_token(self, token_id: str):
        with self._lock:
            _write_private(self.tokens_file, json.dumps([t for t in self._tokens() if t.get("id") != token_id]))

    def verify_token(self, raw: str) -> dict | None:
        if not raw or not raw.startswith("cbm_") or len(raw) > 100 or self.mode() == "setup":
            return None
        h = hashlib.sha256(raw.encode()).hexdigest()
        with self._lock:
            toks = self._tokens()
            for t in toks:
                if hmac.compare_digest(t.get("hash", ""), h):
                    now = int(time.time())
                    if not t.get("last_used") or now - t["last_used"] > 300:
                        t["last_used"] = now
                        _write_private(self.tokens_file, json.dumps(toks))
                    return t
        return None

    # ---------- access guard (failed sign-ins) ----------
    # 3 failures (password, 2FA code, Home OS ticket, password confirmations) lock the IP for LOCK_SECONDS.
    # 3 more failures within 24 h after that lock block the IP for good (until unblocked in Settings -> Security).
    # An IP that has signed in successfully before ("known") is only ever locked for LOCK_SECONDS, never blocked,
    # so a typo cannot lock the owner out (also when every client comes through one reverse proxy).
    # The overall brake (GLOBAL_FAILS from all IPs in 5 min) only applies to unknown IPs for the same reason.
    # State lives in .access_guard.json so a restart does not reset it.
    def client_ip(self, peer: str, headers) -> str:
        """X-Forwarded-For / CF-Connecting-IP are only trusted when the direct peer is in TRUSTED_PROXIES."""
        if peer and _ip_in(peer, self._trusted):
            fwd = headers.get("cf-connecting-ip") or headers.get("x-real-ip") or headers.get("x-forwarded-for", "").split(",")[0]
            fwd = (fwd or "").strip()
            if fwd:
                return fwd[:64]
        return peer or "unknown"

    def _g(self) -> dict:
        if self._guard is None:
            try:
                data = json.loads(self.guard_file.read_text())
            except Exception:
                data = {}
            if not isinstance(data, dict):
                data = {}
            self._guard = {k: data.get(k) if isinstance(data.get(k), dict) else {} for k in ("blocked", "known", "strikes")}
        return self._guard

    def _save_guard(self):
        _write_private(self.guard_file, json.dumps(self._guard or {}))

    def _event(self, kind: str, ip: str, info: dict):
        if self.on_event:
            try:
                self.on_event(kind, ip, info)
            except Exception as e:
                print(f"[auth] event hook failed: {e}")

    def lock_state(self, ip: str) -> str:
        """"blocked" (for good), "locked" (temporarily) or "" (may try)."""
        now = time.time()
        with self._lock:
            g = self._g()
            if ip in g["blocked"]:
                return "blocked"
            st = g["strikes"].get(ip)
            if st and st.get("until", 0) > now:
                return "locked"
            self._global_fails = [t for t in self._global_fails if now - t < 300]
            if ip not in g["known"] and len(self._global_fails) >= GLOBAL_FAILS:
                return "locked"
            return ""

    def is_locked(self, ip: str) -> bool:
        return bool(self.lock_state(ip))

    def record_fail(self, ip: str, what: str = "login"):
        now = time.time()
        event = None
        with self._lock:
            g = self._g()
            self._global_fails.append(now)
            fails = [t for t in self._fails.get(ip, []) if now - t < 900] + [now]
            if len(self._fails) > 5000:  # bounded memory
                self._fails.clear()
            if len(fails) < LOCK_FAILS:
                self._fails[ip] = fails
                return
            self._fails.pop(ip, None)
            st = g["strikes"].get(ip) or {}
            count = st.get("count", 0) + 1 if now - st.get("at", 0) < STRIKE_MEMORY else 1
            if count >= 2 and ip not in g["known"] and ip != "unknown":
                g["blocked"][ip] = {"since": int(now), "reason": what}
                g["strikes"].pop(ip, None)
                event = ("ip_blocked", {"reason": what})
            else:
                g["strikes"][ip] = {"count": count, "at": int(now), "until": int(now + LOCK_SECONDS)}
                event = ("ip_locked", {"reason": what, "seconds": LOCK_SECONDS, "known": ip in g["known"]})
            if len(g["strikes"]) > 1000:  # bounded: keep the newest
                for k in sorted(g["strikes"], key=lambda k: g["strikes"][k].get("at", 0))[:-1000]:
                    g["strikes"].pop(k, None)
            self._save_guard()
        print(f"[auth] {event[0]}: {ip} ({what})")
        self._event(event[0], ip, event[1])

    def clear_fails(self, ip: str):
        """A successful sign-in: forget the failures and remember the IP as known."""
        with self._lock:
            g = self._g()
            self._fails.pop(ip, None)
            g["strikes"].pop(ip, None)
            if ip and ip != "unknown":
                g["known"][ip] = int(time.time())
                if len(g["known"]) > MAX_KNOWN:
                    for k in sorted(g["known"], key=g["known"].get)[:-MAX_KNOWN]:
                        g["known"].pop(k, None)
            self._save_guard()

    def blocked_list(self) -> list:
        now = time.time()
        with self._lock:
            g = self._g()
            out = [{"ip": ip, "since": v.get("since"), "reason": v.get("reason", ""), "until": None}
                   for ip, v in g["blocked"].items()]
            out += [{"ip": ip, "since": v.get("at"), "reason": "", "until": v.get("until")}
                    for ip, v in g["strikes"].items() if v.get("until", 0) > now]
        return sorted(out, key=lambda x: x.get("since") or 0, reverse=True)

    def unblock(self, ip: str, trust: bool = False) -> bool:
        """Admin action: lift the block / lock of an IP. trust=True also marks it as known (someone the
        admin recognises): from then on it is only ever locked for a few minutes, never blocked."""
        with self._lock:
            g = self._g()
            found = g["blocked"].pop(ip, None) is not None
            found = g["strikes"].pop(ip, None) is not None or found
            self._fails.pop(ip, None)
            if trust:
                g["known"][ip] = int(time.time())
            if found or trust:
                self._save_guard()
        return found


LOCK_FAILS = 3
LOCK_SECONDS = max(1, int(os.getenv("LOGIN_LOCK_SECONDS", "300") or 300))
STRIKE_MEMORY = 24 * 3600
GLOBAL_FAILS = 100
MAX_KNOWN = 200


def totp_code(secret: str, step: int) -> str:
    key = base64.b32decode(secret + "=" * (-len(secret) % 8))
    digest = hmac.new(key, step.to_bytes(8, "big"), hashlib.sha1).digest()
    off = digest[-1] & 0x0F
    return f"{(int.from_bytes(digest[off:off + 4], 'big') & 0x7FFFFFFF) % 1_000_000:06d}"


def _totp_match(secret: str, code: str) -> int | None:
    """Returns the matching 30 s time step (current ±1) or None."""
    code = (code or "").strip().replace(" ", "")
    if not secret or len(code) != 6 or not code.isdigit():
        return None
    now = int(time.time()) // 30
    for step in (now, now - 1, now + 1):
        if hmac.compare_digest(totp_code(secret, step), code):
            return step
    return None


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
