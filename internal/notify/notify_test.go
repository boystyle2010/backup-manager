package notify

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boystyle2010/backup-manager/internal/settings"
)

func TestShouldSend(t *testing.T) {
	s := settings.S{"notify_ntfy_url": "http://x"}
	for _, c := range []struct {
		mode, level string
		want        bool
	}{{"errors", "ok", false}, {"errors", "warn", true}, {"errors", "error", true}, {"always", "ok", true}, {"off", "error", false}, {"", "error", true}} {
		s["notify_on"] = c.mode
		if got := ShouldSend(s, c.level); got != c.want {
			t.Errorf("%s/%s = %v", c.mode, c.level, got)
		}
	}
	if ShouldSend(settings.S{"notify_on": "always"}, "error") {
		t.Error("no channel configured")
	}
}

func TestSend(t *testing.T) {
	var got []*http.Request
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got, bodies = append(got, r), append(bodies, string(b))
		if strings.HasSuffix(r.URL.Path, "/fail") {
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	s := settings.S{"notify_ntfy_url": srv.URL + "/topic", "notify_ntfy_token": "tk_secret",
		"notify_webhook_url": srv.URL + "/hook", "notify_discord_webhook": srv.URL + "/fail"}
	res := Send(s, "Sao lưu thất bại", "chi tiết", "error", "backup", map[string]any{"items": []any{"a"}})
	if res["ntfy"] != "ok" || res["webhook"] != "ok" || res["discord"] != "HTTP Error 500: Internal Server Error" {
		t.Fatalf("results %v", res)
	}
	for i, r := range got {
		switch r.URL.Path {
		case "/topic":
			title, _ := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Title"), "=?UTF-8?B?"), "?="))
			if string(title) != "Sao lưu thất bại" || r.Header.Get("Priority") != "high" || r.Header.Get("Authorization") != "Bearer tk_secret" {
				t.Errorf("ntfy headers %v", r.Header)
			}
		case "/hook":
			var m map[string]any
			json.Unmarshal([]byte(bodies[i]), &m)
			if m["event"] != "backup" || m["level"] != "error" || m["items"] == nil {
				t.Errorf("webhook body %s", bodies[i])
			}
		}
	}
}

// A failing secret URL is never echoed back (it is shown in the UI and the log).
func TestSendNeverLeaksSecrets(t *testing.T) {
	secret := "http://127.0.0.1:1/api/webhooks/123/very-secret-token"
	res := Send(settings.S{"notify_discord_webhook": secret}, "t", "m", "error", "backup", nil)
	if res["discord"] == "ok" || strings.Contains(res["discord"], "very-secret-token") {
		t.Fatalf("result %q", res["discord"])
	}
}
