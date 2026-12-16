package settings

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/schedule"
)

// ---- validation (same rules and messages as app/safety.py sanitize_settings) ----

var ErrInvalid = errors.New("invalid")

// ValidationError carries the message shown to the user.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func verr(format string, a ...any) error { return &ValidationError{fmt.Sprintf(format, a...)} }

var (
	RemoteRe   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]{0,63}:[^\x00-\x1f\x7f]{0,400}$`)
	bwlimitRe  = regexp.MustCompile(`(?i)^(|off|\d+(\.\d+)?[BKMGTP]?(:\d+(\.\d+)?[BKMGTP]?)?|(\d{2}:\d{2},(off|\d+(\.\d+)?[BKMGTP]?)\s*){1,8})$`)
	tgChatRe   = regexp.MustCompile(`^(-?\d{1,20}|@[A-Za-z0-9_]{4,64})$`)
	tgTokenRe  = regexp.MustCompile(`^\d{3,15}:[A-Za-z0-9_-]{20,80}$`)
	httpURLRe  = regexp.MustCompile(`^https?://[^\s\x00]{3,500}$`)
	encPassMax = 256
)

func vBool(v any, key string) (bool, error) {
	b, ok := v.(bool)
	if !ok {
		return false, verr("%s: expected true/false", key)
	}
	return b, nil
}

// pyNum formats a bound the way Python prints it in the message (1, 0.1, 10000).
func pyNum(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%g", f)
}

func vNum(v any, key string, lo, hi float64, integer bool) (any, error) {
	f, ok := v.(float64)
	if !ok {
		return nil, verr("%s: expected a number", key)
	}
	if f < lo || f > hi {
		return nil, verr("%s: must be between %s and %s", key, pyNum(lo), pyNum(hi))
	}
	if integer {
		return int(f), nil
	}
	return f, nil
}

func vCron(v any, key string) (string, error) {
	s, ok := v.(string)
	if !ok || len(s) > 100 {
		return "", verr("%s: invalid cron expression", key)
	}
	if _, err := schedule.Parse(s); err != nil {
		return "", verr("%s: invalid cron expression", key)
	}
	return strings.TrimSpace(s), nil
}

func vURL(v any, key string) (string, error) {
	s, ok := v.(string)
	if !ok || len(s) > 512 {
		return "", verr("%s: invalid URL", key)
	}
	s = strings.TrimSpace(s)
	if s != "" && !httpURLRe.MatchString(s) {
		return "", verr("%s: must start with http:// or https://", key)
	}
	return s, nil
}

func vRemote(v any, key string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", verr("%s: expected text", key)
	}
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s != "" && !RemoteRe.MatchString(s) {
		return "", verr("%s: use the form remote:folder", key)
	}
	return s, nil
}

func oneOf(v any, key string, allowed ...string) (string, error) {
	s, ok := v.(string)
	if ok {
		for _, a := range allowed {
			if s == a {
				return s, nil
			}
		}
	}
	return "", verr("%s: invalid value", key)
}

func isSecret(k string) bool {
	for _, x := range NotifySecrets {
		if x == k {
			return true
		}
	}
	return false
}

// Sanitize returns current + the validated user-editable keys of body. Unknown keys are ignored;
// server-managed keys (last_cloud_sync, last_cloud_error) can never be set by the client.
func Sanitize(body map[string]any, current S) (S, error) {
	if body == nil {
		return nil, verr("settings: expected an object")
	}
	out := current.Copy()
	// Python walks the keys in the order sent; the first error wins. Go maps have no order, so sort
	// to make the reported error stable.
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		val := body[key]
		var err error
		var res any
		switch key {
		case "schedule_enabled", "ha_schedule_enabled", "ha_auto_clean", "encryption_enabled",
			"verify_enabled", "verify_cloud", "verify_extract":
			res, err = vBool(val, key)
		case "schedule", "ha_schedule", "verify_schedule":
			res, err = vCron(val, key)
		case "backup_mode":
			res, err = oneOf(val, key, "local", "local_cloud", "cloud")
		case "retention_count":
			res, err = vNum(val, key, 1, 100, true)
		case "max_app_size_gb":
			res, err = vNum(val, key, 0.1, 10000, false)
		case "min_free_ssd_gb":
			res, err = vNum(val, key, 0, 10000, false)
		case "excluded_auto_apps":
			list, ok := val.([]any)
			if !ok || len(list) > 1000 {
				err = verr("excluded_auto_apps: invalid list")
				break
			}
			set := map[string]bool{}
			for _, x := range list {
				s, ok := x.(string)
				if !ok || !safety.IsSafeName(s) {
					err = verr("excluded_auto_apps: invalid list")
					break
				}
				set[s] = true
			}
			if err == nil {
				res = sortedSet(set)
			}
		case "rclone_remote", "rclone_remote_2":
			res, err = vRemote(val, key)
		case "encryption_password":
			if val == nil {
				continue // keep the stored password (it is never sent to the browser)
			}
			s, ok := val.(string)
			if !ok || len([]rune(s)) > encPassMax {
				err = verr("encryption_password: too long")
			}
			res = s
		case "retention_mode":
			res, err = oneOf(val, key, "count", "gfs")
		case "gfs_daily", "gfs_weekly", "gfs_monthly":
			res, err = vNum(val, key, 0, 120, true)
		case "cloud_retention_count":
			res, err = vNum(val, key, 0, 500, true)
		case "compression":
			res, err = oneOf(val, key, "gzip", "zstd")
		case "rclone_bwlimit":
			s, ok := val.(string)
			if !ok || !bwlimitRe.MatchString(strings.TrimSpace(s)) {
				err = verr("rclone_bwlimit: use e.g. 10M, off, or 08:00,2M 23:00,off")
			}
			res = strings.TrimSpace(s)
		case "notify_on":
			res, err = oneOf(val, key, "off", "errors", "always")
		case "notify_lang":
			res, err = oneOf(val, key, "vi", "en")
		case "notify_telegram_chat":
			s, ok := val.(string)
			if !ok || (strings.TrimSpace(s) != "" && !tgChatRe.MatchString(strings.TrimSpace(s))) {
				err = verr("notify_telegram_chat: numeric chat id or @channel")
			}
			res = strings.TrimSpace(s)
		case "notify_ntfy_url":
			res, err = vURL(val, key)
		default:
			if !isSecret(key) {
				continue
			}
			if val == nil {
				continue // null = keep; "" = remove
			}
			s, ok := val.(string)
			if !ok || len([]rune(s)) > 512 || strings.ContainsAny(s, "\x00\n") {
				err = verr("%s: invalid value", key)
				break
			}
			s = strings.TrimSpace(s)
			if s != "" && key == "notify_telegram_token" && !tgTokenRe.MatchString(s) {
				err = verr("notify_telegram_token: looks wrong (123456:ABC...)")
				break
			}
			if s != "" && (key == "notify_discord_webhook" || key == "notify_webhook_url") {
				if _, err = vURL(s, key); err != nil {
					break
				}
			}
			res = s
		}
		if err != nil {
			return nil, err
		}
		out[key] = res
	}
	if out.Bool("encryption_enabled") && out.Str("encryption_password") == "" {
		return nil, verr("encryption_password: required when encryption is on")
	}
	return out, nil
}

func sortedSet(m map[string]bool) []any {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]any, len(keys))
	for i, k := range keys {
		out[i] = k
	}
	return out
}
