// Package notify sends notifications to Telegram, ntfy, Discord and a JSON webhook
// (port of app/notify.py). It never fails a task: each channel reports "ok" or an error text.
package notify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/settings"
)

var text = map[string]map[string]string{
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

// T is the text for key in the notification language.
func T(s settings.S, key string) string {
	lang, ok := text[s.Str("notify_lang")]
	if !ok {
		lang = text["vi"]
	}
	if v, ok := lang[key]; ok {
		return v
	}
	return key
}

// Channels lists the configured channels.
func Channels(s settings.S) []string {
	out := []string{}
	if s.Str("notify_telegram_token") != "" && s.Str("notify_telegram_chat") != "" {
		out = append(out, "telegram")
	}
	if s.Str("notify_ntfy_url") != "" {
		out = append(out, "ntfy")
	}
	if s.Str("notify_discord_webhook") != "" {
		out = append(out, "discord")
	}
	if s.Str("notify_webhook_url") != "" {
		out = append(out, "webhook")
	}
	return out
}

// ShouldSend: level ok | warn | error against notify_on off | errors | always.
func ShouldSend(s settings.S, level string) bool {
	mode := s.Str("notify_on")
	if mode == "" {
		mode = "errors"
	}
	if mode == "off" || len(Channels(s)) == 0 {
		return false
	}
	return mode == "always" || level == "warn" || level == "error"
}

var client = &http.Client{Timeout: 10 * time.Second}

func post(target string, body []byte, headers map[string]string) error {
	req, err := http.NewRequestWithContext(context.Background(), "POST", target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "backup-manager-notify")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // the URL itself can be the secret (Discord / webhook URLs, user:pass@)
			return ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4096)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP Error %d: %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return nil
}

func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func cutBytes(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

func jsonBody(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// Send posts to every configured channel. Returns {channel: "ok" | error}.
func Send(s settings.S, title, message, level, event string, extra map[string]any) map[string]string {
	results := map[string]string{}
	icon := map[string]string{"ok": "✅", "warn": "⚠️", "error": "❌"}[level]
	if icon == "" {
		icon = "ℹ️"
	}
	txt := strings.TrimSpace(icon + " " + title + "\n" + message)
	for _, ch := range Channels(s) {
		var err error
		switch ch {
		case "telegram":
			err = post("https://api.telegram.org/bot"+s.Str("notify_telegram_token")+"/sendMessage",
				jsonBody(map[string]any{"chat_id": s.Str("notify_telegram_chat"), "text": cutRunes(txt, 4000),
					"disable_web_page_preview": true}), map[string]string{"Content-Type": "application/json"})
		case "ntfy":
			// RFC 2047 so Vietnamese titles survive HTTP headers
			h := map[string]string{
				"Title":    "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(cutRunes(title, 150))) + "?=",
				"Priority": map[string]string{"error": "high", "warn": "default"}[level],
				"Tags":     map[string]string{"error": "x", "warn": "warning"}[level],
			}
			if h["Priority"] == "" {
				h["Priority"] = "low"
			}
			if h["Tags"] == "" {
				h["Tags"] = "white_check_mark"
			}
			if tok := s.Str("notify_ntfy_token"); tok != "" {
				h["Authorization"] = "Bearer " + tok
			}
			err = post(s.Str("notify_ntfy_url"), cutBytes([]byte(message), 4000), h)
		case "discord":
			err = post(s.Str("notify_discord_webhook"), jsonBody(map[string]any{"content": cutRunes(txt, 1900)}),
				map[string]string{"Content-Type": "application/json"})
		case "webhook":
			body := map[string]any{"source": "backup-manager", "event": event, "level": level, "title": title, "message": message}
			for k, v := range extra { // as Python {**base, **extra}
				body[k] = v
			}
			err = post(s.Str("notify_webhook_url"), jsonBody(body), map[string]string{"Content-Type": "application/json"})
		}
		if err == nil {
			results[ch] = "ok"
			continue
		}
		msg := err.Error()
		for _, k := range settings.NotifySecrets { // never echo a secret
			if v := s.Str(k); v != "" {
				msg = strings.ReplaceAll(msg, v, "***")
			}
		}
		results[ch] = cutRunes(msg, 200)
		log.Printf("[notify] %s failed: %s", ch, cutRunes(msg, 200))
	}
	return results
}
