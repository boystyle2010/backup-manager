import os
import re
import json
import hashlib
import time
import shutil
import asyncio
import tarfile
import tempfile
import threading
import subprocess
import urllib.parse
import urllib.request
import fnmatch
from datetime import datetime
from pathlib import Path

import docker
from fastapi import FastAPI, Request, HTTPException
from fastapi.responses import HTMLResponse, JSONResponse, RedirectResponse
from fastapi.staticfiles import StaticFiles
from pydantic import BaseModel
from apscheduler.schedulers.background import BackgroundScheduler

from auth import AuthStore, SESSION_COOKIE, validate_new_credentials
from safety import (
    ValidationError, is_safe_name, sanitize_settings, public_settings, valid_rclone_conf,
    safe_restore_target, check_manifest_shape, ManifestSigner, file_sha256,
    encrypt_recovery_key, decrypt_recovery_key, sanitize_app_settings, cron_trigger, restore_roots,
)
from notify import send as notify_send, should_send as notify_should, t as nt, channels as notify_channels
from retention import keep_set
from history import History
import archive_crypto

APP_VERSION = os.getenv("APP_VERSION", "dev")
# Kiểm tra bản mới: chỉ đọc GitHub Release công khai của repo này (UPDATE_CHECK=0 để tắt)
UPDATE_REPO = "boystyle2010/backup-manager"
UPDATE_CHECK = os.getenv("UPDATE_CHECK", "1") not in ("0", "false", "no")
app = FastAPI(title="Backup Manager", docs_url=None, redoc_url=None, openapi_url=None)

# Frontend = static files only (web/ in the repo, built into WEB_ROOT). The backend only speaks JSON,
# so a future Go server can serve the very same build output with embed.FS.
WEB_ROOT = Path(os.getenv("WEB_ROOT", Path(__file__).resolve().parent.parent / "web"))

BACKUP_ROOT = Path(os.getenv("BACKUP_ROOT", "/DATA/Backups"))
APPS_BACKUP_DIR = BACKUP_ROOT / "apps"
SETTINGS_FILE = BACKUP_ROOT / "settings.json"
CLOUD_INDEX_CACHE = BACKUP_ROOT / "cloud_index_cache.json"
LAST_REPORT_FILE = BACKUP_ROOT / "last_run_report.json"
RCLONE_CONFIG_PATH = Path(os.getenv("RCLONE_CONFIG", "/root/.config/rclone/rclone.conf"))
SELF_CONTAINER = os.getenv("SELF_CONTAINER_NAME", "backup-manager")
# The container was called "casaos-backup-manager" before the rename: never list ourselves under either name
SELF_NAMES = {SELF_CONTAINER, "backup-manager", "casaos-backup-manager"}
APPS_CONFIG_FILE = BACKUP_ROOT / "apps_config.json"
VERIFY_REPORT_FILE = BACKUP_ROOT / "verify_report.json"
HISTORY = History(BACKUP_ROOT / "history.json")

APPS_BACKUP_DIR.mkdir(parents=True, exist_ok=True)
RCLONE_CONFIG_PATH.parent.mkdir(parents=True, exist_ok=True)

# ================= BẢO MẬT & ĐĂNG NHẬP SESSION =================
AUTH = AuthStore(BACKUP_ROOT)
SIGNER = ManifestSigner(BACKUP_ROOT / ".manifest_keys")
# Trang nhúng (iframe) trực tiếp từ nguồn khác: EMBED_ORIGINS="https://home.example.com" (qua proxy Home OS thì không cần)
EMBED_ORIGINS = " ".join(o.strip() for o in os.getenv("EMBED_ORIGINS", "").replace(",", " ").split() if re.match(r"^https?://[A-Za-z0-9.:\-\[\]]+$", o.strip()))
PUBLIC_PATHS = {"/login", "/api/login", "/api/logout", "/api/health", "/api/auth/status", "/api/auth/setup", "/manifest.json",
                "/api/auth/homeos"}
PUBLIC_PREFIXES = ("/static/",)
UNSAFE_METHODS = {"POST", "PUT", "PATCH", "DELETE"}

def validate_safe_segment(val: str) -> str:
    if not is_safe_name(val):
        raise HTTPException(status_code=400, detail="Tên ứng dụng hoặc phiên bản không hợp lệ!")
    return val

def _write_private_json(filepath: Path, data: dict):
    tmp = filepath.with_suffix(filepath.suffix + ".tmp")
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
    os.replace(tmp, filepath)

def atomic_write_json(filepath: Path, data: dict):
    # Mọi file JSON của app (cài đặt chứa mật khẩu mã hoá, manifest, cache) chỉ root đọc được
    _write_private_json(filepath, data)

def _cookie_path(request: Request) -> str:
    # Mở qua proxy Home OS (/proxy/<id>/): cookie chỉ gửi cho app này, không lộ sang app khác cùng origin
    prefix = request.headers.get("x-forwarded-prefix", "")
    return prefix + "/" if re.fullmatch(r"/proxy/[A-Za-z0-9_-]{1,64}", prefix) else "/"

def _security_headers(resp, path: str, versioned: bool = False):
    h = resp.headers
    h.setdefault("X-Content-Type-Options", "nosniff")
    h.setdefault("Referrer-Policy", "same-origin")
    ancestors = ("'self' " + EMBED_ORIGINS).strip()
    if not EMBED_ORIGINS:
        h.setdefault("X-Frame-Options", "SAMEORIGIN")
    h.setdefault("Content-Security-Policy",
                 "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; "
                 "img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; "
                 f"base-uri 'self'; form-action 'self'; frame-ancestors {ancestors}")
    if path.startswith("/api/"):
        h.setdefault("Cache-Control", "no-store")
    elif path.startswith("/static/"):
        h["Cache-Control"] = "public, max-age=31536000, immutable" if versioned else "no-cache"
    return resp

# API tokens (Settings -> Security) only reach these routes. "read" < "backup".
TOKEN_ROUTES = {
    "read": [("GET", r"/api/(health|task-status|overview|history)")],
    "backup": [("GET", r"/api/(health|task-status|overview|history)"),
               ("POST", r"/api/backup/[A-Za-z0-9_.-]{1,128}"), ("POST", r"/api/backup-batch")],
}

def _check_lock(ip: str):
    """403 ip_blocked (blocked for good) or 429 too_many_attempts (locked for a few minutes)."""
    st = AUTH.lock_state(ip)
    if st == "blocked":
        raise HTTPException(status_code=403, detail="ip_blocked")
    if st:
        raise HTTPException(status_code=429, detail="too_many_attempts")

def _client_ip(request: Request) -> str:
    return AUTH.client_ip(request.client.host if request.client else "", request.headers)

@app.middleware("http")
async def security_middleware(request: Request, call_next):
    path = request.url.path
    if path.startswith("/api/") and path not in ("/api/health", "/api/auth/status") \
            and AUTH.lock_state(_client_ip(request)) == "blocked":
        return _security_headers(JSONResponse({"detail": "ip_blocked"}, status_code=403), path)
    # Bearer token (scripts, Home Assistant): no cookies involved, so no CSRF; limited to TOKEN_ROUTES
    authz = request.headers.get("authorization", "")
    if authz[:7].lower() == "bearer " and path.startswith("/api/"):
        tok = AUTH.verify_token(authz[7:].strip())
        if not tok:
            return _security_headers(JSONResponse({"detail": "Invalid token"}, status_code=401), path)
        if not any(request.method == m and re.fullmatch(rx, path) for m, rx in TOKEN_ROUTES.get(tok.get("scope"), [])):
            return _security_headers(JSONResponse({"detail": "Token scope does not allow this"}, status_code=403), path)
        request.state.sid = ""
        return _security_headers(await call_next(request), path, bool(request.query_params.get("v")))
    # CSRF: mọi request thay đổi dữ liệu phải có header tuỳ chỉnh (trình duyệt không cho trang khác gửi header này
    # sang đây nếu không qua CORS preflight — app không bật CORS) và không được đến từ site khác.
    if request.method in UNSAFE_METHODS and path.startswith("/api/"):
        if request.headers.get("x-cbm-csrf") != "1" or request.headers.get("sec-fetch-site") == "cross-site":
            return _security_headers(JSONResponse({"detail": "CSRF check failed"}, status_code=403), path)

    sid = AUTH.verify_session(request.cookies.get(SESSION_COOKIE, ""), _client_ip(request))
    request.state.sid = sid
    if sid or path in PUBLIC_PATHS or path.startswith(PUBLIC_PREFIXES):
        return _security_headers(await call_next(request), path, bool(request.query_params.get("v")))

    if path.startswith("/api/"):
        return _security_headers(JSONResponse({"detail": "Unauthorized"}, status_code=401), path)
    rd = path + (("?" + request.url.query) if request.url.query else "")
    # Proxy Home OS tự thêm tiền tố /proxy/<id> vào Location
    return _security_headers(RedirectResponse(url=f"/login?rd={urllib.parse.quote(rd, safe='/')}", status_code=302), path)

IGNORED_MOUNT_SOURCES = [
    "/var/run/docker.sock",
    "/etc/localtime",
    "/etc/timezone",
    "/run/dbus",
    "/dev",
    "/sys",
    "/proc"
]

DEFAULT_SETTINGS = {
    "ha_schedule_enabled": True,
    "ha_schedule": "30 3 * * 0",
    "ha_auto_clean": True,
    "excluded_auto_apps": [],
    "backup_mode": "local_cloud",
    "schedule": "0 3 * * *",
    "schedule_enabled": False,
    "retention_count": 5,
    "max_app_size_gb": 10.0,     # Giới hạn tối đa mỗi container (GB)
    "min_free_ssd_gb": 5.0,      # Dung lượng SSD trống tối thiểu phải giữ lại (GB)
    "encryption_enabled": False,
    "encryption_password": "",
    "rclone_remote": "gdrive:CasaOS_Backups",
    "last_cloud_sync": "Chưa đồng bộ",
    "last_cloud_error": None,
    # Giữ bản: "count" = N bản mới nhất, "gfs" = theo ngày / tuần / tháng
    "retention_mode": "count",
    "gfs_daily": 7,
    "gfs_weekly": 4,
    "gfs_monthly": 6,
    "cloud_retention_count": 0,          # 0 = như SSD
    "compression": "gzip",               # gzip | zstd
    "rclone_bwlimit": "",                # vd "10M" hoặc "08:00,2M 23:00,off"
    "rclone_remote_2": "",               # Cloud phụ (bản sao thứ hai, 3-2-1)
    "last_cloud_error_2": None,
    # Kiểm tra bản sao lưu định kỳ
    "verify_enabled": False,
    "verify_schedule": "0 5 * * 0",
    "verify_cloud": True,
    "verify_extract": True,
    # Thông báo
    "notify_on": "errors",               # off | errors | always
    "notify_lang": "vi",
    "notify_telegram_token": "",
    "notify_telegram_chat": "",
    "notify_ntfy_url": "",
    "notify_ntfy_token": "",
    "notify_discord_webhook": "",
    "notify_webhook_url": "",
}

# Cài đặt riêng từng app (apps_config.json): lệnh pre/post chạy BÊN TRONG container của app đó (docker exec)
APP_DEFAULTS = {"stop_during_backup": False, "excludes": [], "pre_cmd": "", "post_cmd": "", "retention_count": 0}

def load_apps_config() -> dict:
    try:
        data = json.loads(APPS_CONFIG_FILE.read_text())
        return {k: v for k, v in data.items() if is_safe_name(k) and isinstance(v, dict)} if isinstance(data, dict) else {}
    except Exception:
        return {}

def app_config(app_name: str) -> dict:
    return {**APP_DEFAULTS, **load_apps_config().get(app_name, {})}

def cloud_remotes(settings: dict) -> list:
    """Primary + optional mirror remote (validated by sanitize_settings)."""
    out = []
    for k in ("rclone_remote", "rclone_remote_2"):
        r = (settings.get(k) or "").strip().rstrip("/")
        if r and r not in out:
            out.append(r)
    return out

# Temporary files of restore / verify (decrypted or decompressed data): never part of a Cloud upload
TEMP_EXCLUDES = ["--exclude", "decrypted_temp.*", "--exclude", "decompressed_temp.tar",
                 "--exclude", ".verify_dec*", "--exclude", "extract_tmp/**", "--exclude", "*.tmp"]

def rclone_extra(settings: dict) -> list:
    bw = (settings.get("rclone_bwlimit") or "").strip()
    # một tham số "--bwlimit=..." duy nhất: giá trị đã kiểm tra bằng regex, không thể chèn thêm cờ
    return [f"--bwlimit={bw}"] if bw and bw.lower() != "off" else []

TASK_STATE = {
    "active": False,
    "task_type": "",
    "title": "",
    "detail": "",
    "progress": 0,
    "status": "idle",
    "updated_at": 0
}
CANCEL_EVENT = threading.Event()
ACTIVE_PROC = None
PROC_LOCK = threading.Lock()
CACHE_LOCK = threading.Lock()
REPORT_LOCK = threading.Lock()
_DOCKER_CLIENT = None
DOCKER_HOST = os.getenv("DOCKER_HOST") or "unix://var/run/docker.sock"

class TaskCancelledError(Exception):
    pass

class AppSkippedOversizeError(Exception):
    """Ngoại lệ riêng khi Container phình quá lớn hoặc làm đầy SSD"""
    pass

TASK_START_LOCK = threading.Lock()

def claim_task(task_type: str, title: str, detail: str = "", progress: int = 5) -> bool:
    """Marks a new task as running unless one is already active (atomic check + set)."""
    with TASK_START_LOCK:
        if TASK_STATE.get("active"):
            return False
        CANCEL_EVENT.clear()
        update_task(True, task_type, title, detail, progress, "running")
        return True

def update_task(active: bool, task_type="", title="", detail="", progress=0, status="running"):
    TASK_STATE.update({
        "active": active,
        "task_type": task_type,
        "title": title,
        "detail": detail,
        "progress": progress,
        "status": status,
        "updated_at": time.time()
    })

def get_docker_client():
    """Sử dụng kết nối Docker Client tái sử dụng để tránh rò rỉ socket file descriptors"""
    global _DOCKER_CLIENT
    try:
        if _DOCKER_CLIENT is None:
            _DOCKER_CLIENT = docker.DockerClient(base_url=DOCKER_HOST, version="auto", timeout=30)
        else:
            _DOCKER_CLIENT.ping()
        return _DOCKER_CLIENT
    except Exception:
        _DOCKER_CLIENT = docker.DockerClient(base_url=DOCKER_HOST, version="auto", timeout=30)
        return _DOCKER_CLIENT

def load_last_report() -> dict:
    with REPORT_LOCK:
        if LAST_REPORT_FILE.exists():
            try:
                with open(LAST_REPORT_FILE, "r") as f:
                    return json.load(f)
            except Exception:
                pass
        existing = get_merged_backups()
        seen = set()
        succeeded_init = []
        latest_ts = ""
        for b in existing:
            aname = b.get("app_name")
            if aname and aname not in seen:
                seen.add(aname)
                if not latest_ts:
                    latest_ts = b.get("timestamp_str", "")
                succeeded_init.append({
                    "app_name": aname,
                    "size_mb": b.get("size_mb", 0),
                    "version_id": b.get("version_id", ""),
                    "synced_cloud": bool(b.get("on_cloud"))
                })
        return {
            "report_id": "init" if succeeded_init else "",
            "timestamp": latest_ts,
            "trigger_type": "Trạng thái khởi tạo hệ thống",
            "unread_by_admin": False,
            "has_warnings": False,
            "succeeded": succeeded_init,
            "skipped": []
        }

def save_last_report(report: dict):
    with REPORT_LOCK:
        atomic_write_json(LAST_REPORT_FILE, report)

def run_cancellable_cmd(cmd: list, timeout: int = 900, extra_env: dict = None):
    global ACTIVE_PROC
    if CANCEL_EVENT.is_set():
        raise TaskCancelledError("Đã hủy tiến trình theo yêu cầu người dùng")

    env = os.environ.copy()
    if extra_env:
        env.update(extra_env)

    # Output goes to temp files, not pipes: a pipe nobody reads fills at ~64 KB and blocks the child.
    out_f = tempfile.TemporaryFile()
    err_f = tempfile.TemporaryFile()
    proc = subprocess.Popen(cmd, stdout=out_f, stderr=err_f, env=env)
    with PROC_LOCK:
        ACTIVE_PROC = proc

    def _read(f, limit=1024 * 1024):
        f.seek(0, os.SEEK_END)
        size = f.tell()
        f.seek(max(0, size - limit))   # keep the tail: the error is at the end
        return f.read().decode("utf-8", errors="replace")

    start_t = time.time()
    try:
        while proc.poll() is None:
            if CANCEL_EVENT.is_set():
                proc.terminate()
                try:
                    proc.wait(timeout=3)
                except Exception:
                    proc.kill()
                raise TaskCancelledError("Đã hủy tiến trình theo yêu cầu người dùng")
            if time.time() - start_t > timeout:
                proc.kill()
                proc.wait()
                raise Exception("Quá thời gian thực thi (Timeout)")
            time.sleep(0.25)
        return proc.returncode, _read(out_f), _read(err_f)
    finally:
        with PROC_LOCK:
            ACTIVE_PROC = None
        out_f.close()
        err_f.close()

def load_settings():
    if SETTINGS_FILE.exists():
        try:
            with open(SETTINGS_FILE, "r") as f:
                data = json.load(f)
                return {**DEFAULT_SETTINGS, **data}
        except Exception:
            pass
    return DEFAULT_SETTINGS.copy()

def save_settings(settings: dict):
    atomic_write_json(SETTINGS_FILE, settings)

def sha256sum(filepath: Path) -> str:
    h = hashlib.sha256()
    with open(filepath, "rb") as f:
        while chunk := f.read(8192 * 1024):
            if CANCEL_EVENT.is_set():
                raise TaskCancelledError("Đã hủy tiến trình")
            h.update(chunk)
    return h.hexdigest()

_DIR_SIZE_CACHE = {}

def invalidate_dir_cache():
    # Mark every size as stale but keep the value: the overview shows it until the new one is ready.
    for k, (_, v) in list(_DIR_SIZE_CACHE.items()):
        _DIR_SIZE_CACHE[k] = (0.0, v)

_DIR_SIZE_BUSY: set = set()

def get_dir_size_mb_bg(path: Path, ttl: int = 300) -> float:
    """Size for the overview without making the page wait: the last known value (0 the very
    first time) while a background thread walks the folder. /DATA/AppData can hold hundreds
    of thousands of files (Home Assistant, Scrypted...) and took seconds to walk on every load."""
    key = str(path)
    hit = _DIR_SIZE_CACHE.get(key)
    if hit and (time.time() - hit[0]) < ttl:
        return hit[1]
    if key not in _DIR_SIZE_BUSY:
        _DIR_SIZE_BUSY.add(key)
        def work():
            try:
                get_dir_size_mb(path, ttl=0)
            finally:
                _DIR_SIZE_BUSY.discard(key)
        threading.Thread(target=work, daemon=True).start()
    return hit[1] if hit else 0.0

def get_dir_size_mb(path: Path, ttl: int = 45) -> float:
    now = time.time()
    key = str(path)
    if key in _DIR_SIZE_CACHE and (now - _DIR_SIZE_CACHE[key][0]) < ttl:
        return _DIR_SIZE_CACHE[key][1]
    total = 0
    if not path.exists():
        return 0.0
    for root, _, files in os.walk(path):
        for f in files:
            fp = os.path.join(root, f)
            if not os.path.islink(fp):
                try:
                    total += os.path.getsize(fp)
                except OSError:
                    pass
    val = round(total / (1024 * 1024), 2)
    _DIR_SIZE_CACHE[key] = (now, val)
    return val

EXCLUDED_BACKUP_DIRS = {".stversions", "__pycache__", ".cache", "index-v2", "index-v0.14.0.db"}

def is_ignored_backup_file(filename: str) -> bool:
    if "sync-conflict" in filename or ".corrupt" in filename:
        return True
    if filename.startswith((".syncthing.", "~syncthing~")):
        return True
    if filename.endswith((".old", ".db-wal", ".db-shm", ".log.1", ".log.fault")):
        return True
    return False

def path_excluded(rel: str, patterns) -> bool:
    """rel = path inside the mount ("cache/x.jpg"). A pattern matches the whole relative path or any one name,
    e.g. "cache", "*.log", "transcodes/*", "data/thumbs"."""
    if not patterns or not rel or rel == ".":
        return False
    rel = rel.replace(os.sep, "/")
    parts = rel.split("/")
    for pat in patterns:
        if fnmatch.fnmatch(rel, pat) or ("/" not in pat and any(fnmatch.fnmatch(p, pat) for p in parts)):
            return True
        if "/" in pat and any(fnmatch.fnmatch("/".join(parts[:i]), pat) for i in range(1, len(parts))):
            return True
    return False

def check_mount_size_within_limit(path_str: str, limit_bytes: int, excludes=()) -> tuple[bool, int]:
    """Quét nhanh dung lượng thư mục (đã trừ các thư mục rác/index): Ngắt ngay nếu vượt limit_bytes"""
    if not os.path.exists(path_str):
        return True, 0
    if os.path.isfile(path_str):
        try:
            sz = os.path.getsize(path_str)
            return sz <= limit_bytes, sz
        except OSError:
            return True, 0

    total = 0
    backup_root_str = str(BACKUP_ROOT).rstrip("/")
    for root, dirs, files in os.walk(path_str):
        rel_root = os.path.relpath(root, path_str)
        dirs[:] = [
            d for d in dirs
            if os.path.join(root, d).rstrip("/") != backup_root_str
            and d not in EXCLUDED_BACKUP_DIRS
            and not d.startswith("index-v")
            and not path_excluded(os.path.normpath(os.path.join(rel_root, d)), excludes)
        ]
        for f in files:
            if is_ignored_backup_file(f) or path_excluded(os.path.normpath(os.path.join(rel_root, f)), excludes):
                continue
            fp = os.path.join(root, f)
            if not os.path.islink(fp):
                try:
                    total += os.path.getsize(fp)
                    if total > limit_bytes:
                        return False, total
                except OSError:
                    pass
    return True, total

def get_free_ssd_gb() -> float:
    _, _, free = shutil.disk_usage(BACKUP_ROOT)
    return round(free / (1024 ** 3), 2)

def should_backup_mount(source: str, app_name: str = "") -> bool:
    src_clean = source.rstrip("/")
    backup_root_str = str(BACKUP_ROOT).rstrip("/")

    if src_clean in ["", "/", "/DATA", "/DATA/Media", "/DATA/Downloads", "/DATA/AppData", backup_root_str] or src_clean.startswith(backup_root_str + "/"):
        return False

    # Chặn tuyệt đối việc container này (VD: Syncthing) sao lưu hoặc ghi đè thư mục AppData của container khác (VD: Home Assistant)
    if app_name and src_clean.startswith("/DATA/AppData/"):
        parts = src_clean.split("/")
        if len(parts) >= 4:
            folder_owner = parts[3].lower()
            app_clean = app_name.lower()
            if folder_owner != app_clean and app_clean not in folder_owner and folder_owner not in app_clean:
                return False

    for ignored in IGNORED_MOUNT_SOURCES:
        if src_clean == ignored or src_clean.startswith(ignored + "/"):
            return False
    return True

def get_rclone_remotes() -> list:
    if not RCLONE_CONFIG_PATH.exists():
        return []
    try:
        res = subprocess.run(["rclone", "listremotes"], capture_output=True, text=True, timeout=8)
        if res.returncode == 0:
            return [line.strip() for line in res.stdout.splitlines() if line.strip()]
    except Exception:
        pass
    return []

def load_cloud_cache() -> dict:
    with CACHE_LOCK:
        if CLOUD_INDEX_CACHE.exists():
            try:
                with open(CLOUD_INDEX_CACHE, "r") as f:
                    return json.load(f)
            except Exception:
                pass
        return {}

def save_cloud_cache(cache: dict):
    with CACHE_LOCK:
        atomic_write_json(CLOUD_INDEX_CACHE, cache)

def refresh_cloud_cache():
    settings = load_settings()
    remote = settings.get("rclone_remote", "").strip().rstrip("/")
    if not remote or not get_rclone_remotes():
        return load_cloud_cache()
    try:
        cmd = ["rclone", "lsf", f"{remote}/apps", "-R", "--files-only", "--include", "manifest.json"]
        res = subprocess.run(cmd, capture_output=True, text=True, timeout=25)
        if res.returncode != 0:
            return load_cloud_cache()

        cache = load_cloud_cache()
        found_keys = set()
        for line in res.stdout.splitlines():
            parts = line.strip().split("/")
            if len(parts) >= 3 and parts[-1] == "manifest.json":
                app_name, ver_id = parts[0], parts[1]
                # Tên thư mục từ Cloud là dữ liệu bên ngoài: chỉ nhận tên an toàn (chống path traversal)
                if not (is_safe_name(app_name) and is_safe_name(ver_id)):
                    continue
                key = f"{app_name}/{ver_id}"
                found_keys.add(key)
                if key not in cache:
                    local_mf = APPS_BACKUP_DIR / app_name / ver_id / "manifest.json"
                    if local_mf.exists():
                        try:
                            cache[key] = json.loads(local_mf.read_text())
                        except Exception:
                            pass
                    else:
                        cat_res = subprocess.run(
                            ["rclone", "cat", f"{remote}/apps/{app_name}/{ver_id}/manifest.json"],
                            capture_output=True, text=True, timeout=12
                        )
                        if cat_res.returncode == 0 and len(cat_res.stdout) < 1024 * 1024:
                            try:
                                mf_data = json.loads(cat_res.stdout)
                                if isinstance(mf_data, dict) and mf_data.get("app_name") == app_name:
                                    cache[key] = mf_data
                            except Exception:
                                pass

        clean_cache = {k: v for k, v in cache.items() if k in found_keys}
        save_cloud_cache(clean_cache)
        return clean_cache
    except Exception:
        return load_cloud_cache()

def get_merged_backups():
    cloud_cache = load_cloud_cache()
    merged = {}

    if APPS_BACKUP_DIR.exists():
        for app_dir in sorted(APPS_BACKUP_DIR.iterdir()):
            if app_dir.is_dir():
                for ver_dir in sorted(app_dir.iterdir(), reverse=True):
                    mf = ver_dir / "manifest.json"
                    if mf.exists():
                        try:
                            data = json.loads(mf.read_text())
                            if data.get("app_name") != app_dir.name or data.get("version_id") != ver_dir.name:
                                continue
                            key = f"{data['app_name']}/{data['version_id']}"
                            data["on_ssd"] = True
                            data["on_cloud"] = key in cloud_cache
                            merged[key] = data
                        except Exception:
                            pass

    for key, c_data in cloud_cache.items():
        if key not in merged and isinstance(c_data, dict) and is_safe_name(c_data.get("app_name")) and is_safe_name(c_data.get("version_id")):
            item = c_data.copy()
            item["on_ssd"] = False
            item["on_cloud"] = True
            merged[key] = item

    for item in merged.values():
        item["signed"] = isinstance(item.get("sig"), str)
        if not item.get("size_mb") or float(item.get("size_mb", 0)) <= 0:
            item["size_mb"] = 0.01
    return sorted(merged.values(), key=lambda x: x.get("version_id", ""), reverse=True)

def discover_containers(merged_backups=None):
    if merged_backups is None:
        merged_backups = get_merged_backups()
    client = get_docker_client()
    containers = client.containers.list(all=True)
    result = []
    for c in containers:
        name = c.name.lstrip("/")
        if name in SELF_NAMES:
            continue
        attrs = c.attrs
        mounts = attrs.get("Mounts", [])
        data_mounts = []
        for m in mounts:
            src = m.get("Source", "")
            dst = m.get("Destination", "")
            mtype = m.get("Type", "bind")
            if should_backup_mount(src, name):
                data_mounts.append({"type": mtype, "source": src, "destination": dst})

        app_snaps = [b for b in merged_backups if b.get("app_name") == name]
        ssd_count = sum(1 for b in app_snaps if b.get("on_ssd"))
        cloud_count = sum(1 for b in app_snaps if b.get("on_cloud"))

        result.append({
            "id": c.short_id,
            "name": name,
            "image": attrs.get("Config", {}).get("Image", "unknown"),
            "status": c.status,
            "network_mode": attrs.get("HostConfig", {}).get("NetworkMode", "default"),
            "data_mounts": data_mounts,
            "backup_count": len(app_snaps),
            "ssd_count": ssd_count,
            "cloud_count": cloud_count,
            "has_ssd": ssd_count > 0,
            "has_cloud": cloud_count > 0,
            "latest_backup": app_snaps[0]["timestamp_str"] if app_snaps else "Chưa có"
        })
    return result

def _purge_cloud_dir_sync(remote_target_path: str):
    """Xóa thư mục trên Cloud an toàn với timeout rộng và retry"""
    for _ in range(2):
        try:
            res = subprocess.run(
                ["rclone", "purge", remote_target_path, "--contimeout", "15s", "--timeout", "45s"],
                capture_output=True, text=True, timeout=60
            )
            if res.returncode == 0 or "directory not found" in (res.stderr or "").lower():
                break
        except Exception:
            pass
        time.sleep(1)

def retention_keep(app_name: str, versions: list, settings: dict, cloud: bool = False) -> set:
    """Snapshots to keep: per-app override > Cloud count (on Cloud) > global rule (count or GFS)."""
    per_app = int(app_config(app_name).get("retention_count") or 0)
    if per_app > 0:
        return keep_set(versions, "count", count=per_app)
    crc = int(settings.get("cloud_retention_count") or 0)
    if cloud and crc > 0:
        return keep_set(versions, "count", count=crc)
    return keep_set(versions, settings.get("retention_mode", "count"), count=int(settings.get("retention_count", 5)),
                    daily=int(settings.get("gfs_daily", 7)), weekly=int(settings.get("gfs_weekly", 4)),
                    monthly=int(settings.get("gfs_monthly", 6)))

def apply_retention(app_name: str, settings: dict | None = None):
    """The rule counts snapshots across SSD and Cloud together: "keep 3" means 3 versions in all.
    Before, SSD and Cloud each kept their own 3 newest; a version only on one side (an upload
    that failed, an SSD copy removed after an error) then left 4 or more versions in the list."""
    if not is_safe_name(app_name):
        return
    settings = settings or load_settings()

    app_dir = APPS_BACKUP_DIR / app_name
    ssd_vers = [d.name for d in app_dir.iterdir() if d.is_dir() and is_safe_name(d.name)] if app_dir.exists() else []

    cache = load_cloud_cache()
    remotes = cloud_remotes(settings) if get_rclone_remotes() else []
    primary = remotes[0] if remotes else ""
    cached_vers = [k.split("/", 1)[1] for k in cache if k.startswith(f"{app_name}/")]
    cloud_vers: dict = {}   # remote -> versions on it (None when it could not be listed)
    for remote in remotes:
        vers = None
        try:
            res = subprocess.run(
                ["rclone", "lsf", f"{remote}/apps/{app_name}", "--dirs-only", "--contimeout", "15s", "--timeout", "30s"],
                capture_output=True, text=True, timeout=35
            )
            if res.returncode == 0:
                vers = [v.strip().rstrip("/") for v in res.stdout.splitlines() if is_safe_name(v.strip().rstrip("/"))]
        except Exception:
            pass
        if remote == primary:
            vers = sorted(set(vers or []) | set(cached_vers))
        cloud_vers[remote] = vers

    # One rule over every known version (SSD + primary Cloud), applied to both sides.
    known = sorted(set(ssd_vers) | set(cloud_vers.get(primary) or cached_vers))
    keep_all = retention_keep(app_name, known, settings)

    # 1. SSD
    for v in ssd_vers:
        if v not in keep_all:
            shutil.rmtree(app_dir / v, ignore_errors=True)

    # 2. Cloud (primary + mirror): "Versions kept on Cloud" > 0 is its own count, else the shared rule
    crc = int(settings.get("cloud_retention_count") or 0)
    per_app = int(app_config(app_name).get("retention_count") or 0)
    for remote, vers in cloud_vers.items():
        if vers is None:
            continue   # not listed (network): delete nothing rather than guess
        keep = retention_keep(app_name, vers, settings, cloud=True) if (crc > 0 and per_app <= 0) else keep_all
        for v in vers:
            if v not in keep:
                if remote == primary:
                    cache.pop(f"{app_name}/{v}", None)
                _purge_cloud_dir_sync(f"{remote}/apps/{app_name}/{v}")
    if not remotes and cached_vers:
        keep = retention_keep(app_name, cached_vers, settings, cloud=True) if (crc > 0 and per_app <= 0) else keep_all
        for v in cached_vers:
            if v not in keep:
                cache.pop(f"{app_name}/{v}", None)
    save_cloud_cache(cache)
    invalidate_dir_cache()

def enforce_all_retentions():
    """Quét và ép toàn bộ ứng dụng trên SSD & Cloud tuân thủ quy tắc giữ bản hiện tại"""
    try:
        settings = load_settings()
        cache = load_cloud_cache()
        all_apps = set()
        if APPS_BACKUP_DIR.exists():
            for d in APPS_BACKUP_DIR.iterdir():
                if d.is_dir():
                    all_apps.add(d.name)
        for k, v in cache.items():
            if "/" in k:
                all_apps.add(k.split("/")[0])
            if isinstance(v, dict) and v.get("app_name"):
                all_apps.add(v["app_name"])
        for app_name in sorted(a for a in all_apps if is_safe_name(a)):
            apply_retention(app_name, settings)
    except Exception as e:
        print(f"[RETENTION CLEANUP ERROR] {e}")

# ================= PUSH & PULL CLOUD =================
def sync_to_cloud(app_name: str = "ALL", version_id: str = None, update_progress: bool = True):
    settings = load_settings()
    remote = settings.get("rclone_remote", "").strip().rstrip("/")
    if not remote:
        return False, "Chưa nhập đường dẫn Rclone Remote"
    if not RCLONE_CONFIG_PATH.exists() or RCLONE_CONFIG_PATH.stat().st_size == 0:
        msg = "Chưa có cấu hình rclone.conf"
        settings["last_cloud_error"] = msg
        save_settings(settings)
        return False, msg

    try:
        target_label = "Tất cả ứng dụng" if app_name == "ALL" else (f"{app_name} ({version_id})" if version_id else app_name)
        if update_progress:
            update_task(True, "cloud_sync", f"Đang đẩy lên Cloud ({target_label})...", f"Đồng bộ tới {remote}", 35, "running")

        if app_name == "ALL":
            src_path = str(APPS_BACKUP_DIR)
            dst_path = f"{remote}/apps"
        elif version_id:
            local_ver_dir = APPS_BACKUP_DIR / app_name / version_id
            if not local_ver_dir.exists():
                return False, f"Không tìm thấy phiên bản {version_id} trên SSD"
            src_path = str(local_ver_dir)
            dst_path = f"{remote}/apps/{app_name}/{version_id}"
        else:
            local_app_dir = APPS_BACKUP_DIR / app_name
            if not local_app_dir.exists():
                msg = f"Ứng dụng [{app_name}] chưa có bản sao lưu nào trên ổ SSD!"
                if update_progress:
                    update_task(False, "cloud_sync", "Không có dữ liệu", msg, 100, "error")
                return False, msg
            src_path = str(local_app_dir)
            dst_path = f"{remote}/apps/{app_name}"

        def _copy(dst):
            cmd = [
                "rclone", "copy", src_path, dst,
                "--transfers", "4",
                "--checkers", "8",
                "--contimeout", "15s",
                "--timeout", "60s",
                "--exclude", "cloud_index_cache.json",
                *TEMP_EXCLUDES,
                *rclone_extra(settings),
            ]
            return run_cancellable_cmd(cmd, timeout=3600)
        rc, out, err = _copy(dst_path)
        # Cloud phụ (bản sao thứ hai): lỗi ở đây chỉ là cảnh báo, không làm hỏng lần đẩy chính
        mirror = (settings.get("rclone_remote_2") or "").strip().rstrip("/")
        if rc == 0 and mirror and mirror != remote:
            if update_progress:
                update_task(True, "cloud_sync", f"Đang sao chép sang Cloud phụ ({target_label})...", f"Đồng bộ tới {mirror}", 70, "running")
            rc2, _, err2 = _copy(mirror + dst_path[len(remote):])
            settings["last_cloud_error_2"] = None if rc2 == 0 else (err2.strip() or "Lỗi rclone")[:500]
        if rc == 0:
            if update_progress:
                update_task(True, "cloud_sync", "Đang cập nhật danh mục Cloud...", "Lưu trạng thái đồng bộ...", 85, "running")
            cache = load_cloud_cache()
            if version_id and app_name != "ALL":
                mf = APPS_BACKUP_DIR / app_name / version_id / "manifest.json"
                if mf.exists():
                    try:
                        cache[f"{app_name}/{version_id}"] = json.loads(mf.read_text())
                    except Exception:
                        pass
            else:
                scan_dirs = [APPS_BACKUP_DIR / app_name] if app_name != "ALL" else (list(APPS_BACKUP_DIR.iterdir()) if APPS_BACKUP_DIR.exists() else [])
                for a_dir in scan_dirs:
                    if a_dir.exists() and a_dir.is_dir():
                        for ver_dir in a_dir.iterdir():
                            mf = ver_dir / "manifest.json"
                            if mf.exists():
                                try:
                                    cache[f"{a_dir.name}/{ver_dir.name}"] = json.loads(mf.read_text())
                                except Exception:
                                    pass
            save_cloud_cache(cache)

            settings["last_cloud_sync"] = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
            settings["last_cloud_error"] = None
            save_settings(settings)
            if update_progress:
                update_task(False, "cloud_sync", "Đẩy lên Cloud hoàn tất!", f"Đã đồng bộ [{target_label}] lên {remote}", 100, "completed")
            return True, f"Đã đồng bộ [{target_label}] lên {remote} thành công!"
        else:
            err_msg = err.strip() or "Lỗi rclone"
            settings["last_cloud_error"] = err_msg
            save_settings(settings)
            if update_progress:
                update_task(False, "cloud_sync", "Lỗi đồng bộ Cloud", err_msg, 100, "error")
            return False, err_msg
    except TaskCancelledError as ce:
        if update_progress:
            update_task(False, "cloud_sync", "Đã hủy đồng bộ Cloud", str(ce), 100, "cancelled")
        return False, str(ce)
    except Exception as e:
        settings["last_cloud_error"] = str(e)
        save_settings(settings)
        if update_progress:
            update_task(False, "cloud_sync", "Lỗi đồng bộ Cloud", str(e), 100, "error")
        return False, str(e)

def pull_from_cloud_worker(app_name: str = "ALL"):
    settings = load_settings()
    remote = settings.get("rclone_remote", "").strip().rstrip("/")
    target_label = "Tất cả ứng dụng" if app_name == "ALL" else app_name
    try:
        update_task(True, "cloud_pull", f"Đang tải từ Cloud ({target_label})...", f"Kéo dữ liệu từ {remote}", 30, "running")
        if app_name == "ALL":
            src_path = f"{remote}/apps"
            dst_path = str(APPS_BACKUP_DIR)
        else:
            src_path = f"{remote}/apps/{app_name}"
            dst_dir = APPS_BACKUP_DIR / app_name
            dst_dir.mkdir(parents=True, exist_ok=True)
            dst_path = str(dst_dir)

        cmd = ["rclone", "copy", src_path, dst_path, "--transfers", "4", *rclone_extra(settings)]
        rc, out, err = run_cancellable_cmd(cmd, timeout=3600)
        if rc == 0:
            update_task(True, "cloud_pull", "Đang cập nhật danh mục...", "Quét các gói vừa tải về...", 85, "running")
            refresh_cloud_cache()
            invalidate_dir_cache()
            update_task(False, "cloud_pull", "Tải từ Cloud hoàn tất!", f"Đã tải [{target_label}] về SSD thành công", 100, "completed")
        else:
            update_task(False, "cloud_pull", "Lỗi tải từ Cloud", err.strip() or "Không tìm thấy dữ liệu trên Cloud", 100, "error")
    except TaskCancelledError as ce:
        update_task(False, "cloud_pull", "Đã hủy tải từ Cloud", str(ce), 100, "cancelled")
    except Exception as e:
        update_task(False, "cloud_pull", "Lỗi tải từ Cloud", str(e), 100, "error")

# ================= BACKUP CORE (CÓ BẢO VỆ SSD & NÉN AN TOÀN KHI CONTAINER ĐANG CHẠY) =================
def backup_single_app(app_name: str, manage_task_state: bool = True) -> dict:
    if CANCEL_EVENT.is_set():
        raise TaskCancelledError("Đã hủy tiến trình sao lưu")

    client = get_docker_client()
    try:
        container = client.containers.get(app_name)
    except docker.errors.NotFound:
        raise HTTPException(status_code=404, detail=f"Không tìm thấy container {app_name}")

    settings = load_settings()
    cfg = app_config(app_name)
    excludes = cfg.get("excludes") or []
    max_app_gb = float(settings.get("max_app_size_gb", 10.0))
    min_free_gb = float(settings.get("min_free_ssd_gb", 5.0))
    limit_bytes = int(max_app_gb * (1024 ** 3))
    min_free_bytes = int(min_free_gb * (1024 ** 3))

    free_now_gb = get_free_ssd_gb()
    if free_now_gb < min_free_gb:
        raise AppSkippedOversizeError(
            f"Ổ SSD chỉ còn trống {free_now_gb} GB (dưới mức bảo vệ tối thiểu {min_free_gb} GB)"
        )

    attrs = container.attrs
    mounts = attrs.get("Mounts", [])

    if manage_task_state:
        update_task(True, "backup", f"Đang kiểm tra dung lượng {app_name}...", "Đo kích thước AppData & kiểm tra giới hạn SSD", 10, "running")

    total_est_bytes = 0
    for m in mounts:
        src = m.get("Source", "")
        if should_backup_mount(src, app_name) and os.path.exists(src):
            remaining_quota = limit_bytes - total_est_bytes
            within_limit, dir_sz = check_mount_size_within_limit(src, remaining_quota, excludes)
            total_est_bytes += dir_sz
            if not within_limit or total_est_bytes > limit_bytes:
                est_gb = round(total_est_bytes / (1024 ** 3), 2)
                raise AppSkippedOversizeError(
                    f"Phình quá mức cho phép (nặng hơn {est_gb} GB / giới hạn {max_app_gb} GB)"
                )
            _, _, current_free_b = shutil.disk_usage(BACKUP_ROOT)
            if (current_free_b - total_est_bytes) < min_free_bytes:
                raise AppSkippedOversizeError(
                    f"Dữ liệu quá lớn so với dung lượng SSD còn trống (giữ tối thiểu {min_free_gb} GB)"
                )

    now = datetime.now()
    ver_id = now.strftime("%Y%m%d_%H%M%S")
    target_dir = APPS_BACKUP_DIR / app_name / ver_id
    target_dir.mkdir(parents=True, exist_ok=True)
    stopped_by_us = False

    try:
        # Lệnh chạy trước (vd pg_dump) — chạy BÊN TRONG container của app
        if cfg.get("pre_cmd"):
            if manage_task_state:
                update_task(True, "backup", f"Đang chạy lệnh trước sao lưu ({app_name})...", cfg["pre_cmd"][:80], 15, "running")
            run_app_hook(container, cfg["pre_cmd"], "pre_cmd")
        # Dừng container trong lúc nén để dữ liệu (database) nhất quán; luôn khởi động lại ở finally
        if cfg.get("stop_during_backup"):
            container.reload()
            if container.status == "running":
                if manage_task_state:
                    update_task(True, "backup", f"Đang tạm dừng {app_name}...", "Dừng container để dữ liệu nhất quán", 18, "running")
                container.stop(timeout=30)
                stopped_by_us = True

        if manage_task_state:
            update_task(True, "backup", f"Đang sao lưu {app_name}...", "Trích xuất cấu hình container_spec.json", 20, "running")

        spec_file = target_dir / "container_spec.json"
        # container_spec chứa biến môi trường (có thể có mật khẩu / token) -> chỉ root đọc
        atomic_write_json(spec_file, attrs)

        use_zstd = settings.get("compression") == "zstd" and shutil.which("zstd")
        archive_path = target_dir / ("appdata.tar.zst" if use_zstd else "appdata.tar.gz")
        backed_up_mounts = []

        if manage_task_state:
            update_task(True, "backup", f"Đang nén dữ liệu {app_name}...", "Đang đóng gói các thư mục AppData", 45, "running")

        if app_name == "homeassistant" and settings.get("ha_auto_clean", True):
            ha_cfg = Path("/DATA/AppData/homeassistant/config")
            if ha_cfg.exists():
                for pat in ["*sync-conflict*", "*.log.1", "*.log.fault", "OZW_Log.txt"]:
                    for junk in ha_cfg.rglob(pat):
                        try:
                            if junk.is_file(): junk.unlink()
                        except Exception: pass
                for pyc in ha_cfg.rglob("__pycache__"):
                    try:
                        if pyc.is_dir(): shutil.rmtree(pyc, ignore_errors=True)
                    except Exception: pass

        tar_state = {"bytes_seen": 0, "files_count": 0}

        def _tar_safe_filter(tarinfo):
            if CANCEL_EVENT.is_set():
                raise TaskCancelledError("Đã hủy tiến trình sao lưu")
            tar_state["bytes_seen"] += getattr(tarinfo, "size", 0)
            tar_state["files_count"] += 1

            if tar_state["bytes_seen"] > limit_bytes:
                raise AppSkippedOversizeError(
                    f"Phát sinh file vượt ngưỡng {max_app_gb} GB khi đang nén (Đã tự động hủy & xóa file tạm)"
                )
            if tar_state["files_count"] % 150 == 0:
                _, _, free_b = shutil.disk_usage(BACKUP_ROOT)
                if free_b < min_free_bytes:
                    raise AppSkippedOversizeError(
                        f"Ổ SSD chạm ngưỡng đầy dưới {min_free_gb} GB khi đang nén (Đã ngắt khẩn cấp)"
                    )
            return tarinfo

        def _safe_add_path(tar_obj, src_path: str, arc_path: str):
            """Đóng gói tar an toàn: Bỏ qua các file log/temp/index-v2/rác xung đột"""
            if os.path.isfile(src_path) or os.path.islink(src_path):
                if not is_ignored_backup_file(os.path.basename(src_path)):
                    try:
                        tar_obj.add(src_path, arcname=arc_path, recursive=False, filter=_tar_safe_filter)
                    except (FileNotFoundError, PermissionError):
                        pass
                return

            for root, dirs, files in os.walk(src_path):
                rel_root = os.path.relpath(root, src_path)
                dirs[:] = [d for d in dirs if d not in EXCLUDED_BACKUP_DIRS and not d.startswith("index-v")
                           and not path_excluded(os.path.normpath(os.path.join(rel_root, d)), excludes)]
                files = [f for f in files if not is_ignored_backup_file(f)
                         and not path_excluded(os.path.normpath(os.path.join(rel_root, f)), excludes)]
                curr_arc = arc_path if rel_root == "." else os.path.join(arc_path, rel_root)
                try:
                    tar_obj.add(root, arcname=curr_arc, recursive=False, filter=_tar_safe_filter)
                except (FileNotFoundError, PermissionError):
                    continue

                for d in dirs:
                    full_d = os.path.join(root, d)
                    if os.path.islink(full_d):
                        try:
                            tar_obj.add(full_d, arcname=os.path.join(curr_arc, d), recursive=False, filter=_tar_safe_filter)
                        except (FileNotFoundError, PermissionError):
                            pass

                for f in files:
                    full_f = os.path.join(root, f)
                    try:
                        tar_obj.add(full_f, arcname=os.path.join(curr_arc, f), recursive=False, filter=_tar_safe_filter)
                    except (FileNotFoundError, PermissionError):
                        pass
        with ArchiveWriter(archive_path, bool(use_zstd)) as tar:
            tar.add(spec_file, arcname="container_spec.json")
            for idx, m in enumerate(mounts):
                if CANCEL_EVENT.is_set():
                    raise TaskCancelledError("Đã hủy tiến trình sao lưu")
                src = m.get("Source", "")
                dst = m.get("Destination", "")
                if should_backup_mount(src, app_name) and os.path.exists(src):
                    arcname = f"mount_{idx}"
                    _safe_add_path(tar, src, arcname)
                    backed_up_mounts.append({
                        "arcname": arcname,
                        "source": src,
                        "destination": dst,
                        "type": m.get("Type", "bind")
                    })

        if stopped_by_us:
            container.start()
            stopped_by_us = False
        if cfg.get("post_cmd"):
            if manage_task_state:
                update_task(True, "backup", f"Đang chạy lệnh sau sao lưu ({app_name})...", cfg["post_cmd"][:80], 62, "running")
            run_app_hook(container, cfg["post_cmd"], "post_cmd")

        final_file = archive_path
        encrypted = False

        if settings.get("encryption_enabled") and settings.get("encryption_password"):
            if manage_task_state:
                update_task(True, "backup", f"Đang mã hóa {app_name}...", "Mã hóa AES-256-GCM", 65, "running")
            enc_path = target_dir / (archive_path.name + ".enc")
            try:
                archive_crypto.encrypt_file(archive_path, enc_path, settings["encryption_password"], _check_cancel)
            except TaskCancelledError:
                raise
            except Exception as ee:
                # Never fall back to an unencrypted archive when encryption is on (it would go to the Cloud)
                raise Exception(f"Mã hóa thất bại, đã hủy bản sao lưu: {str(ee)[:200]}")
            archive_path.unlink()
            final_file = enc_path
            encrypted = True

        checksum = sha256sum(final_file)
        raw_mb = final_file.stat().st_size / (1024 * 1024)
        size_mb = round(raw_mb, 2) if raw_mb >= 0.01 else (0.01 if raw_mb > 0 else 0.0)

        manifest = {
            "app_name": app_name,
            "version_id": ver_id,
            "timestamp_str": now.strftime("%Y-%m-%d %H:%M:%S"),
            "image": attrs.get("Config", {}).get("Image", ""),
            "archive_file": final_file.name,
            "encrypted": encrypted,
            "encryption": "aes-256-gcm" if encrypted else "",
            "compression": "zstd" if use_zstd else "gzip",
            "sha256": checksum,
            "spec_sha256": file_sha256(spec_file),
            "size_mb": size_mb,
            "mounts_map": backed_up_mounts,
            "synced_cloud": False
        }
        # Chữ ký HMAC: khi khôi phục từ Cloud, manifest / container_spec bị sửa sẽ bị từ chối
        manifest["sig"] = SIGNER.sign(manifest)
        atomic_write_json(target_dir / "manifest.json", manifest)

        if settings.get("backup_mode") in ["cloud", "local_cloud"]:
            if manage_task_state:
                update_task(True, "backup", f"Đang tải {app_name} lên Cloud...", f"Đồng bộ gói {size_mb} MB lên Cloud", 80, "running")
            ok, msg = sync_to_cloud(app_name=app_name, version_id=ver_id, update_progress=False)
            if CANCEL_EVENT.is_set():
                raise TaskCancelledError("Đã hủy khi đang tải lên Cloud")
            manifest["synced_cloud"] = bool(ok)
            if ok and (target_dir / "manifest.json").exists():
                atomic_write_json(target_dir / "manifest.json", manifest)
                cache = load_cloud_cache()
                cache[f"{app_name}/{ver_id}"] = manifest
                save_cloud_cache(cache)
                # Re-upload the manifest marked synced_cloud=True. The archive is already in the cloud:
                # a slow cloud (e.g. Google Drive rate limits) here must never fail the backup or
                # delete the local copy, so this step is best effort with its own retries.
                for remote in cloud_remotes(settings):
                    try:
                        r = subprocess.run(
                            ["rclone", "copyto", str(target_dir / "manifest.json"),
                             f"{remote}/apps/{app_name}/{ver_id}/manifest.json",
                             "--contimeout", "15s", "--timeout", "60s", "--retries", "3",
                             "--low-level-retries", "5", *rclone_extra(settings)],
                            capture_output=True, text=True, timeout=180
                        )
                        if r.returncode != 0:
                            print(f"[backup] manifest upload for {app_name}/{ver_id} to {remote} failed: {(r.stderr or '').strip()[:300]}")
                    except subprocess.TimeoutExpired:
                        print(f"[backup] manifest upload for {app_name}/{ver_id} to {remote} timed out (archive is uploaded)")

            if ok and settings.get("backup_mode") == "cloud":
                shutil.rmtree(target_dir, ignore_errors=True)

        if manage_task_state:
            update_task(True, "backup", f"Đang dọn bản cũ ({app_name})...", "Áp dụng chính sách Retention trên SSD & Cloud", 92, "running")
        apply_retention(app_name, settings)
        invalidate_dir_cache()

        if manage_task_state:
            update_task(False, "backup", f"Hoàn tất sao lưu {app_name}!", f"Phiên bản {ver_id} ({size_mb} MB)", 100, "completed")

        return manifest

    except AppSkippedOversizeError as ose:
        shutil.rmtree(target_dir, ignore_errors=True)
        invalidate_dir_cache()
        if manage_task_state:
            update_task(False, "backup", f"Đã bỏ qua {app_name}", str(ose), 100, "error")
        raise
    except TaskCancelledError:
        shutil.rmtree(target_dir, ignore_errors=True)
        invalidate_dir_cache()
        if manage_task_state:
            update_task(False, "backup", "Đã hủy sao lưu", f"Đã dọn dẹp file tạm của {app_name}", 100, "cancelled")
        raise
    except OSError as oe:
        shutil.rmtree(target_dir, ignore_errors=True)
        invalidate_dir_cache()
        if oe.errno == 28:
            msg = f"Ổ SSD bị đầy khi đang nén [{app_name}]. Đã xóa file tạm để giải phóng bộ nhớ!"
            if manage_task_state:
                update_task(False, "backup", "Tràn bộ nhớ SSD", msg, 100, "error")
            raise AppSkippedOversizeError(msg)
        raise
    except Exception:
        shutil.rmtree(target_dir, ignore_errors=True)
        invalidate_dir_cache()
        raise
    finally:
        if stopped_by_us:
            try:
                container.start()
            except Exception as se:
                print(f"[backup] could not restart {app_name}: {se}")

class ArchiveWriter:
    """tar.gz via tarfile, or tar.zst by streaming an uncompressed tar into the zstd binary
    (multi-threaded, smaller and faster than gzip). Same API as tarfile for .add()."""
    def __init__(self, path: Path, zstd: bool):
        self.path, self.zstd, self.proc, self.tar = path, zstd, None, None

    def __enter__(self):
        if self.zstd:
            self.proc = subprocess.Popen(["zstd", "-q", "-T0", "-6", "-f", "-o", str(self.path)],
                                         stdin=subprocess.PIPE, stderr=subprocess.PIPE)
            self.tar = tarfile.open(fileobj=self.proc.stdin, mode="w|")
        else:
            self.tar = tarfile.open(self.path, "w:gz")
        return self.tar

    def __exit__(self, exc_type, exc, tb):
        if not self.proc:
            self.tar.close()
            return False
        try:
            if exc_type is None:
                self.tar.close()
            self.proc.stdin.close()
        except Exception:
            pass
        if exc_type is not None:
            self.proc.kill()
            self.proc.wait()
            return False
        rc = self.proc.wait(timeout=3600)
        if rc != 0:
            raise Exception(f"zstd lỗi: {(self.proc.stderr.read() or b'').decode(errors='replace')[:300]}")
        return False

def open_archive_for_read(archive: Path, workdir: Path):
    """Returns (tarfile, cleanup) for .tar.gz or .tar.zst (decompressed to a temp .tar first)."""
    if archive.name.endswith((".tar.zst", ".zst")):
        if not shutil.which("zstd"):
            raise HTTPException(status_code=400, detail="Thiếu chương trình zstd để giải nén bản sao lưu này")
        tmp_tar = workdir / "decompressed_temp.tar"
        rc, _, err = run_cancellable_cmd(["zstd", "-d", "-q", "-f", "-o", str(tmp_tar), str(archive)], timeout=3600)
        if rc != 0:
            tmp_tar.unlink(missing_ok=True)
            raise HTTPException(status_code=400, detail=f"Giải nén zstd thất bại: {err.strip()[:200]}")
        return tarfile.open(tmp_tar, "r:"), lambda: tmp_tar.unlink(missing_ok=True)
    return tarfile.open(archive, "r:gz"), lambda: None

def restore_tar_filter(member, dest_path):
    """tarfile's "data" filter for the path checks, but it gives the app its files back as they were.

    - Symlinks may point anywhere (absolute or outside): apps keep links like config/tz -> /usr/share/zoneinfo/...
      that only make sense inside their own container. Keeping a link is safe: the link's own path is still
      checked, and every later member's path is resolved with realpath() by the filter, so nothing can be
      written THROUGH a link to a place outside the extract folder.
    - Owner (numeric uid / gid) and permission bits are kept: the "data" filter drops both, so restored files
      belonged to root and folders got default modes (a database running as its own user, or PostgreSQL that
      wants 0700, could no longer start).
    - Devices / FIFOs are skipped instead of failing the whole restore."""
    if member.ischr() or member.isblk() or member.isfifo():
        return None
    probe = member.replace(linkname="placeholder", deep=False) if member.issym() else member
    checked = tarfile.data_filter(probe, dest_path)
    if checked is None:
        return None
    return checked.replace(linkname=member.linkname, mode=member.mode & 0o7777, uid=member.uid, gid=member.gid,
                           uname=member.uname, gname=member.gname, deep=False)

def copy_owner(src_root: Path, dst_root: Path):
    """shutil.copytree / copy2 keep modes and times but not the owner: copy uid / gid (also of symlinks)."""
    def own(s, d):
        try:
            st = os.lstat(s)
            os.lchown(d, st.st_uid, st.st_gid)
        except OSError:
            pass
    own(src_root, dst_root)
    if src_root.is_dir() and not src_root.is_symlink():
        for root, dirs, files in os.walk(src_root):
            rel = os.path.relpath(root, src_root)
            for n in dirs + files:
                own(os.path.join(root, n), os.path.join(dst_root, rel, n))

def _check_cancel():
    if CANCEL_EVENT.is_set():
        raise TaskCancelledError("Đã hủy tiến trình theo yêu cầu người dùng")

def decrypt_archive(src: Path, dst: Path, pwd: str):
    """AES-256-GCM (CBMENC1, new backups) or the openssl AES-256-CBC format of older backups.
    Raises archive_crypto.DecryptError ("wrong password" / "file damaged or modified")."""
    if archive_crypto.is_gcm_file(src):
        archive_crypto.decrypt_file(src, dst, pwd, _check_cancel)
        return
    rc, _, _ = run_cancellable_cmd(["openssl", "enc", "-d", "-aes-256-cbc", "-pbkdf2", "-in", str(src), "-out", str(dst),
                                    "-pass", "env:CBM_ENC_PASS"], timeout=3600, extra_env={"CBM_ENC_PASS": pwd})
    if rc != 0:
        raise archive_crypto.DecryptError("wrong password")

def run_app_hook(container, cmd: str, label: str):
    """Runs a user command inside the app's own container (sh -c), max 15 min, fails the backup on exit != 0."""
    container.reload()
    if container.status != "running":
        raise Exception(f"{label}: container không chạy nên không thể chạy lệnh")
    box = {}
    def _run():
        try:
            box["r"] = container.exec_run(["sh", "-c", cmd], demux=False)
        except Exception as e:
            box["e"] = e
    th = threading.Thread(target=_run, daemon=True)
    th.start()
    th.join(900)
    if th.is_alive():
        raise Exception(f"{label}: quá 15 phút chưa xong")
    if "e" in box:
        raise Exception(f"{label}: {box['e']}")
    r = box.get("r")
    if r is None or r.exit_code != 0:
        out = (r.output or b"").decode(errors="replace")[-300:] if r is not None else ""
        raise Exception(f"{label} lỗi (exit {getattr(r, 'exit_code', '?')}): {out}")

def notify_event(level: str, title_key: str, message: str, event: str, extra: dict | None = None):
    """Sends a notification in the background when the user's rule allows it (never blocks a task)."""
    try:
        st = load_settings()
        if notify_should(st, level):
            threading.Thread(target=notify_send, args=(st, nt(st, title_key), message, level, event, extra), daemon=True).start()
    except Exception as e:
        print(f"[notify] {e}")

def run_backup_task(app_name, is_scheduled: bool = False):
    """Chạy sao lưu, ghi Báo cáo (cho Admin) + Lịch sử hoạt động, gửi thông báo."""
    started = time.time()
    now_str = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    report_id = datetime.now().strftime("%Y%m%d_%H%M%S")
    succeeded_list = []
    skipped_list = []
    trigger_label = "Sao lưu"
    final_status = "error"
    update_task(True, "backup", "Đang chuẩn bị...", "", 5, "running")

    try:
        if isinstance(app_name, list):
            target_names = [a for a in app_name if a]
            trigger_label = "Sao lưu thủ công (Nhóm mục đã chọn)"
        elif app_name in ("ALL", "AUTO"):
            containers = discover_containers()
            if app_name == "AUTO":
                trigger_label = "Sao lưu tự động theo lịch trình (Auto Cron)"
                st = load_settings()
                excluded = set(st.get("excluded_auto_apps", []))
                for ex_name in sorted(excluded):
                    if any(c["name"] == ex_name for c in containers):
                        skipped_list.append({
                            "app_name": ex_name,
                            "reason": "Đã tắt trong danh sách sao lưu tự động (Excluded)",
                            "type": "excluded"
                        })
                if st.get("ha_schedule_enabled"):
                    excluded.add("homeassistant")
                containers = [c for c in containers if c["name"] not in excluded]
            else:
                trigger_label = "Sao lưu tất cả ứng dụng (Backup All)"
            target_names = [c["name"] for c in containers]
        else:
            trigger_label = f"Sao lưu tự động ({app_name})" if is_scheduled else f"Sao lưu thủ công ({app_name})"
            target_names = [app_name]

        single = not isinstance(app_name, list) and app_name not in ("ALL", "AUTO")
        total = len(target_names)
        for idx, name in enumerate(target_names, start=1):
            if CANCEL_EVENT.is_set():
                raise TaskCancelledError("Đã hủy sao lưu hàng loạt")
            if not single:
                pct = int(((idx - 1) / max(total, 1)) * 85) + 5
                update_task(True, "backup", f"Đang sao lưu ({idx}/{total}): {name}", "Kiểm tra dung lượng & đóng gói...", pct, "running")
            try:
                mf = backup_single_app(name, manage_task_state=single)
                succeeded_list.append({
                    "app_name": name,
                    "size_mb": mf.get("size_mb", 0),
                    "version_id": mf.get("version_id", ""),
                    "synced_cloud": mf.get("synced_cloud", False)
                })
            except AppSkippedOversizeError as ose:
                print(f"[SKIP OVERSIZE] {name}: {ose}")
                skipped_list.append({"app_name": name, "reason": str(ose), "type": "oversize"})
            except TaskCancelledError:
                raise
            except Exception as ex:
                if CANCEL_EVENT.is_set():
                    raise TaskCancelledError("Đã hủy sao lưu hàng loạt")
                detail = ex.detail if isinstance(ex, HTTPException) else str(ex)
                print(f"[ERROR APP] {name}: {detail}")
                skipped_list.append({"app_name": name, "reason": f"Lỗi thực thi: {detail}", "type": "error"})
                if single:
                    update_task(False, "backup", f"Lỗi sao lưu {name}", detail, 100, "error")

        warn_skips = [s for s in skipped_list if s.get("type") in ("oversize", "error")]
        if warn_skips:
            short_names = ", ".join([s["app_name"] for s in warn_skips])
            detail_msg = f"Đã lưu {len(succeeded_list)}/{total} app. Bỏ qua: {short_names}"
        else:
            detail_msg = f"Hoàn tất {len(succeeded_list)}/{total} ứng dụng"
        final_status = "success" if not warn_skips else ("warning" if succeeded_list else "error")

        save_last_report({
            "report_id": report_id,
            "timestamp": now_str,
            "trigger_type": trigger_label,
            "unread_by_admin": is_scheduled or bool(warn_skips) or not single,
            "has_warnings": len(warn_skips) > 0,
            "succeeded": succeeded_list,
            "skipped": skipped_list
        })
        if not single or TASK_STATE.get("status") == "running" or TASK_STATE.get("active"):
            update_task(False, "backup", "Đã hoàn tất phiên sao lưu!", detail_msg, 100,
                        "completed" if final_status != "error" else "error")
    except TaskCancelledError as ce:
        final_status = "cancelled"
        detail_msg = str(ce)
        update_task(False, "backup", "Đã hủy sao lưu", str(ce), 100, "cancelled")
    except Exception as e:
        final_status = "error"
        detail_msg = str(e)
        update_task(False, "backup", "Lỗi trong quá trình sao lưu", str(e), 100, "error")

    items = [{"app": x["app_name"], "ok": True, "size_mb": x.get("size_mb", 0), "version": x.get("version_id", ""),
              "cloud": bool(x.get("synced_cloud"))} for x in succeeded_list]
    items += [{"app": x["app_name"], "ok": False, "reason": x.get("reason", ""), "type": x.get("type", "")} for x in skipped_list]
    total_mb = sum(float(x.get("size_mb") or 0) for x in succeeded_list)
    HISTORY.add("backup", final_status, trigger_label, started, detail_msg, "schedule" if is_scheduled else "manual", items, total_mb)
    if final_status != "cancelled":
        lines = [f"{nt(load_settings(), 'saved')}: {len(succeeded_list)} ({round(total_mb, 1)} MB)"]
        bad = [x for x in skipped_list if x.get("type") in ("oversize", "error")]
        if bad:
            lines.append(f"{nt(load_settings(), 'skipped')}: " + "; ".join(f"{x['app_name']} — {x['reason'][:120]}" for x in bad[:10]))
        level = {"success": "ok", "warning": "warn"}.get(final_status, "error")
        key = {"ok": "backup_ok", "warn": "backup_warn"}.get(level, "backup_fail")
        notify_event(level, key, "\n".join(lines) if final_status != "error" or bad else detail_msg, "backup",
                     {"status": final_status, "items": items[:50]})

# ================= RESTORE CORE =================
def recreate_container_from_spec(client, app_name: str, spec: dict):
    cfg = spec.get("Config", {})
    host_cfg = spec.get("HostConfig", {})
    image_name = cfg.get("Image")

    net_mode = host_cfg.get("NetworkMode", "bridge")
    if net_mode not in ["bridge", "host", "none", "default"] and not net_mode.startswith("container:"):
        existing_nets = [n.name for n in client.networks.list()]
        if net_mode not in existing_nets:
            client.networks.create(net_mode, driver="bridge")

    try:
        client.images.get(image_name)
    except docker.errors.ImageNotFound:
        client.images.pull(image_name)

    clean_host_cfg = {
        "Binds": host_cfg.get("Binds"),
        "PortBindings": host_cfg.get("PortBindings"),
        "RestartPolicy": host_cfg.get("RestartPolicy"),
        "NetworkMode": net_mode,
        "Devices": host_cfg.get("Devices"),
        "Privileged": host_cfg.get("Privileged", False),
        "CapAdd": host_cfg.get("CapAdd"),
        "CapDrop": host_cfg.get("CapDrop"),
        "ExtraHosts": host_cfg.get("ExtraHosts"),
    }
    clean_host_cfg = {k: v for k, v in clean_host_cfg.items() if v is not None}
    exposed_ports = list(cfg.get("ExposedPorts", {}).keys()) if cfg.get("ExposedPorts") else None

    res = client.api.create_container(
        image=image_name,
        name=app_name,
        hostname=cfg.get("Hostname"),
        user=cfg.get("User"),
        command=cfg.get("Cmd"),
        entrypoint=cfg.get("Entrypoint"),
        environment=cfg.get("Env"),
        labels=cfg.get("Labels"),
        ports=exposed_ports,
        working_dir=cfg.get("WorkingDir"),
        host_config=clean_host_cfg,
        detach=True
    )
    client.api.start(res["Id"])

class UnverifiedBackupError(Exception):
    pass

def restore_single_app(app_name: str, version_id: str, source: str = "ssd", recreate_container: bool = False,
                       allow_unverified: bool = False) -> dict:
    validate_safe_segment(app_name)
    validate_safe_segment(version_id)
    restore_state: dict = {}
    try:
        ver_dir = APPS_BACKUP_DIR / app_name / version_id
        settings = load_settings()

        if source == "cloud" or not (ver_dir / "manifest.json").exists():
            remotes = cloud_remotes(settings)
            if not remotes:
                raise HTTPException(status_code=400, detail="Chưa cấu hình Rclone Remote để tải từ Cloud")
            ver_dir.mkdir(parents=True, exist_ok=True)
            err = ""
            for i, rem in enumerate(remotes):
                label = "Cloud" if i == 0 else "Cloud phụ"
                update_task(True, "restore", f"Đang tải [{app_name}] từ {label}...", f"Tải phiên bản {version_id} về SSD", 25, "running")
                cmd = ["rclone", "copy", f"{rem}/apps/{app_name}/{version_id}", str(ver_dir), "--transfers", "4", *rclone_extra(settings)]
                rc, _, err = run_cancellable_cmd(cmd, timeout=3600)
                if rc == 0 and (ver_dir / "manifest.json").exists():
                    break
            else:
                raise HTTPException(status_code=400, detail=f"Không thể tải từ Cloud: {err.strip()}")

        manifest_file = ver_dir / "manifest.json"
        spec_file = ver_dir / "container_spec.json"

        if not manifest_file.exists() or not spec_file.exists():
            raise HTTPException(status_code=404, detail="Không tìm thấy gói backup trên cả SSD và Cloud")

        manifest = json.loads(manifest_file.read_text())
        try:
            check_manifest_shape(manifest, app_name, version_id)
        except ValidationError as ve:
            raise HTTPException(status_code=400, detail=f"Gói sao lưu không hợp lệ: {ve}")
        spec = json.loads(spec_file.read_text())

        # Xác thực nguồn gốc: manifest có chữ ký phải đúng chữ ký + khớp mã băm container_spec.json.
        # Bản cũ chưa có chữ ký: chỉ khôi phục khi người dùng xác nhận (allow_unverified).
        signed = isinstance(manifest.get("sig"), str)
        if signed:
            if not SIGNER.verify(manifest) or file_sha256(spec_file) != manifest.get("spec_sha256"):
                raise HTTPException(status_code=400, detail="Chữ ký gói sao lưu không hợp lệ: gói có thể đã bị sửa đổi. Đã từ chối khôi phục!")
        elif not allow_unverified:
            raise UnverifiedBackupError("Bản sao lưu này chưa có chữ ký xác thực (tạo bởi phiên bản cũ). Hãy xác nhận để khôi phục.")

        archive_file = ver_dir / manifest["archive_file"]
        if not archive_file.exists():
            raise HTTPException(status_code=404, detail="File dữ liệu nén không tồn tại")

        update_task(True, "restore", f"Kiểm tra toàn vẹn [{app_name}]...", "Xác thực mã băm SHA-256", 50, "running")
        current_hash = sha256sum(archive_file)
        if current_hash != manifest.get("sha256"):
            raise HTTPException(status_code=400, detail="Lỗi toàn vẹn dữ liệu: Mã SHA-256 không khớp!")

        # Chỉ ghi vào thư mục được phép (RESTORE_ROOTS, mặc định /DATA & Docker volumes)
        # Every mount is checked; all refused paths are listed at once (nothing is written when one is refused)
        refused = [m.get("source", "") for m in manifest.get("mounts_map", [])
                   if should_backup_mount(m.get("source", ""), app_name) and not safe_restore_target(m.get("source", ""), BACKUP_ROOT)]
        if refused:
            raise HTTPException(status_code=400, detail="Đường dẫn khôi phục không được phép: " + ", ".join(refused[:10])
                                + f" — chỉ ghi được vào RESTORE_ROOTS ({', '.join(restore_roots())}); thêm thư mục đó"
                                " vào RESTORE_ROOTS và gắn (mount) nó vào container Backup Manager nếu đúng là của app này")

        tar_to_extract = archive_file

        if manifest.get("encrypted"):
            pwd = settings.get("encryption_password", "")
            if not pwd:
                raise HTTPException(status_code=400, detail="Bản sao lưu này được mã hóa. Hãy nhập mật khẩu ở tab Cài đặt!")
            gcm = archive_crypto.is_gcm_file(archive_file)
            update_task(True, "restore", f"Đang giải mã [{app_name}]...", "Giải mã AES-256-GCM" if gcm else "Giải mã AES-256-CBC", 65, "running")
            dec_path = ver_dir / ("decrypted_temp.tar.zst" if ".tar.zst" in archive_file.name else "decrypted_temp.tar.gz")
            restore_state["plain"] = dec_path
            try:
                decrypt_archive(archive_file, dec_path, pwd)
            except archive_crypto.DecryptError as de:
                raise HTTPException(status_code=400, detail="Giải mã thất bại: Sai mật khẩu!" if str(de) == "wrong password"
                                    else "Giải mã thất bại: gói sao lưu bị hỏng hoặc bị sửa đổi")
            tar_to_extract = dec_path

        update_task(True, "restore", f"Đang bung dữ liệu [{app_name}]...", "Tạm dừng container và khôi phục AppData", 80, "running")
        client = get_docker_client()
        existing_container = None
        try:
            existing_container = client.containers.get(app_name)
            if existing_container.status == "running":
                existing_container.stop(timeout=15)
                restore_state["stopped"] = existing_container
        except docker.errors.NotFound:
            pass

        temp_extract = ver_dir / "extract_tmp"
        shutil.rmtree(temp_extract, ignore_errors=True)
        temp_extract.mkdir(parents=True, exist_ok=True)

        cleanup = lambda: None  # noqa: E731
        try:
            tar, cleanup = open_archive_for_read(tar_to_extract, ver_dir)
            with tar:
                tar.extractall(path=temp_extract, filter=restore_tar_filter, numeric_owner=True)

            for m_info in manifest.get("mounts_map", []):
                if not should_backup_mount(m_info.get("source", ""), app_name):
                    continue
                if not safe_restore_target(m_info.get("source", ""), BACKUP_ROOT):
                    continue
                arc_path = temp_extract / m_info["arcname"]
                dest_src = Path(m_info["source"])
                if arc_path.exists():
                    dest_src.parent.mkdir(parents=True, exist_ok=True)
                    if os.path.isdir(arc_path):
                        if dest_src.is_symlink():
                            dest_src.unlink()
                        elif dest_src.exists():
                            shutil.rmtree(dest_src, ignore_errors=True)
                        if os.path.lexists(dest_src):
                            # never copy into leftovers: a symlink left inside could redirect the copy
                            raise Exception(f"Không xoá hết được dữ liệu cũ ở {dest_src} (đang bị khoá?)")
                        shutil.copytree(arc_path, dest_src, symlinks=True, dirs_exist_ok=True)
                    else:
                        if dest_src.is_symlink():
                            dest_src.unlink()
                        shutil.copy2(arc_path, dest_src, follow_symlinks=False)
                    copy_owner(arc_path, dest_src)
        finally:
            cleanup()
            shutil.rmtree(temp_extract, ignore_errors=True)
            if manifest.get("encrypted") and tar_to_extract.exists():
                tar_to_extract.unlink()

        invalidate_dir_cache()
        src_label = "Cloud" if source == "cloud" else "SSD"
        if existing_container and not recreate_container:
            existing_container.start()
            restore_state.pop("stopped", None)
            msg = f"Đã phục hồi [{app_name}] từ {src_label} (bản {version_id}) thành công!"
            update_task(False, "restore", "Khôi phục hoàn tất!", msg, 100, "completed")
            return {"status": "success", "message": msg}

        if existing_container:
            restore_state.pop("stopped", None)
            existing_container.remove(force=True)

        recreate_container_from_spec(client, app_name, spec)
        msg = f"Đã tái tạo & phục hồi [{app_name}] từ {src_label} (bản {version_id}) thành công!"
        update_task(False, "restore", "Khôi phục hoàn tất!", msg, 100, "completed")
        return {"status": "success", "message": msg}

    except UnverifiedBackupError as ue:
        update_task(False, "restore", "Cần xác nhận khôi phục", str(ue), 100, "needs_confirm")
        raise HTTPException(status_code=409, detail=str(ue))
    except TaskCancelledError as ce:
        update_task(False, "restore", "Đã hủy khôi phục", str(ce), 100, "cancelled")
        raise HTTPException(status_code=400, detail=str(ce))
    except HTTPException as he:
        update_task(False, "restore", "Lỗi khôi phục", he.detail, 100, "error")
        raise
    except Exception as e:
        update_task(False, "restore", "Lỗi khôi phục", str(e), 100, "error")
        raise HTTPException(status_code=400, detail=f"Lỗi khi khôi phục {app_name}: {str(e)}")
    finally:
        _restore_cleanup(app_name, restore_state)

def _restore_cleanup(app_name: str, state: dict):
    """After a restore (also a failed one): no decrypted copy left on disk, and an app we stopped runs again."""
    plain = state.get("plain")
    if plain is not None:
        try:
            plain.unlink(missing_ok=True)
        except OSError as e:
            print(f"[restore] could not remove {plain}: {e}")
    stopped = state.get("stopped")
    if stopped is not None:
        try:
            stopped.start()
            print(f"[restore] restarted {app_name} after a failed restore")
        except Exception as e:
            print(f"[restore] could not restart {app_name}: {e}")

def restore_job(app_name: str, version_id: str, source: str, recreate: bool, allow_unverified: bool):
    started = time.time()
    label = f"Khôi phục {app_name} ({version_id}) từ {'Cloud' if source == 'cloud' else 'SSD'}"
    try:
        res = restore_single_app(app_name, version_id, source, recreate, allow_unverified)
        HISTORY.add("restore", "success", label, started, res.get("message", ""), "manual",
                    [{"app": app_name, "ok": True, "version": version_id}])
        notify_event("ok", "restore_ok", res.get("message", label), "restore", {"app": app_name, "version": version_id})
    except HTTPException as he:
        status = "needs_confirm" if he.status_code == 409 else ("cancelled" if TASK_STATE.get("status") == "cancelled" else "error")
        HISTORY.add("restore", status, label, started, str(he.detail), "manual",
                    [{"app": app_name, "ok": False, "version": version_id, "reason": str(he.detail)}])
        if status == "error":
            notify_event("error", "restore_fail", f"{label}: {he.detail}", "restore", {"app": app_name, "version": version_id})

def cloud_sync_job(app_name: str):
    started = time.time()
    ok, msg = sync_to_cloud(app_name=app_name, update_progress=True)
    status = "success" if ok else ("cancelled" if TASK_STATE.get("status") == "cancelled" else "error")
    HISTORY.add("cloud_sync", status, f"Đẩy lên Cloud ({'tất cả' if app_name == 'ALL' else app_name})", started, msg, "manual")
    if status == "error":
        notify_event("error", "backup_fail", f"Cloud: {msg[:300]}", "cloud_sync")

def cloud_pull_job(app_name: str):
    started = time.time()
    pull_from_cloud_worker(app_name)
    st = TASK_STATE.get("status")
    HISTORY.add("cloud_pull", {"completed": "success", "cancelled": "cancelled"}.get(st, "error"),
                f"Tải từ Cloud ({'tất cả' if app_name == 'ALL' else app_name})", started, TASK_STATE.get("detail", ""), "manual")

# ================= VERIFY (kiểm tra bản sao lưu định kỳ) =================
def _test_read_archive(archive: Path, manifest: dict, settings: dict, workdir: Path) -> str:
    """Reads the whole archive (decrypt + decompress) without writing files. Returns "" or an error."""
    tmp_files = []
    try:
        path = archive
        if manifest.get("encrypted"):
            pwd = settings.get("encryption_password", "")
            if not pwd:
                return "encrypted, no password set"
            dec = workdir / (".verify_dec" + (".tar.zst" if ".tar.zst" in archive.name else ".tar.gz"))
            tmp_files.append(dec)
            try:
                decrypt_archive(archive, dec, pwd)
            except archive_crypto.DecryptError as de:
                return "decrypt failed (wrong password?)" if str(de) == "wrong password" else "decrypt failed (damaged or modified)"
            path = dec
        if ".tar.zst" in path.name:
            if not shutil.which("zstd"):
                return "zstd not installed"
            proc = subprocess.Popen(["zstd", "-d", "-q", "-c", str(path)], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            tar = tarfile.open(fileobj=proc.stdout, mode="r|")
        else:
            proc, tar = None, tarfile.open(path, "r|gz")
        names = set()
        with tar:
            for m in tar:
                if CANCEL_EVENT.is_set():
                    raise TaskCancelledError("Đã hủy kiểm tra")
                names.add(m.name.split("/", 1)[0])
                if m.isfile():
                    f = tar.extractfile(m)
                    while f and f.read(1024 * 1024):
                        pass
        if proc:
            if proc.wait(timeout=600) != 0:
                return "zstd stream error"
        missing = [x["arcname"] for x in manifest.get("mounts_map", []) if x.get("arcname") not in names]
        if missing:
            return "missing in archive: " + ", ".join(missing[:5])
        return ""
    except TaskCancelledError:
        raise
    except Exception as e:
        return f"archive unreadable: {str(e)[:200]}"
    finally:
        for f in tmp_files:
            f.unlink(missing_ok=True)

def _cloud_file_index(remote: str) -> dict | None:
    """{ "app/ver/file": size } for every file under <remote>/apps, or None when the remote can't be listed."""
    try:
        res = subprocess.run(["rclone", "lsjson", "-R", "--files-only", "--no-mimetype", "--no-modtime", f"{remote}/apps",
                              "--contimeout", "15s", "--timeout", "60s"], capture_output=True, text=True, timeout=300)
        if res.returncode != 0:
            return None
        return {e["Path"]: int(e.get("Size", -1)) for e in json.loads(res.stdout or "[]") if isinstance(e, dict) and "Path" in e}
    except Exception:
        return None

def verify_backups(trigger: str = "manual"):
    started = time.time()
    settings = load_settings()
    update_task(True, "verify", "Đang kiểm tra bản sao lưu...", "Đọc danh sách bản lưu", 3, "running")
    items, problems = [], 0
    try:
        snaps = get_merged_backups()
        latest_seen = set()
        ssd = [b for b in snaps if b.get("on_ssd")]
        for i, b in enumerate(ssd, start=1):
            if CANCEL_EVENT.is_set():
                raise TaskCancelledError("Đã hủy kiểm tra")
            app_n, ver = b.get("app_name"), b.get("version_id")
            update_task(True, "verify", f"Kiểm tra ({i}/{len(ssd)}): {app_n}", ver, 5 + int(i / max(len(ssd), 1) * 70), "running")
            d = APPS_BACKUP_DIR / app_n / ver
            issues, notes = [], []
            try:
                mf = json.loads((d / "manifest.json").read_text())
                check_manifest_shape(mf, app_n, ver)
                if isinstance(mf.get("sig"), str):
                    if not SIGNER.verify(mf) or file_sha256(d / "container_spec.json") != mf.get("spec_sha256"):
                        issues.append("signature mismatch")
                else:
                    notes.append("unsigned (older version)")
                arc = d / mf["archive_file"]
                if not arc.exists():
                    issues.append("archive missing")
                elif sha256sum(arc) != mf.get("sha256"):
                    issues.append("sha256 mismatch")
                elif settings.get("verify_extract", True) and app_n not in latest_seen:
                    update_task(True, "verify", f"Thử giải nén: {app_n}", ver, TASK_STATE.get("progress", 50), "running")
                    err = _test_read_archive(arc, mf, settings, d)
                    if err:
                        issues.append(err)
                    else:
                        notes.append("test read OK")
                latest_seen.add(app_n)
            except TaskCancelledError:
                raise
            except Exception as e:
                issues.append(str(e)[:200])
            problems += bool(issues)
            items.append({"app": app_n, "version": ver, "where": "ssd", "ok": not issues, "issues": issues, "notes": notes})

        if settings.get("verify_cloud", True) and get_rclone_remotes():
            for ri, remote in enumerate(cloud_remotes(settings)):
                label = "cloud" if ri == 0 else "cloud2"
                update_task(True, "verify", f"Kiểm tra {'Cloud' if ri == 0 else 'Cloud phụ'}...", remote, 80 + ri * 8, "running")
                idx = _cloud_file_index(remote)
                if idx is None:
                    problems += 1
                    items.append({"app": "*", "version": "", "where": label, "ok": False, "issues": [f"cannot list {remote}"], "notes": []})
                    continue
                versions = sorted({"/".join(k.split("/")[:2]) for k in idx if k.count("/") >= 2})
                for key in versions:
                    app_n, ver = key.split("/")
                    if not (is_safe_name(app_n) and is_safe_name(ver)):
                        continue
                    files = {k.split("/", 2)[2]: v for k, v in idx.items() if k.startswith(key + "/")}
                    issues = []
                    arch = [f for f in files if f.startswith("appdata.tar")]
                    if "manifest.json" not in files:
                        issues.append("manifest missing")
                    if not arch:
                        issues.append("archive missing")
                    local = APPS_BACKUP_DIR / app_n / ver
                    for f in arch:
                        lf = local / f
                        if lf.exists() and lf.stat().st_size != files[f]:
                            issues.append(f"size differs from SSD ({f})")
                    problems += bool(issues)
                    items.append({"app": app_n, "version": ver, "where": label, "ok": not issues, "issues": issues, "notes": []})

        status = "success" if not problems else "error"
        summary = f"{len(items)} kiểm tra, {problems} lỗi" if items else "Chưa có bản sao lưu nào"
        report = {"at": int(time.time()), "status": status, "checked": len(items), "problems": problems,
                  "trigger": trigger, "items": items[:500]}
        atomic_write_json(VERIFY_REPORT_FILE, report)
        HISTORY.add("verify", status, "Kiểm tra bản sao lưu", started, summary, trigger,
                    [x for x in items if not x["ok"]][:100])
        update_task(False, "verify", "Kiểm tra hoàn tất" if not problems else "Kiểm tra: có lỗi", summary, 100,
                    "completed" if not problems else "error")
        bad = [f"{x['app']} {x['version']} ({x['where']}): {', '.join(x['issues'])}" for x in items if not x["ok"]]
        notify_event("ok" if not problems else "error", "verify_ok" if not problems else "verify_fail",
                     summary + ("\n" + "\n".join(bad[:15]) if bad else ""), "verify", {"problems": problems})
    except TaskCancelledError as ce:
        HISTORY.add("verify", "cancelled", "Kiểm tra bản sao lưu", started, str(ce), trigger)
        update_task(False, "verify", "Đã hủy kiểm tra", str(ce), 100, "cancelled")
    except Exception as e:
        HISTORY.add("verify", "error", "Kiểm tra bản sao lưu", started, str(e), trigger)
        update_task(False, "verify", "Lỗi kiểm tra", str(e), 100, "error")

def load_verify_report() -> dict:
    try:
        return json.loads(VERIFY_REPORT_FILE.read_text())
    except Exception:
        return {}

scheduler = BackgroundScheduler()
scheduler.start()

def scheduled_backup_all():
    if claim_task("backup", "Đang chuẩn bị..."):
        run_backup_task("AUTO", is_scheduled=True)

def scheduled_backup_ha():
    if claim_task("backup", "Đang chuẩn bị..."):
        run_backup_task("homeassistant", is_scheduled=True)

def scheduled_verify():
    if claim_task("verify", "Đang kiểm tra bản sao lưu...", "Đang chuẩn bị...", 2):
        verify_backups("schedule")

def reload_scheduler():
    scheduler.remove_all_jobs()
    settings = load_settings()
    if settings.get("schedule_enabled") and settings.get("schedule"):
        try:
            scheduler.add_job(
                scheduled_backup_all,
                cron_trigger(settings["schedule"]),
                id="auto_backup_all",
                replace_existing=True
            )
        except Exception as e:
            print(f"Lỗi cấu hình Cron: {e}")
    if settings.get("ha_schedule_enabled") and settings.get("ha_schedule"):
        try:
            scheduler.add_job(
                scheduled_backup_ha,
                cron_trigger(settings["ha_schedule"]),
                id="auto_backup_ha",
                replace_existing=True
            )
        except Exception as e:
            print(f"Lỗi cấu hình Cron HA: {e}")
    if settings.get("verify_enabled") and settings.get("verify_schedule"):
        try:
            scheduler.add_job(scheduled_verify, cron_trigger(settings["verify_schedule"]),
                              id="verify", replace_existing=True)
        except Exception as e:
            print(f"Lỗi cấu hình Cron kiểm tra: {e}")

def schedule_next() -> dict:
    out = {}
    for job in scheduler.get_jobs():
        nrt = getattr(job, "next_run_time", None)
        if nrt:
            out[job.id] = nrt.strftime("%Y-%m-%d %H:%M:%S")
    return out

reload_scheduler()
threading.Thread(target=enforce_all_retentions, daemon=True).start()

def _on_auth_event(kind: str, ip: str, info: dict):
    """Access guard -> Settings -> History (kind "security") and, for a block, a notification."""
    reason = info.get("reason", "")
    if kind == "ip_blocked":
        HISTORY.add("security", "error", f"ip_blocked {ip}", time.time(), reason, "auto",
                    [{"app": ip, "ok": False, "reason": reason}])
        notify_event("error", "ip_blocked", f"IP {ip} ({reason})", "ip_blocked", {"ip": ip, "reason": reason})
    elif kind == "ip_locked":
        HISTORY.add("security", "partial", f"ip_locked {ip}", time.time(), reason, "auto",
                    [{"app": ip, "ok": False, "reason": reason}])

AUTH.on_event = _on_auth_event

# ================= API ENDPOINTS =================
# Hợp đồng API (để port sang Go): docs/API.md
@app.get("/api/health")
def api_health():
    return {"status": "ok"}

# Cache busting: every "static/..." link in the pages gets ?v=<hash of the web files>, so an update never
# runs new HTML with JS / CSS the browser (Safari) kept from the previous version. Versioned files are
# cached for a year; anything else under /static is revalidated (no-cache).
def _asset_version() -> str:
    h = hashlib.sha1(APP_VERSION.encode())
    try:
        for f in sorted(WEB_ROOT.rglob("*")):
            if f.is_file():
                st = f.stat()
                h.update(f"{f.relative_to(WEB_ROOT)}:{st.st_size}:{int(st.st_mtime)}".encode())
    except OSError:
        pass
    return h.hexdigest()[:10]

ASSET_VER = _asset_version()
_STATIC_REF = re.compile(r'((?:src|href)=")(static/[^"?#]+)(")')
_PAGE_CACHE: dict = {}

def _page(name: str):
    f = WEB_ROOT / name
    if not f.is_file():
        raise HTTPException(status_code=500, detail=f"Web UI chưa được build ({name}). Chạy: cd web && npm ci && npm run build")
    st = f.stat()
    key = (name, st.st_mtime_ns, st.st_size)
    html = _PAGE_CACHE.get(key)
    if html is None:
        html = _STATIC_REF.sub(lambda m: f"{m.group(1)}{m.group(2)}?v={ASSET_VER}{m.group(3)}", f.read_text(encoding="utf-8"))
        _PAGE_CACHE.clear(); _PAGE_CACHE[key] = html
    return HTMLResponse(html, headers={"Cache-Control": "no-cache"})

@app.get("/login")
async def login_page(request: Request):
    if AUTH.mode() == "disabled" or getattr(request.state, "sid", ""):
        return RedirectResponse(url="/", status_code=302)
    return _page("login.html")

@app.get("/")
async def index():
    return _page("index.html")

@app.get("/settings")
async def settings_page():
    return _page("settings.html")

@app.get("/manifest.json")
def web_manifest():
    return JSONResponse({
        "name": "Backup Manager", "short_name": "Backup", "start_url": "./", "scope": "./", "display": "standalone",
        "background_color": "#090f1d", "theme_color": "#090f1d",
        "icons": [{"src": "static/icon.png", "sizes": "512x512", "type": "image/png"}],
    })

@app.get("/api/auth/status")
def api_auth_status(request: Request):
    mode = AUTH.mode()
    return {
        "mode": mode,                       # disabled | env | stored | setup
        "setup_required": mode == "setup",
        "logged_in": bool(getattr(request.state, "sid", "")),
        "blocked": AUTH.lock_state(_client_ip(request)) == "blocked",
        "totp": AUTH.totp_enabled(),
        "can_change_password": mode == "stored",
        "version": APP_VERSION,
    }

class LoginRequest(BaseModel):
    username: str
    password: str
    remember: bool = True
    code: str = ""

def _is_https(request: Request) -> bool:
    return (
        request.headers.get("x-forwarded-proto", "").lower() == "https"
        or "https" in request.headers.get("cf-visitor", "").lower()
        or request.url.scheme == "https"
    )

def _session_response(request: Request, remember: bool) -> JSONResponse:
    ttl = 30 * 86400 if remember else 86400
    resp = JSONResponse({"ok": True})
    token = AUTH.create_session(ttl, _client_ip(request), request.headers.get("user-agent", ""))
    resp.set_cookie(key=SESSION_COOKIE, value=token, max_age=ttl, path=_cookie_path(request),
                    httponly=True, samesite="lax", secure=_is_https(request))
    return resp

@app.post("/api/login")
async def api_login(req: LoginRequest, request: Request):
    if AUTH.mode() in ("disabled",):
        return {"ok": True}
    if AUTH.mode() == "setup":
        raise HTTPException(status_code=409, detail="setup_required")
    ip = AUTH.client_ip(request.client.host if request.client else "", request.headers)
    _check_lock(ip)
    ok = await asyncio.to_thread(AUTH.check_password, req.username[:128], req.password[:512])
    if not ok:
        AUTH.record_fail(ip, "login")
        print(f"[auth] failed login from {ip}")
        await asyncio.sleep(0.5)  # không chặn event loop
        raise HTTPException(status_code=401, detail="Sai tên đăng nhập hoặc mật khẩu")
    # Two-factor: password is right, now the 6-digit code (or a recovery code) is required
    if AUTH.totp_enabled():
        if not req.code.strip():
            raise HTTPException(status_code=401, detail="totp_required")
        if not await asyncio.to_thread(AUTH.totp_verify, req.code[:20]):
            AUTH.record_fail(ip, "totp")
            await asyncio.sleep(0.5)
            raise HTTPException(status_code=401, detail="totp_invalid")
    AUTH.clear_fails(ip)
    return _session_response(request, req.remember)

class SetupRequest(BaseModel):
    username: str
    password: str

@app.post("/api/auth/setup")
async def api_auth_setup(req: SetupRequest, request: Request):
    """Tạo tài khoản quản trị lần đầu — chỉ được khi chưa có tài khoản nào (không ADMIN_PASS, chưa có .auth.json)."""
    if AUTH.mode() != "setup":
        raise HTTPException(status_code=409, detail="already_configured")
    err = validate_new_credentials(req.username.strip(), req.password)
    if err:
        raise HTTPException(status_code=400, detail=err)
    if not await asyncio.to_thread(AUTH.create_first_account, req.username.strip(), req.password):
        raise HTTPException(status_code=409, detail="already_configured")
    print(f"[auth] admin account '{req.username.strip()}' created from {request.client.host if request.client else '?'}")
    return _session_response(request, True)

class PasswordChangeRequest(BaseModel):
    current_password: str
    new_password: str

@app.post("/api/auth/password")
async def api_change_password(req: PasswordChangeRequest, request: Request):
    if AUTH.mode() != "stored":
        raise HTTPException(status_code=400, detail="Mật khẩu đang được đặt bằng ADMIN_PASS trong docker-compose")
    ip = AUTH.client_ip(request.client.host if request.client else "", request.headers)
    _check_lock(ip)
    if not await asyncio.to_thread(AUTH.check_password, AUTH.username(), req.current_password[:512]):
        AUTH.record_fail(ip, "password")
        raise HTTPException(status_code=400, detail="Mật khẩu hiện tại không đúng")
    err = validate_new_credentials(AUTH.username(), req.new_password)
    if err:
        raise HTTPException(status_code=400, detail=err)
    await asyncio.to_thread(AUTH.change_password, req.new_password)
    # Đổi mật khẩu = mọi phiên cũ hết hạn; cấp phiên mới cho thiết bị đang dùng
    return _session_response(request, True)

@app.post("/api/logout")
async def api_logout(request: Request):
    sid = AUTH.verify_session(request.cookies.get(SESSION_COOKIE, ""))
    if sid and sid != "disabled":
        AUTH.revoke_session(sid)
    resp = JSONResponse({"ok": True})
    resp.delete_cookie(key=SESSION_COOKIE, path=_cookie_path(request))
    return resp

# ---------- Security: devices, two-factor, API tokens ----------
class PasswordConfirm(BaseModel):
    password: str = ""
    code: str = ""

async def _require_password(request: Request, password: str):
    ip = _client_ip(request)
    _check_lock(ip)
    if not await asyncio.to_thread(AUTH.check_password, AUTH.username(), password[:512]):
        AUTH.record_fail(ip, "password")
        await asyncio.sleep(0.5)
        raise HTTPException(status_code=400, detail="bad_password")

@app.get("/api/auth/security")
def api_security_info(request: Request):
    cur = getattr(request.state, "sid", "")
    return {
        "sessions": [{**s, "current": s["id"] == cur} for s in AUTH.list_sessions()],
        "totp": AUTH.totp_status(),
        "tokens": AUTH.list_tokens(),
        "homeos": AUTH.homeos_status(),
        "can_manage": AUTH.mode() in ("stored", "env"),
        "blocked_ips": AUTH.blocked_list(),
        "this_ip": _client_ip(request),
    }

@app.delete("/api/auth/blocked-ips/{ip}")
def api_unblock_ip(ip: str, trust: bool = False):
    """Lift a block / lock. trust=true: the admin knows this IP, it is never blocked for good again."""
    if len(ip) > 64 or not re.fullmatch(r"[0-9A-Fa-f:.]{2,64}", ip):
        raise HTTPException(status_code=400, detail="bad_ip")
    found = AUTH.unblock(ip, trust)
    HISTORY.add("security", "success", f"ip_unblocked {ip}", time.time(), "trusted" if trust else "", "manual",
                [{"app": ip, "ok": True, "reason": "trusted" if trust else ""}])
    return {"ok": True, "found": found}

@app.delete("/api/auth/sessions/{sid}")
def api_revoke_session(sid: str, request: Request):
    if not re.fullmatch(r"[a-f0-9]{24}", sid):
        raise HTTPException(status_code=400, detail="bad_id")
    AUTH.revoke_session(sid)
    return {"ok": True, "self": sid == getattr(request.state, "sid", "")}

@app.post("/api/auth/sessions/revoke-others")
def api_revoke_other_sessions(request: Request):
    AUTH.revoke_all_sessions(keep=getattr(request.state, "sid", ""))
    return {"ok": True}

@app.post("/api/auth/2fa/begin")
async def api_2fa_begin(req: PasswordConfirm, request: Request):
    if AUTH.mode() not in ("stored", "env"):
        raise HTTPException(status_code=400, detail="not_available")
    await _require_password(request, req.password)
    secret = AUTH.totp_begin()
    label = urllib.parse.quote(f"Backup Manager:{AUTH.username()}")
    uri = f"otpauth://totp/{label}?secret={secret}&issuer=Backup%20Manager&digits=6&period=30"
    return {"secret": secret, "uri": uri}

@app.post("/api/auth/2fa/confirm")
def api_2fa_confirm(req: PasswordConfirm, request: Request):
    ip = _client_ip(request)
    _check_lock(ip)
    codes = AUTH.totp_confirm(req.code[:20])
    if not codes:
        AUTH.record_fail(ip, "totp")
        raise HTTPException(status_code=400, detail="totp_invalid")
    return {"ok": True, "recovery_codes": codes}

@app.post("/api/auth/2fa/disable")
async def api_2fa_disable(req: PasswordConfirm, request: Request):
    await _require_password(request, req.password)
    if AUTH.totp_enabled() and not AUTH.totp_verify(req.code[:20]):
        AUTH.record_fail(_client_ip(request), "totp")
        raise HTTPException(status_code=400, detail="totp_invalid")
    AUTH.totp_disable()
    return {"ok": True}

# ---------- Sign-in from Home OS ----------
def _safe_next(nxt: str) -> str:
    """Same rule as Home OS' SafeNext: a path inside this app, never another host or an API URL."""
    if (not nxt.startswith("/") or nxt.startswith("//") or "\\" in nxt or nxt.startswith("/api/")
            or len(nxt) > 1024 or any(c in nxt for c in "\r\n\t")):
        return "/"
    return nxt

@app.get("/api/auth/homeos")
async def api_auth_homeos(request: Request, ticket: str = "", next: str = "/"):
    """Opened by Home OS (GET /api/backupmanager/sso → 302 here, through its proxy) with a one-time ticket."""
    nxt = _safe_next(next)
    no_store = {"Cache-Control": "no-store", "Referrer-Policy": "no-referrer"}
    if AUTH.mode() == "disabled" or getattr(request.state, "sid", ""):
        return RedirectResponse(nxt, status_code=302, headers=no_store)      # already signed in: keep that session
    ip = _client_ip(request)
    locked = AUTH.is_locked(ip)
    if AUTH.mode() == "setup" or locked or not AUTH.homeos_verify(ticket):
        if ticket and AUTH.mode() != "setup" and not locked:
            AUTH.record_fail(ip, "homeos")
            print(f"[auth] rejected Home OS ticket from {ip}")
        return RedirectResponse("/login?rd=" + urllib.parse.quote(nxt, safe="/"), status_code=302, headers=no_store)
    AUTH.clear_fails(ip)
    ttl = 30 * 86400
    token = AUTH.create_session(ttl, ip, "Home OS · " + request.headers.get("user-agent", ""))
    resp = RedirectResponse(nxt, status_code=302, headers=no_store)
    resp.set_cookie(key=SESSION_COOKIE, value=token, max_age=ttl, path=_cookie_path(request),
                    httponly=True, samesite="lax", secure=_is_https(request))
    return resp

@app.post("/api/auth/homeos-link")
async def api_homeos_link_create(req: PasswordConfirm, request: Request):
    if AUTH.mode() not in ("stored", "env"):
        raise HTTPException(status_code=400, detail="not_available")
    await _require_password(request, req.password)
    return {"code": AUTH.homeos_create()}

@app.delete("/api/auth/homeos-link")
def api_homeos_link_remove():
    AUTH.homeos_remove()
    return {"ok": True}

class TokenRequest(BaseModel):
    name: str
    scope: str = "backup"

@app.post("/api/auth/tokens")
def api_create_token(req: TokenRequest):
    name = req.name.strip()
    if not name or len(name) > 40 or req.scope not in TOKEN_ROUTES:
        raise HTTPException(status_code=400, detail="bad_token_request")
    try:
        return {"token": AUTH.create_token(name, req.scope)}
    except ValueError as e:
        raise HTTPException(status_code=400, detail=str(e))

@app.delete("/api/auth/tokens/{token_id}")
def api_revoke_token(token_id: str):
    if not re.fullmatch(r"[a-f0-9]{12}", token_id):
        raise HTTPException(status_code=400, detail="bad_id")
    AUTH.revoke_token(token_id)
    return {"ok": True}

@app.get("/api/task-status")
def api_task_status():
    return TASK_STATE

@app.post("/api/task/cancel")
def api_cancel_task():
    CANCEL_EVENT.set()
    with PROC_LOCK:
        if ACTIVE_PROC and ACTIVE_PROC.poll() is None:
            try:
                ACTIVE_PROC.terminate()
            except Exception:
                pass
    update_task(False, TASK_STATE.get("task_type", ""), "Đã hủy tiến trình!", "Người dùng đã dừng tác vụ", 100, "cancelled")
    return {"status": "cancelled"}

@app.post("/api/report/ack")
def api_ack_report():
    """Đánh dấu Admin đã xem báo cáo phiên chạy gần nhất"""
    rep = load_last_report()
    rep["unread_by_admin"] = False
    save_last_report(rep)
    return {"status": "acknowledged"}

@app.get("/api/cloud/apps")
def api_get_cloud_apps():
    settings = load_settings()
    remote = settings.get("rclone_remote", "").strip().rstrip("/")
    if not remote or not get_rclone_remotes():
        return {"apps": []}
    try:
        res = subprocess.run(
            ["rclone", "lsf", f"{remote}/apps", "--dirs-only"],
            capture_output=True, text=True, timeout=15
        )
        if res.returncode == 0:
            apps = sorted({line.strip().rstrip("/") for line in res.stdout.splitlines()} - {""})
            return {"apps": [a for a in apps if is_safe_name(a)]}
    except Exception:
        pass
    cache = load_cloud_cache()
    apps = sorted({v.get("app_name") for v in cache.values() if isinstance(v, dict) and is_safe_name(v.get("app_name"))})
    return {"apps": apps}

class RecoveryExportRequest(BaseModel):
    passphrase: str

@app.post("/api/recovery-key/export")
def api_export_recovery_key(req: RecoveryExportRequest):
    """Khoá khôi phục chứa rclone.conf (token Google Drive…) + mật khẩu mã hoá -> luôn mã hoá bằng cụm mật khẩu
    (scrypt + AES-256-GCM). Định dạng: CBMKEY2:<base64url(salt|nonce|ciphertext)>."""
    if len(req.passphrase) < 8 or len(req.passphrase) > 256:
        raise HTTPException(status_code=400, detail="Cụm mật khẩu bảo vệ khoá cần ít nhất 8 ký tự")
    payload = {
        "rclone_conf": RCLONE_CONFIG_PATH.read_text() if RCLONE_CONFIG_PATH.exists() else "",
        "settings": load_settings(),
        "manifest_keys": SIGNER.keys(),
        "apps_config": load_apps_config(),
    }
    return {"recovery_key": encrypt_recovery_key(payload, req.passphrase)}

class RecoveryImportRequest(BaseModel):
    recovery_key: str
    passphrase: str = ""

@app.post("/api/recovery-key/import")
def api_import_recovery_key(req: RecoveryImportRequest):
    try:
        decoded = decrypt_recovery_key(req.recovery_key, req.passphrase)
        conf = valid_rclone_conf(decoded["rclone_conf"]) if decoded.get("rclone_conf") else None
        new_settings = None
        if isinstance(decoded.get("settings"), dict):
            new_settings = sanitize_settings(decoded["settings"], load_settings())
        new_apps = None
        if isinstance(decoded.get("apps_config"), dict):
            new_apps = {k: sanitize_app_settings(v) for k, v in decoded["apps_config"].items() if is_safe_name(k)}
            for v in new_apps.values():
                v.pop("auto", None)
    except ValidationError as ve:
        raise HTTPException(status_code=400, detail=f"Khóa khôi phục không hợp lệ: {ve}")
    except Exception:
        raise HTTPException(status_code=400, detail="Khóa khôi phục không hợp lệ")
    if conf:
        RCLONE_CONFIG_PATH.parent.mkdir(parents=True, exist_ok=True)
        RCLONE_CONFIG_PATH.write_text(conf)
        os.chmod(RCLONE_CONFIG_PATH, 0o600)
    if new_settings is not None:
        save_settings(new_settings)
        reload_scheduler()
    if new_apps is not None:
        atomic_write_json(APPS_CONFIG_FILE, new_apps)
    SIGNER.add_keys(decoded.get("manifest_keys"))
    refresh_cloud_cache()
    return {"status": "restored", "remotes": get_rclone_remotes()}

@app.get("/api/overview")
def api_overview(refresh_cloud: bool = False):
    if refresh_cloud:
        refresh_cloud_cache()
        invalidate_dir_cache()
    total, used, free = shutil.disk_usage(BACKUP_ROOT)
    merged_backups = get_merged_backups()
    containers = discover_containers(merged_backups)
    settings = load_settings()

    ssd_apps = sorted(list({b["app_name"] for b in merged_backups if b.get("on_ssd")}))
    cloud_apps = sorted(list({b["app_name"] for b in merged_backups if b.get("on_cloud")}))
    all_app_names = sorted(list({c["name"] for c in containers} | {b["app_name"] for b in merged_backups}))
    remotes = get_rclone_remotes()

    return {
        "version": APP_VERSION,
        "auth": {"mode": AUTH.mode(), "user": AUTH.username(), "can_change_password": AUTH.mode() == "stored"},
        "auth_enabled": AUTH.mode() != "disabled",
        "disk": {
            "total_gb": round(total / (1024**3), 1),
            "used_gb": round(used / (1024**3), 1),
            "free_gb": round(free / (1024**3), 1),
            "percent": round((used / total) * 100, 1),
            "backup_size_mb": get_dir_size_mb(BACKUP_ROOT),
            "appdata_size_mb": get_dir_size_mb_bg(Path("/DATA/AppData"))
        },
        "containers": containers,
        "app_names": all_app_names,
        "ssd_apps": ssd_apps,
        "cloud_apps": cloud_apps,
        "backups": [{k: v for k, v in b.items() if k != "sig"} for b in merged_backups],
        "settings": public_settings(settings),
        "last_report": load_last_report(),
        # Nội dung rclone.conf (token OAuth) KHÔNG gửi kèm ở đây: lấy riêng qua GET /api/rclone/config khi mở trình sửa
        "rclone": {"configured": len(remotes) > 0, "remotes": remotes},
        "task": TASK_STATE,
        "schedule_next": schedule_next(),
        "verify": {k: v for k, v in load_verify_report().items() if k != "items"},
        "apps_config": load_apps_config(),
        "notify_channels": notify_channels(settings),
        "zstd_available": bool(shutil.which("zstd")),
    }

_UPDATE_CACHE: dict = {"at": 0.0, "data": None}
_UPDATE_LOCK = threading.Lock()

def _ver_tuple(v: str):
    m = re.match(r"v?(\d+)(?:\.(\d+))?(?:\.(\d+))?", (v or "").strip())
    return tuple(int(x or 0) for x in m.groups()) if m else None

def _fetch_latest_release() -> dict:
    req = urllib.request.Request(
        f"https://api.github.com/repos/{UPDATE_REPO}/releases/latest",
        headers={"Accept": "application/vnd.github+json", "User-Agent": "backup-manager-update-check"},
    )
    with urllib.request.urlopen(req, timeout=8) as r:
        data = json.loads(r.read(512 * 1024).decode("utf-8", "replace"))
    tag = str(data.get("tag_name") or "")[:40]
    url = str(data.get("html_url") or "")
    if not url.startswith(f"https://github.com/{UPDATE_REPO}/"):
        url = f"https://github.com/{UPDATE_REPO}/releases"
    return {"latest": tag.lstrip("v"), "url": url, "notes": str(data.get("body") or "")[:4000],
            "published_at": str(data.get("published_at") or "")[:32]}

@app.get("/api/update/check")
def api_update_check(force: bool = False):
    base = {"current": APP_VERSION, "enabled": UPDATE_CHECK, "repo_url": f"https://github.com/{UPDATE_REPO}"}
    if not UPDATE_CHECK:
        return {**base, "has_update": False, "latest": None}
    with _UPDATE_LOCK:
        now = time.time()
        # Cache 6 giờ; bấm "Kiểm tra" thì làm mới nhưng tối đa 1 lần / 60 giây (giới hạn API GitHub)
        fresh = _UPDATE_CACHE["data"] and now - _UPDATE_CACHE["at"] < (60 if force else 6 * 3600)
        if not fresh:
            try:
                _UPDATE_CACHE["data"] = _fetch_latest_release()
                _UPDATE_CACHE["at"] = now
            except Exception as e:
                print(f"[update] check failed: {e}")
                if not _UPDATE_CACHE["data"]:
                    raise HTTPException(status_code=502, detail="update_check_failed")
        info = dict(_UPDATE_CACHE["data"])
    cur, new = _ver_tuple(APP_VERSION), _ver_tuple(info["latest"])
    return {**base, **info, "has_update": bool(cur and new and new > cur), "checked_at": int(_UPDATE_CACHE["at"])}

class BatchBackupRequest(BaseModel):
    app_names: list[str]

@app.post("/api/backup-batch")
def api_backup_batch(req: BatchBackupRequest):
    if not req.app_names or len(req.app_names) > 500:
        raise HTTPException(status_code=400, detail="Chưa chọn ứng dụng nào!")
    for name in req.app_names:
        validate_safe_segment(name)
    if not claim_task("backup", f"Khởi tạo sao lưu ({len(req.app_names)} ứng dụng)...", ", ".join(req.app_names)[:500]):
        raise HTTPException(status_code=400, detail="Hệ thống đang chạy một tiến trình khác!")
    t = threading.Thread(target=run_backup_task, args=(req.app_names,), daemon=True)
    t.start()
    return {"status": "started"}

@app.post("/api/backup/{app_name}")
def api_backup_app(app_name: str):
    validate_safe_segment(app_name)
    if not claim_task("backup", f"Khởi tạo sao lưu ({app_name})...", "Đang chuẩn bị..."):
        raise HTTPException(status_code=400, detail="Hệ thống đang chạy một tiến trình khác!")
    t = threading.Thread(target=run_backup_task, args=(app_name,), daemon=True)
    t.start()
    return {"status": "started"}

class RestoreRequest(BaseModel):
    app_name: str
    version_id: str
    source: str = "ssd"
    recreate_container: bool = False
    allow_unverified: bool = False

@app.post("/api/restore")
def api_restore(req: RestoreRequest):
    validate_safe_segment(req.app_name)
    validate_safe_segment(req.version_id)
    if req.source not in ("ssd", "cloud"):
        raise HTTPException(status_code=400, detail="Nguồn khôi phục không hợp lệ")
    if not claim_task("restore", f"Đang bung dữ liệu [{req.app_name}]...", "Đang chuẩn bị...", 10):
        raise HTTPException(status_code=400, detail="Hệ thống đang chạy một tiến trình khác!")
    t = threading.Thread(
        target=restore_job,
        args=(req.app_name, req.version_id, req.source, req.recreate_container, req.allow_unverified),
        daemon=True
    )
    t.start()
    return {"status": "started", "message": f"Đang khôi phục [{req.app_name}]..."}

def _background_cloud_purge(remote_target_path: str):
    try:
        subprocess.run(
            ["rclone", "purge", remote_target_path, "--contimeout", "10s", "--timeout", "30s"],
            capture_output=True, text=True, timeout=60
        )
    except Exception:
        pass

@app.delete("/api/backup/{app_name}/{version_id}")
def api_delete_backup(app_name: str, version_id: str, target: str = "both"):
    validate_safe_segment(app_name)
    validate_safe_segment(version_id)
    if target not in ("ssd", "cloud", "both"):
        raise HTTPException(status_code=400, detail="target không hợp lệ")
    app_dir = APPS_BACKUP_DIR / app_name
    settings = load_settings()
    remote = settings.get("rclone_remote", "").strip().rstrip("/")

    if version_id == "ALL":
        if target in ["ssd", "both"] and app_dir.exists():
            shutil.rmtree(app_dir, ignore_errors=True)

        if target in ["cloud", "both"]:
            cache = load_cloud_cache()
            prefix = f"{app_name}/"
            clean_cache = {k: v for k, v in cache.items() if not k.startswith(prefix)}
            save_cloud_cache(clean_cache)

            if remote and get_rclone_remotes():
                for rem in cloud_remotes(settings):
                    threading.Thread(
                        target=_background_cloud_purge,
                        args=(f"{rem}/apps/{app_name}",),
                        daemon=True
                    ).start()

        invalidate_dir_cache()
        return {"status": "deleted_all", "target": target}

    local_dir = app_dir / version_id
    if target in ["ssd", "both"] and local_dir.exists():
        shutil.rmtree(local_dir, ignore_errors=True)
        if app_dir.exists() and not any(app_dir.iterdir()):
            shutil.rmtree(app_dir, ignore_errors=True)

    if target in ["cloud", "both"]:
        cache = load_cloud_cache()
        cache.pop(f"{app_name}/{version_id}", None)
        save_cloud_cache(cache)

        if remote and get_rclone_remotes():
            for rem in cloud_remotes(settings):
                _purge_cloud_dir_sync(f"{rem}/apps/{app_name}/{version_id}")

    invalidate_dir_cache()
    return {"status": "deleted", "target": target}

@app.post("/api/settings")
async def api_save_settings(request: Request):
    try:
        body = await request.json()
        settings = sanitize_settings(body, load_settings())
    except ValidationError as ve:
        raise HTTPException(status_code=400, detail=str(ve))
    except ValueError:
        raise HTTPException(status_code=400, detail="Dữ liệu không hợp lệ")
    save_settings(settings)
    reload_scheduler()
    threading.Thread(target=enforce_all_retentions, daemon=True).start()
    return {"status": "saved", "settings": public_settings(settings)}

@app.get("/api/rclone/config")
def api_get_rclone_config():
    text = ""
    if RCLONE_CONFIG_PATH.exists():
        try:
            text = RCLONE_CONFIG_PATH.read_text()
        except Exception:
            pass
    return {"config_text": text, "path": str(RCLONE_CONFIG_PATH)}

@app.post("/api/rclone/config")
async def api_save_rclone_config(request: Request):
    try:
        body = await request.json()
        text = valid_rclone_conf(body.get("config_text", "") if isinstance(body, dict) else None)
    except (ValidationError, ValueError) as e:
        raise HTTPException(status_code=400, detail=str(e))
    RCLONE_CONFIG_PATH.parent.mkdir(parents=True, exist_ok=True)
    RCLONE_CONFIG_PATH.write_text(text)
    os.chmod(RCLONE_CONFIG_PATH, 0o600)
    remotes = get_rclone_remotes()
    return {"status": "saved", "remotes": remotes}

class CloudActionRequest(BaseModel):
    app_name: str = "ALL"

@app.post("/api/cloud/sync-up")
def api_cloud_sync_up(req: CloudActionRequest = CloudActionRequest()):
    validate_safe_segment(req.app_name)
    if not claim_task("cloud_sync", f"Đang kết nối Đám mây ({req.app_name})...", "Chuẩn bị đẩy dữ liệu...", 10):
        raise HTTPException(status_code=400, detail="Hệ thống đang bận!")
    t = threading.Thread(target=cloud_sync_job, args=(req.app_name,), daemon=True)
    t.start()
    return {"status": "started"}

@app.post("/api/cloud/pull-catalog")
def api_cloud_pull(req: CloudActionRequest = CloudActionRequest()):
    validate_safe_segment(req.app_name)
    settings = load_settings()
    remote = settings.get("rclone_remote", "").strip()
    if not remote or not get_rclone_remotes():
        raise HTTPException(status_code=400, detail="Chưa cấu hình kết nối Cloud (rclone.conf)")
    if not claim_task("cloud_pull", f"Khởi tạo tải từ Cloud ({req.app_name})...", "Đang kết nối...", 10):
        raise HTTPException(status_code=400, detail="Hệ thống đang bận!")
    t = threading.Thread(target=cloud_pull_job, args=(req.app_name,), daemon=True)
    t.start()
    return {"status": "started"}

# ---------- History / verify / notifications / cloud test / per-app settings ----------
@app.get("/api/history")
def api_history(limit: int = 100, kind: str = ""):
    if kind and kind not in ("backup", "restore", "verify", "cloud_sync", "cloud_pull", "security"):
        raise HTTPException(status_code=400, detail="bad_kind")
    return {"items": HISTORY.list(limit, kind)}

@app.delete("/api/history")
def api_clear_history():
    HISTORY.clear()
    return {"ok": True}

@app.post("/api/verify/run")
def api_verify_run():
    if not claim_task("verify", "Đang kiểm tra bản sao lưu...", "Đang chuẩn bị...", 2):
        raise HTTPException(status_code=400, detail="Hệ thống đang chạy một tiến trình khác!")
    threading.Thread(target=verify_backups, args=("manual",), daemon=True).start()
    return {"status": "started"}

@app.get("/api/verify/report")
def api_verify_report():
    return load_verify_report()

@app.post("/api/notify/test")
def api_notify_test():
    st = load_settings()
    if not notify_channels(st):
        raise HTTPException(status_code=400, detail="no_channels")
    return {"results": notify_send(st, nt(st, "test"), nt(st, "test_body"), "ok", "test")}

class CloudTestRequest(BaseModel):
    which: int = 1

@app.post("/api/cloud/test")
def api_cloud_test(req: CloudTestRequest):
    """Lists the remote folder and asks rclone for quota (rclone about; not every backend supports it)."""
    st = load_settings()
    remote = (st.get("rclone_remote" if req.which == 1 else "rclone_remote_2") or "").strip().rstrip("/")
    if not remote:
        raise HTTPException(status_code=400, detail="no_remote")
    if not get_rclone_remotes():
        raise HTTPException(status_code=400, detail="no_rclone_conf")
    t0 = time.time()
    try:
        res = subprocess.run(["rclone", "lsf", remote, "--max-depth", "1", "--contimeout", "15s", "--timeout", "30s"],
                             capture_output=True, text=True, timeout=45)
    except Exception as e:
        return {"ok": False, "error": str(e)[:300]}
    if res.returncode != 0 and "directory not found" not in (res.stderr or "").lower():
        return {"ok": False, "error": (res.stderr or "rclone error").strip()[-300:]}
    out = {"ok": True, "ms": int((time.time() - t0) * 1000), "remote": remote, "about": None}
    try:
        ab = subprocess.run(["rclone", "about", remote.split(":", 1)[0] + ":", "--json"], capture_output=True, text=True, timeout=30)
        if ab.returncode == 0:
            data = json.loads(ab.stdout or "{}")
            out["about"] = {k: data.get(k) for k in ("total", "used", "free", "trashed") if isinstance(data.get(k), (int, float))}
    except Exception:
        pass
    return out

@app.get("/api/apps/{app_name}/settings")
def api_get_app_settings(app_name: str):
    validate_safe_segment(app_name)
    st = load_settings()
    return {**app_config(app_name), "auto": app_name not in st.get("excluded_auto_apps", [])}

@app.post("/api/apps/{app_name}/settings")
async def api_save_app_settings(app_name: str, request: Request):
    validate_safe_segment(app_name)
    try:
        body = await request.json()
        cfg = sanitize_app_settings(body)
    except ValidationError as ve:
        raise HTTPException(status_code=400, detail=str(ve))
    except ValueError:
        raise HTTPException(status_code=400, detail="Dữ liệu không hợp lệ")
    auto = cfg.pop("auto", True)
    all_cfg = load_apps_config()
    if cfg == APP_DEFAULTS:
        all_cfg.pop(app_name, None)
    else:
        all_cfg[app_name] = cfg
    atomic_write_json(APPS_CONFIG_FILE, all_cfg)
    st = load_settings()
    ex = set(st.get("excluded_auto_apps", []))
    ex.discard(app_name) if auto else ex.add(app_name)
    st["excluded_auto_apps"] = sorted(ex)
    save_settings(st)
    threading.Thread(target=apply_retention, args=(app_name,), daemon=True).start()
    return {"ok": True, "settings": {**cfg, "auto": auto}}

# File tĩnh của giao diện (CSS/JS/font/icon đã build). Mount cuối cùng để không che API.
if (WEB_ROOT / "static").is_dir():
    app.mount("/static", StaticFiles(directory=WEB_ROOT / "static"), name="static")
