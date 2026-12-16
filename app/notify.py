"""Notifications: Telegram, ntfy, Discord and a generic JSON webhook.

Plain urllib (no extra dependency), short timeouts, never raises: each channel reports ok / error so the
"Send test" button in Settings can show what failed. Port to Go = one HTTP POST per channel.
"""
import base64
import json
import urllib.request

TIMEOUT = 10
UA = "backup-manager-notify"

TEXT = {
    "vi": {"backup_ok": "Sao lưu hoàn tất", "backup_warn": "Sao lưu có cảnh báo", "backup_fail": "Sao lưu thất bại",
           "verify_ok": "Kiểm tra bản sao lưu: tốt", "verify_fail": "Kiểm tra bản sao lưu: có lỗi",
           "restore_ok": "Khôi phục hoàn tất", "restore_fail": "Khôi phục thất bại", "test": "Thông báo thử",
           "test_body": "Backup Manager gửi được thông báo tới kênh này.", "saved": "Đã lưu", "skipped": "Bỏ qua",
           "ip_blocked": "Đã chặn một IP lạ (đăng nhập sai nhiều lần)"},
    "en": {"backup_ok": "Backup finished", "backup_warn": "Backup finished with warnings", "backup_fail": "Backup failed",
           "verify_ok": "Backup check: all good", "verify_fail": "Backup check: problems found",
           "restore_ok": "Restore finished", "restore_fail": "Restore failed", "test": "Test notification",
           "test_body": "Backup Manager can send notifications to this channel.", "saved": "Saved", "skipped": "Skipped",
           "ip_blocked": "Blocked an unknown IP (repeated failed sign-ins)"},
}


def t(settings: dict, key: str) -> str:
    lang = settings.get("notify_lang", "vi")
    return TEXT.get(lang, TEXT["vi"]).get(key, key)


def channels(settings: dict) -> list[str]:
    out = []
    if settings.get("notify_telegram_token") and settings.get("notify_telegram_chat"):
        out.append("telegram")
    if settings.get("notify_ntfy_url"):
        out.append("ntfy")
    if settings.get("notify_discord_webhook"):
        out.append("discord")
    if settings.get("notify_webhook_url"):
        out.append("webhook")
    return out


def should_send(settings: dict, level: str) -> bool:
    """level: ok | warn | error. notify_on: off | errors | always."""
    mode = settings.get("notify_on", "errors")
    if mode == "off" or not channels(settings):
        return False
    return mode == "always" or level in ("warn", "error")


def _post(url: str, body: bytes, headers: dict):
    req = urllib.request.Request(url, data=body, method="POST", headers={"User-Agent": UA, **headers})
    with urllib.request.urlopen(req, timeout=TIMEOUT) as r:
        r.read(4096)


def send(settings: dict, title: str, message: str, level: str = "ok", event: str = "", extra: dict | None = None) -> dict:
    """Sends to every configured channel. Returns {channel: "ok" | "<error>"}."""
    results = {}
    icon = {"ok": "✅", "warn": "⚠️", "error": "❌"}.get(level, "ℹ️")
    text = f"{icon} {title}\n{message}".strip()
    for ch in channels(settings):
        try:
            if ch == "telegram":
                _post(f"https://api.telegram.org/bot{settings['notify_telegram_token']}/sendMessage",
                      json.dumps({"chat_id": settings["notify_telegram_chat"], "text": text[:4000],
                                  "disable_web_page_preview": True}).encode(),
                      {"Content-Type": "application/json"})
            elif ch == "ntfy":
                # RFC 2047 so Vietnamese titles survive HTTP headers (ntfy decodes =?UTF-8?B?...?=)
                h = {"Title": "=?UTF-8?B?" + base64.b64encode(title[:150].encode("utf-8")).decode("ascii") + "?=",
                     "Priority": {"error": "high", "warn": "default"}.get(level, "low"),
                     "Tags": {"error": "x", "warn": "warning"}.get(level, "white_check_mark")}
                if settings.get("notify_ntfy_token"):
                    h["Authorization"] = f"Bearer {settings['notify_ntfy_token']}"
                _post(settings["notify_ntfy_url"], message.encode()[:4000], h)
            elif ch == "discord":
                _post(settings["notify_discord_webhook"], json.dumps({"content": text[:1900]}).encode(),
                      {"Content-Type": "application/json"})
            elif ch == "webhook":
                _post(settings["notify_webhook_url"], json.dumps({
                    "source": "backup-manager", "event": event, "level": level, "title": title,
                    "message": message, **(extra or {})}).encode(), {"Content-Type": "application/json"})
            results[ch] = "ok"
        except Exception as e:  # report, never raise
            err = str(e)
            # never echo a secret (the Telegram token is part of the URL)
            if settings.get("notify_telegram_token"):
                err = err.replace(settings["notify_telegram_token"], "***")
            results[ch] = err[:200]
            print(f"[notify] {ch} failed: {err[:200]}")
    return results
