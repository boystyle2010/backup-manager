package httpapi

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
)

// writeJSON sends v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fail sends {"detail": msg} (the FastAPI error shape the UI reads).
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"detail": msg})
}

var ok = map[string]bool{"ok": true}

const maxBody = 1 << 20

// body is a decoded JSON object with typed getters. A wrong type or a missing required
// key makes the request invalid (422), like the Pydantic models in app/main.py.
type body struct {
	m   map[string]any
	bad bool
}

func readBody(r *http.Request) *body {
	b := &body{m: map[string]any{}}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		b.bad = true
		return b
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return b
	}
	if err := json.Unmarshal(raw, &b.m); err != nil || b.m == nil {
		b.bad = true
		b.m = map[string]any{}
	}
	return b
}

// str returns a string field; required=false gives def when missing or null.
func (b *body) str(key string, required bool, def string) string {
	v, present := b.m[key]
	if !present || v == nil {
		if required {
			b.bad = true
		}
		return def
	}
	s, isStr := v.(string)
	if !isStr {
		b.bad = true
	}
	return s
}

func (b *body) boolean(key string, def bool) bool {
	v, present := b.m[key]
	if !present || v == nil {
		return def
	}
	x, isBool := v.(bool)
	if !isBool {
		b.bad = true
	}
	return x
}

// invalid answers 422 when the body did not match.
func (b *body) invalid(w http.ResponseWriter) bool {
	if b.bad {
		fail(w, http.StatusUnprocessableEntity, "invalid_request")
	}
	return b.bad
}

// queryBool reads a FastAPI-style bool query value (true/1/yes/on).
func queryBool(r *http.Request, key string) bool {
	switch strings.ToLower(r.URL.Query().Get(key)) {
	case "1", "true", "yes", "on", "t", "y":
		return true
	}
	return false
}

func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// quote = urllib.parse.quote(s, safe): percent-encode every byte except unreserved
// characters and the ones in safe.
func quote(s, safe string) string {
	const hexd = "0123456789ABCDEF"
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte("_.-~", c) >= 0 || strings.IndexByte(safe, c) >= 0 {
			sb.WriteByte(c)
			continue
		}
		sb.WriteByte('%')
		sb.WriteByte(hexd[c>>4])
		sb.WriteByte(hexd[c&15])
	}
	return sb.String()
}

// redirect sends a 302 with Location quoted the way Starlette's RedirectResponse does.
func redirect(w http.ResponseWriter, url string) {
	w.Header().Set("Location", quote(url, ":/%#?=@[]!$&'()*+,;"))
	w.WriteHeader(http.StatusFound)
}
