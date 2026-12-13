"""Activity history (Settings -> History): one entry per run (backup, restore, verify, cloud sync).

Stored as a capped JSON list in BACKUP_ROOT/history.json (newest first, 300 entries).
"""
import json
import os
import threading
import time
from pathlib import Path

MAX_ENTRIES = 300


class History:
    def __init__(self, path: Path):
        self.path = path
        self._lock = threading.Lock()

    def _read(self) -> list:
        try:
            data = json.loads(self.path.read_text())
            return data if isinstance(data, list) else []
        except Exception:
            return []

    def add(self, kind: str, status: str, title: str, started: float, detail: str = "", trigger: str = "",
            items: list | None = None, size_mb: float = 0.0):
        entry = {
            "id": f"{int(started * 1000):x}", "kind": kind, "status": status, "title": title[:200],
            "detail": detail[:1000], "trigger": trigger[:120], "started": int(started),
            "duration_s": round(max(0.0, time.time() - started), 1), "size_mb": round(size_mb, 2),
            "items": (items or [])[:200],
        }
        with self._lock:
            data = [entry] + self._read()
            tmp = self.path.with_suffix(".tmp")
            fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
            with os.fdopen(fd, "w", encoding="utf-8") as f:
                json.dump(data[:MAX_ENTRIES], f)
            os.replace(tmp, self.path)
        return entry

    def list(self, limit: int = 100, kind: str = "") -> list:
        data = self._read()
        if kind:
            data = [e for e in data if e.get("kind") == kind]
        return data[:max(1, min(limit, MAX_ENTRIES))]

    def clear(self):
        with self._lock:
            try:
                self.path.unlink()
            except FileNotFoundError:
                pass
