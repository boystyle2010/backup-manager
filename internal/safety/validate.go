package safety

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ValidationError is shown to the user as is.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func verr(format string, a ...any) error { return &ValidationError{fmt.Sprintf(format, a...)} }

// CheckManifestShape: names match the folder, a known archive file, mount entries "mount_N".
func CheckManifestShape(m map[string]any, app, version string) error {
	if m == nil {
		return verr("manifest: invalid")
	}
	if s, _ := m["app_name"].(string); s != app {
		return verr("manifest: app / version do not match the folder")
	}
	if s, _ := m["version_id"].(string); s != version {
		return verr("manifest: app / version do not match the folder")
	}
	if s, _ := m["archive_file"].(string); !ArchiveFiles[s] {
		return verr("manifest: unexpected archive file name")
	}
	switch mm := m["mounts_map"].(type) {
	case nil:
	case []any:
		for _, x := range mm {
			e, ok := x.(map[string]any)
			if !ok {
				return verr("manifest: invalid mount entry")
			}
			if s, _ := e["arcname"].(string); !IsArcname(s) {
				return verr("manifest: invalid mount entry")
			}
		}
	default:
		return verr("manifest: invalid mount entry")
	}
	return nil
}

// ---- per-app settings (apps_config.json) ----

// AppSettings of one app. Commands run INSIDE that app's own container (docker exec).
type AppSettings struct {
	StopDuringBackup bool     `json:"stop_during_backup"`
	Excludes         []string `json:"excludes"`
	PreCmd           string   `json:"pre_cmd"`
	PostCmd          string   `json:"post_cmd"`
	RetentionCount   int      `json:"retention_count"`
}

func (a AppSettings) IsDefault() bool {
	return !a.StopDuringBackup && len(a.Excludes) == 0 && a.PreCmd == "" && a.PostCmd == "" && a.RetentionCount == 0
}

const appCmdMax = 1000

// SanitizeAppSettings validates the body of POST /api/apps/{app}/settings. auto = in the auto backup.
func SanitizeAppSettings(body map[string]any) (AppSettings, bool, error) {
	var out AppSettings
	if body == nil {
		return out, false, verr("app settings: expected an object")
	}
	get := func(k string, def any) any {
		if v, ok := body[k]; ok {
			return v
		}
		return def
	}
	var ok bool
	if out.StopDuringBackup, ok = get("stop_during_backup", false).(bool); !ok {
		return out, false, verr("stop_during_backup: expected true/false")
	}
	auto, ok := get("auto", true).(bool)
	if !ok {
		return out, false, verr("auto: expected true/false")
	}
	ex, ok := get("excludes", []any{}).([]any)
	if !ok || len(ex) > 50 {
		return out, false, verr("excludes: at most 50 patterns")
	}
	out.Excludes = []string{}
	for _, x := range ex {
		pat, ok := x.(string)
		if !ok {
			return out, false, verr("excludes: text only")
		}
		pat = strings.Trim(strings.TrimSpace(pat), "/")
		if pat == "" {
			continue
		}
		if len([]rune(pat)) > 200 || strings.Contains(pat, "\x00") || strings.HasPrefix(pat, "..") ||
			strings.Contains("/"+pat+"/", "/../") {
			r := []rune(pat)
			if len(r) > 40 {
				r = r[:40]
			}
			return out, false, verr("excludes: invalid pattern %s", string(r))
		}
		out.Excludes = append(out.Excludes, pat)
	}
	for _, k := range []string{"pre_cmd", "post_cmd"} {
		v, ok := get(k, "").(string)
		if !ok || len([]rune(v)) > appCmdMax || strings.Contains(v, "\x00") {
			return out, false, verr("%s: at most %d characters", k, appCmdMax)
		}
		if k == "pre_cmd" {
			out.PreCmd = strings.TrimSpace(v)
		} else {
			out.PostCmd = strings.TrimSpace(v)
		}
	}
	rc, ok := get("retention_count", 0.0).(float64)
	if !ok {
		return out, false, verr("retention_count: expected a number")
	}
	if rc < 0 || rc > 100 {
		return out, false, verr("retention_count: must be between 0 and 100")
	}
	out.RetentionCount = int(rc)
	return out, auto, nil
}

const rcloneConfMax = 256 * 1024

// ValidRcloneConf returns the text to write to rclone.conf.
func ValidRcloneConf(text any) (string, error) {
	s, ok := text.(string)
	if !ok || len([]rune(s)) > rcloneConfMax || strings.Contains(s, "\x00") {
		return "", verr("rclone.conf: invalid or too large")
	}
	return strings.TrimSpace(s) + "\n", nil
}

// ---- Python-compatible canonical JSON ----

// CanonicalJSON encodes v like Python json.dumps(v, sort_keys=True, separators=(",", ":")):
// ASCII only (\uXXXX escapes), keys sorted. Used for the manifest signature, so a manifest signed by
// one server verifies on the other. Numbers should be json.Number to keep their text.
func CanonicalJSON(v any) []byte {
	var b bytes.Buffer
	canon(&b, v)
	return b.Bytes()
}

func canon(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case json.Number:
		b.WriteString(x.String())
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e16 {
			b.WriteString(strconv.FormatFloat(x, 'f', 1, 64))
		} else {
			b.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
		}
	case int:
		b.WriteString(strconv.Itoa(x))
	case string:
		pyString(b, x)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			canon(b, e)
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			pyString(b, k)
			b.WriteByte(':')
			canon(b, x[k])
		}
		b.WriteByte('}')
	default:
		// other types (structs): through encoding/json, then canonicalised
		raw, _ := json.Marshal(x)
		var y any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		_ = d.Decode(&y)
		canon(b, y)
	}
}

func pyString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20 || (r >= 0x7f && r < 0x10000):
				fmt.Fprintf(b, `\u%04x`, r)
			case r >= 0x10000:
				r1, r2 := utf16.EncodeRune(r)
				fmt.Fprintf(b, `\u%04x\u%04x`, r1, r2)
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
