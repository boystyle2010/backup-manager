package parity

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/boystyle2010/backup-manager/internal/auth"
)

func TestHealthAndSecurityHeaders(t *testing.T) {
	s := start(t)
	r := s.get("/api/health")
	expect(t, r, 200, "health")
	if r.json(t)["status"] != "ok" {
		t.Fatal(string(r.body))
	}
	h := r.Header
	for k, v := range map[string]string{
		"X-Content-Type-Options": "nosniff", "Referrer-Policy": "same-origin",
		"X-Frame-Options": "SAMEORIGIN", "Cache-Control": "no-store",
	} {
		if h.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, h.Get(k), v)
		}
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.HasSuffix(csp, "frame-ancestors 'self'") {
		t.Errorf("CSP %q", csp)
	}
}

func TestEmbedOrigins(t *testing.T) {
	s := start(t, "EMBED_ORIGINS=https://home.example.lan, javascript:alert(1)")
	h := s.get("/api/health").Header
	if h.Get("X-Frame-Options") != "" {
		t.Error("X-Frame-Options must be dropped when EMBED_ORIGINS is set")
	}
	if !strings.HasSuffix(h.Get("Content-Security-Policy"), "frame-ancestors 'self' https://home.example.lan") {
		t.Errorf("CSP %q", h.Get("Content-Security-Policy"))
	}
}

func TestSetupFlow(t *testing.T) {
	s := start(t)
	st := s.get("/api/auth/status").json(t)
	if st["mode"] != "setup" || st["setup_required"] != true || st["logged_in"] != false || st["version"] != "parity" {
		t.Fatalf("status %v", st)
	}
	expect(t, s.get("/api/auth/security"), 401, "api without session")
	r := s.get("/")
	expect(t, r, 302, "index without session")
	if r.Header.Get("Location") != "/login?rd=/" {
		t.Errorf("Location %q", r.Header.Get("Location"))
	}
	r = s.get("/settings?tab=a&b=1")
	if loc := r.Header.Get("Location"); loc != "/login?rd=/settings%3Ftab%3Da%26b%3D1" {
		t.Errorf("Location %q", loc)
	}
	expect(t, s.do("POST", "/api/login", map[string]any{"username": "a", "password": "b"}), 409, "login before setup")

	expect(t, s.do("POST", "/api/auth/setup", map[string]any{"username": "admin", "password": "password1"}, noCSRF()), 403, "setup without CSRF header")
	r = s.do("POST", "/api/auth/setup", map[string]any{"username": "bad name", "password": "password1"})
	if r.StatusCode != 400 || r.detail() != "bad_username" {
		t.Fatalf("bad username: %d %s", r.StatusCode, r.body)
	}
	r = s.do("POST", "/api/auth/setup", map[string]any{"username": "admin", "password": "short"})
	if r.StatusCode != 400 || r.detail() != "weak_password" {
		t.Fatalf("weak password: %d %s", r.StatusCode, r.body)
	}
	expect(t, s.do("POST", "/api/auth/setup", map[string]any{"username": "admin"}), 422, "setup without password")

	c := s.setup("admin", "password1")
	r = s.do("POST", "/api/auth/setup", map[string]any{"username": "evil", "password": "password2"})
	if r.StatusCode != 409 || r.detail() != "already_configured" {
		t.Fatalf("second setup: %d %s", r.StatusCode, r.body)
	}
	st = s.get("/api/auth/status", cookie(c)).json(t)
	if st["mode"] != "stored" || st["logged_in"] != true || st["can_change_password"] != true {
		t.Fatalf("status after setup %v", st)
	}
	fi, err := os.Stat(s.root + "/.auth.json")
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf(".auth.json: %v %v", err, fi)
	}
	expect(t, s.get("/", cookie(c)), 200, "index with session")
	expect(t, s.get("/settings", cookie(c)), 200, "settings with session")
	r = s.get("/login", cookie(c))
	if r.StatusCode != 302 || r.Header.Get("Location") != "/" {
		t.Fatalf("login page when signed in: %d %q", r.StatusCode, r.Header.Get("Location"))
	}

	r = s.do("POST", "/api/logout", nil, cookie(c))
	expect(t, r, 200, "logout")
	if lc := r.sessionCookie(); lc == nil || lc.Value != "" {
		t.Error("logout must clear the cookie")
	}
	expect(t, s.get("/api/auth/security", cookie(c)), 401, "cookie after logout")
}

func TestLogin(t *testing.T) {
	s := start(t)
	s.setup("Admin", "password1")
	expect(t, s.login("admin", "wrong-pass", nil), 401, "wrong password")
	r := s.login(" ADMIN ", "password1", map[string]any{"remember": false})
	expect(t, r, 200, "login (user name is case-insensitive)")
	c := r.sessionCookie()
	if c == nil || c.MaxAge != 86400 || !c.HttpOnly || c.Path != "/" {
		t.Fatalf("cookie %+v", c)
	}
	if !strings.Contains(strings.ToLower(r.Header.Get("Set-Cookie")), "samesite=lax") {
		t.Errorf("Set-Cookie %q", r.Header.Get("Set-Cookie"))
	}
	r = s.login("admin", "password1", nil)
	if c := r.sessionCookie(); c == nil || c.MaxAge != 30*86400 {
		t.Fatalf("remember cookie %+v", c)
	}
}

// 3 failures lock an IP for LOGIN_LOCK_SECONDS (stored in whole seconds, so tests use 2 s); 3 more after that block an unknown IP for good.
// A known (signed in before) or trusted IP is only ever locked. Locks and blocks go to the history.
func TestAccessGuard(t *testing.T) {
	s := start(t, "LOGIN_LOCK_SECONDS=2", "TRUSTED_PROXIES=127.0.0.1", "TRUSTED_PROXY_HEADER=X-Real-IP")
	c := s.setup("admin", "password1")
	from := func(ip string) opt { return header("X-Real-IP", ip) }
	login := func(ip, pw string) resp {
		return s.do("POST", "/api/login", map[string]any{"username": "admin", "password": pw}, from(ip))
	}
	const stranger = "203.0.113.5"
	for i := 0; i < 3; i++ {
		expect(t, login(stranger, "wrong"), 401, "wrong password")
	}
	r := login(stranger, "password1")
	if r.StatusCode != 429 || r.detail() != "too_many_attempts" {
		t.Fatalf("locked: %d %s", r.StatusCode, r.body)
	}
	expect(t, login("198.51.100.1", "password1"), 200, "another IP is not locked")
	sec := s.get("/api/auth/security", cookie(c)).json(t)
	bl := sec["blocked_ips"].([]any)
	if len(bl) != 1 || bl[0].(map[string]any)["ip"] != stranger || bl[0].(map[string]any)["until"] == nil {
		t.Fatalf("blocked_ips while locked: %v", bl)
	}
	if sec["this_ip"] != "127.0.0.1" {
		t.Errorf("this_ip %v", sec["this_ip"])
	}
	if ip := s.get("/api/auth/security", cookie(c), header("X-Forwarded-For", stranger)).json(t)["this_ip"]; ip != "127.0.0.1" {
		t.Fatalf("xff ignored: %v", ip)
	}
	if ip := s.get("/api/auth/security", cookie(c), header("X-Real-IP", "not-an-ip")).json(t)["this_ip"]; ip != "127.0.0.1" {
		t.Fatalf("non-ip header: %v", ip)
	}
	time.Sleep(2200 * time.Millisecond)
	for i := 0; i < 3; i++ {
		expect(t, login(stranger, "wrong"), 401, "wrong password after the lock")
	}
	r = login(stranger, "password1")
	if r.StatusCode != 403 || r.detail() != "ip_blocked" {
		t.Fatalf("blocked: %d %s", r.StatusCode, r.body)
	}
	if st := s.get("/api/auth/status", from(stranger)).json(t); st["blocked"] != true {
		t.Fatalf("status must tell a blocked IP: %v", st)
	}
	if st := s.get("/api/auth/status").json(t); st["blocked"] != false {
		t.Fatalf("status of another IP: %v", st)
	}
	expect(t, s.get("/api/auth/security", cookie(c), from(stranger)), 403, "a blocked IP gets nothing, even with a cookie")
	items := s.get("/api/history?kind=security", cookie(c)).json(t)["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["title"] != "ip_blocked "+stranger || items[1].(map[string]any)["title"] != "ip_locked "+stranger {
		t.Fatalf("history %v", items)
	}
	bl = s.get("/api/auth/security", cookie(c)).json(t)["blocked_ips"].([]any)
	if len(bl) != 1 || bl[0].(map[string]any)["until"] != nil || bl[0].(map[string]any)["reason"] != "login" {
		t.Fatalf("blocked_ips: %v", bl)
	}
	expect(t, s.do("DELETE", "/api/auth/blocked-ips/not-an-ip!", nil, cookie(c)), 400, "bad ip")
	expect(t, s.do("DELETE", "/api/auth/blocked-ips/"+stranger+"?trust=true", nil, cookie(c)), 200, "unblock + trust")
	expect(t, login(stranger, "password1"), 200, "unblocked")
	// trusted / known: locked again and again, never blocked
	for round := 0; round < 2; round++ {
		for i := 0; i < 3; i++ {
			login(stranger, "wrong")
		}
		if r := login(stranger, "password1"); r.StatusCode != 429 {
			t.Fatalf("known IP round %d: %d %s", round, r.StatusCode, r.body)
		}
		time.Sleep(2200 * time.Millisecond)
	}
	expect(t, login(stranger, "password1"), 200, "known IP after the lock")
	if items := s.get("/api/history?kind=security", cookie(c)).json(t)["items"].([]any); items[2].(map[string]any)["title"] != "ip_unblocked "+stranger {
		t.Fatalf("unblock not in history: %v", items)
	}
}

func TestCSRFAndCookiePath(t *testing.T) {
	s := start(t)
	c := s.setup("admin", "password1")
	expect(t, s.do("POST", "/api/auth/sessions/revoke-others", nil, cookie(c), header("Sec-Fetch-Site", "cross-site")), 403, "cross-site")
	expect(t, s.do("POST", "/api/auth/sessions/revoke-others", nil, cookie(c), noCSRF()), 403, "no CSRF header")
	expect(t, s.do("POST", "/api/auth/sessions/revoke-others", nil, cookie(c)), 200, "same-site")

	r := s.do("POST", "/api/login", map[string]any{"username": "admin", "password": "password1"}, header("X-Forwarded-Prefix", "/proxy/backup-1"))
	if c := r.sessionCookie(); c == nil || c.Path != "/proxy/backup-1/" {
		t.Fatalf("proxy cookie path: %+v", c)
	}
	r = s.do("POST", "/api/login", map[string]any{"username": "admin", "password": "password1"}, header("X-Forwarded-Prefix", "/evil/../x"))
	if c := r.sessionCookie(); c == nil || c.Path != "/" {
		t.Fatalf("bad prefix must fall back to /: %+v", c)
	}
	r = s.do("POST", "/api/login", map[string]any{"username": "admin", "password": "password1"}, header("X-Forwarded-Proto", "https"))
	if c := r.sessionCookie(); c == nil || !c.Secure {
		t.Fatalf("https cookie must be Secure: %+v", c)
	}
}

func TestPasswordChangeEndsSessions(t *testing.T) {
	s := start(t)
	c := s.setup("admin", "password1")
	other := s.login("admin", "password1", nil).sessionCookie().Value
	r := s.do("POST", "/api/auth/password", map[string]any{"current_password": "nope", "new_password": "password2"}, cookie(c))
	expect(t, r, 400, "wrong current password")
	r = s.do("POST", "/api/auth/password", map[string]any{"current_password": "password1", "new_password": "short"}, cookie(c))
	if r.StatusCode != 400 || r.detail() != "weak_password" {
		t.Fatalf("weak new password: %d %s", r.StatusCode, r.body)
	}
	r = s.do("POST", "/api/auth/password", map[string]any{"current_password": "password1", "new_password": "password2"}, cookie(c))
	expect(t, r, 200, "change password")
	nc := r.sessionCookie().Value
	expect(t, s.get("/api/auth/security", cookie(c)), 401, "old cookie")
	expect(t, s.get("/api/auth/security", cookie(other)), 401, "other device")
	expect(t, s.get("/api/auth/security", cookie(nc)), 200, "new cookie")
	expect(t, s.login("admin", "password1", nil), 401, "old password")
	expect(t, s.login("admin", "password2", nil), 200, "new password")
}

func TestDevices(t *testing.T) {
	s := start(t)
	c := s.setup("admin", "password1")
	other := s.login("admin", "password1", nil).sessionCookie().Value
	sec := s.get("/api/auth/security", cookie(c)).json(t)
	sessions := sec["sessions"].([]any)
	if len(sessions) != 2 || sec["can_manage"] != true {
		t.Fatalf("security %v", sec)
	}
	var otherID string
	current := 0
	for _, x := range sessions {
		m := x.(map[string]any)
		if m["current"] == true {
			current++
		} else {
			otherID = m["id"].(string)
		}
		for _, k := range []string{"created", "last_seen", "exp", "ip", "ua"} {
			if _, ok := m[k]; !ok {
				t.Errorf("session without %s", k)
			}
		}
	}
	if current != 1 {
		t.Fatalf("current = %d", current)
	}
	expect(t, s.do("DELETE", "/api/auth/sessions/not-an-id", nil, cookie(c)), 400, "bad session id")
	r := s.do("DELETE", "/api/auth/sessions/"+otherID, nil, cookie(c))
	expect(t, r, 200, "revoke")
	if r.json(t)["self"] != false {
		t.Error("self should be false")
	}
	expect(t, s.get("/api/auth/security", cookie(other)), 401, "revoked device")
	third := s.login("admin", "password1", nil).sessionCookie().Value
	expect(t, s.do("POST", "/api/auth/sessions/revoke-others", nil, cookie(c)), 200, "revoke others")
	expect(t, s.get("/api/auth/security", cookie(third)), 401, "revoked by revoke-others")
	expect(t, s.get("/api/auth/security", cookie(c)), 200, "current device kept")
}

func TestTwoStepVerification(t *testing.T) {
	s := start(t, "LOGIN_LOCK_SECONDS=2")
	c := s.setup("admin", "password1")
	r := s.do("POST", "/api/auth/2fa/begin", map[string]any{"password": "wrong"}, cookie(c))
	if r.StatusCode != 400 || r.detail() != "bad_password" {
		t.Fatalf("begin with wrong password: %d %s", r.StatusCode, r.body)
	}
	r = s.do("POST", "/api/auth/2fa/begin", map[string]any{"password": "password1"}, cookie(c))
	expect(t, r, 200, "begin")
	b := r.json(t)
	secret := b["secret"].(string)
	if uri := b["uri"].(string); !strings.HasPrefix(uri, "otpauth://totp/Backup%20Manager%3Aadmin?secret="+secret) {
		t.Errorf("uri %q", uri)
	}
	step := time.Now().Unix() / 30
	code := func(st int64) string { c, _ := auth.TOTPCode(secret, st); return c }
	r = s.do("POST", "/api/auth/2fa/confirm", map[string]any{"code": "000000"}, cookie(c))
	if code(step) != "000000" && code(step-1) != "000000" && code(step+1) != "000000" {
		expect(t, r, 400, "confirm with wrong code")
	}
	r = s.do("POST", "/api/auth/2fa/confirm", map[string]any{"code": code(step - 1)}, cookie(c))
	expect(t, r, 200, "confirm")
	rec := r.json(t)["recovery_codes"].([]any)
	if len(rec) != 8 || !regexp.MustCompile(`^[0-9a-f]{16}-[0-9a-f]{16}$`).MatchString(rec[0].(string)) {
		t.Fatalf("recovery codes %v", rec)
	}
	if s.get("/api/auth/status").json(t)["totp"] != true {
		t.Fatal("status.totp should be true")
	}
	r = s.login("admin", "password1", nil)
	if r.StatusCode != 401 || r.detail() != "totp_required" {
		t.Fatalf("login without code: %d %s", r.StatusCode, r.body)
	}
	r = s.login("admin", "password1", map[string]any{"code": code(step - 1)})
	if r.StatusCode != 401 || r.detail() != "totp_invalid" {
		t.Fatalf("reused code: %d %s", r.StatusCode, r.body)
	}
	time.Sleep(2200 * time.Millisecond) // 3 failures so far (bad password, wrong code, reused code): wait out the lock
	expect(t, s.login("admin", "password1", map[string]any{"code": code(step)}), 200, "login with code")
	expect(t, s.login("admin", "password1", map[string]any{"code": rec[0]}), 200, "login with recovery code")
	expect(t, s.login("admin", "password1", map[string]any{"code": rec[0]}), 401, "recovery code reused")
	sec := s.get("/api/auth/security", cookie(c)).json(t)["totp"].(map[string]any)
	if sec["enabled"] != true || sec["recovery_left"] != float64(7) {
		t.Fatalf("totp status %v", sec)
	}
	r = s.do("POST", "/api/auth/2fa/disable", map[string]any{"password": "password1", "code": "123"}, cookie(c))
	expect(t, r, 400, "disable with bad code")
	r = s.do("POST", "/api/auth/2fa/disable", map[string]any{"password": "password1", "code": rec[1]}, cookie(c))
	expect(t, r, 200, "disable")
	expect(t, s.login("admin", "password1", nil), 200, "login after disable")
}

func TestAPITokens(t *testing.T) {
	s := start(t)
	c := s.setup("admin", "password1")
	expect(t, s.do("POST", "/api/auth/tokens", map[string]any{"name": "", "scope": "read"}, cookie(c)), 400, "empty name")
	expect(t, s.do("POST", "/api/auth/tokens", map[string]any{"name": "x", "scope": "admin"}, cookie(c)), 400, "bad scope")
	read := s.do("POST", "/api/auth/tokens", map[string]any{"name": "HA", "scope": "read", "password": "password1"}, cookie(c)).json(t)["token"].(string)
	backup := s.do("POST", "/api/auth/tokens", map[string]any{"name": "cron", "password": "password1"}, cookie(c)).json(t)["token"].(string)
	if !strings.HasPrefix(read, "cbm_") {
		t.Fatal(read)
	}
	bearer := func(tok string) opt { return func(r *httpRequest) { r.Header.Set("Authorization", "Bearer "+tok) } }
	expect(t, s.get("/api/health", bearer(read)), 200, "read token, health")
	expect(t, s.get("/api/auth/security", bearer(read)), 403, "read token outside scope")
	expect(t, s.do("POST", "/api/backup-batch", map[string]any{"app_names": []string{"x"}}, bearer(read), noCSRF()), 403, "read token cannot back up")
	expect(t, s.get("/api/health", bearer("cbm_nope")), 401, "unknown token")
	r := s.do("POST", "/api/backup/some-app", nil, bearer(backup), noCSRF())
	if r.StatusCode == 401 || r.StatusCode == 403 {
		t.Fatalf("backup token must reach POST /api/backup/{app}: %d", r.StatusCode)
	}
	expect(t, s.do("POST", "/api/auth/tokens", map[string]any{"name": "x"}, bearer(backup), noCSRF()), 403, "token cannot make tokens")

	toks := s.get("/api/auth/security", cookie(c)).json(t)["tokens"].([]any)
	if len(toks) != 2 {
		t.Fatalf("tokens %v", toks)
	}
	first := toks[0].(map[string]any)
	if _, leaked := first["hash"]; leaked {
		t.Fatal("token hash must not be returned")
	}
	if first["last_used"] == nil {
		t.Error("last_used should be set after use")
	}
	expect(t, s.do("DELETE", "/api/auth/tokens/"+first["id"].(string), nil, cookie(c)), 200, "revoke token")
	expect(t, s.get("/api/health", bearer(read)), 401, "revoked token")
}

func TestDamagedConfigFailsClosed(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".auth.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "settings.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := startOn(t, root)
	h := s.get("/api/health")
	expect(t, h, 200, "health stays up")
	if string(h.body) != "{\"status\":\"ok\"}\n" && !strings.Contains(string(h.body), `"status":"ok"`) {
		t.Fatalf("health body %s", h.body)
	}
	if strings.Contains(string(h.body), ".auth.json") || strings.Contains(string(h.body), "settings.json") {
		t.Fatalf("health names a damaged file: %s", h.body)
	}
	st := s.get("/api/auth/status")
	if st.StatusCode != 503 || !strings.Contains(st.detail(), ".auth.json") || !strings.Contains(st.detail(), "settings.json") {
		t.Fatalf("status %d %s", st.StatusCode, st.body)
	}
	m := st.json(t)
	codes, _ := m["codes"].([]any)
	if m["code"] != "auth_damaged,settings_damaged" || len(codes) != 2 || codes[0] != "auth_damaged" || codes[1] != "settings_damaged" {
		t.Fatalf("codes %v", m)
	}
	page := s.get("/login")
	if page.StatusCode != 503 || !strings.Contains(string(page.body), ".auth.json") {
		t.Fatalf("login page %d %s", page.StatusCode, page.body)
	}
	if !strings.Contains(s.log.String(), "scheduler and retention are not started") {
		t.Fatalf("scheduler still started:\n%s", s.log)
	}
}

func TestEnvIgnoresDamagedAuthFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".auth.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startOn(t, root, "ADMIN_USER=boss", "ADMIN_PASS=env-password")
	st := s.get("/api/auth/status")
	expect(t, st, 200, "env status despite damaged auth file")
	if st.json(t)["mode"] != "env" {
		t.Fatalf("status %s", st.body)
	}
	expect(t, s.do("POST", "/api/auth/setup", map[string]any{"username": "x", "password": "password1"}), 409, "setup stays closed")
	expect(t, s.login("boss", "env-password", nil), 200, "env login")
	if strings.Contains(s.log.String(), "scheduler and retention are not started") {
		t.Fatal("env mode must still run scheduler when only .auth.json is damaged")
	}
}

func TestDisabledIgnoresDamagedAuthFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".auth.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := startOn(t, root, "AUTH_DISABLED=1")
	st := s.get("/api/auth/status")
	expect(t, st, 200, "disabled status")
	if st.json(t)["mode"] != "disabled" {
		t.Fatalf("status %s", st.body)
	}
	expect(t, s.get("/api/auth/security"), 200, "api stays open")
}

func TestUnknownOnlySettingsAreDamaged(t *testing.T) {
	root := t.TempDir()
	body := []byte(`{"username":123}`)
	if err := os.WriteFile(filepath.Join(root, "settings.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	s := startOn(t, root, "AUTH_DISABLED=1")
	r := s.get("/api/overview")
	if r.StatusCode != 503 {
		t.Fatalf("overview %d %s", r.StatusCode, r.body)
	}
	m := r.json(t)
	if m["code"] != "settings_damaged" {
		t.Fatalf("code %v", m)
	}
	codes, _ := m["codes"].([]any)
	if len(codes) != 1 || codes[0] != "settings_damaged" {
		t.Fatalf("codes %v", m["codes"])
	}
	files, _ := m["files"].([]any)
	if len(files) != 1 || files[0] != "settings.json" {
		t.Fatalf("files %v", m["files"])
	}
	got, err := os.ReadFile(filepath.Join(root, "settings.json"))
	if err != nil || string(got) != string(body) {
		t.Fatalf("file changed to %q (%v)", got, err)
	}
	h := s.get("/api/health")
	expect(t, h, 200, "health")
	if strings.Contains(string(h.body), "settings") {
		t.Fatalf("health leaked: %s", h.body)
	}
}

func TestAccountPasswordForSecrets(t *testing.T) {
	s := start(t, "LOGIN_LOCK_SECONDS=2")
	c := s.setup("admin", "password1")
	ck := cookie(c)
	expect(t, s.do("POST", "/api/settings", map[string]any{"schedule_enabled": true, "schedule": "15 4 * * *"}, ck), 200, "schedule needs no password")
	expect(t, s.do("POST", "/api/settings", map[string]any{"encryption_enabled": true, "encryption_password": "secret-pass", "password": "password1"}, ck), 200, "encryption with password")
	expect(t, s.do("POST", "/api/settings", map[string]any{"retention_count": 4}, ck), 200, "retention still needs no password")
	expect(t, s.do("POST", "/api/recovery-key/export", map[string]any{"passphrase": "long enough", "password": "password1"}, ck), 200, "export")
	expect(t, s.get("/api/rclone/config", ck, header("X-Cbm-Password", "password1")), 200, "rclone with password")
	expect(t, s.do("POST", "/api/auth/tokens", map[string]any{"name": "n", "scope": "read", "password": "password1"}, ck), 200, "token")
	expect(t, s.do("POST", "/api/auth/homeos-link", map[string]any{"password": "password1"}, ck), 200, "link")
	expect(t, s.do("DELETE", "/api/auth/homeos-link", map[string]any{"password": "password1"}, ck), 200, "unlink")
	bad := func(name string) {
		t.Helper()
		var r resp
		switch name {
		case "encryption":
			r = s.do("POST", "/api/settings", map[string]any{"encryption_password": "other-pass"}, ck)
		case "export":
			r = s.do("POST", "/api/recovery-key/export", map[string]any{"passphrase": "long enough"}, ck)
		case "rclone":
			r = s.get("/api/rclone/config", ck)
		case "unlink":
			r = s.do("DELETE", "/api/auth/homeos-link", nil, ck)
		default:
			r = s.do("POST", "/api/auth/tokens", map[string]any{"name": "x", "scope": "read"}, ck)
		}
		if r.StatusCode != 400 || r.detail() != "bad_password" {
			t.Fatalf("%s without password: %d %s", name, r.StatusCode, r.body)
		}
	}
	bad("encryption")
	bad("export")
	bad("rclone") // third failure locks the IP; this response is still 400
	time.Sleep(2200 * time.Millisecond)
	bad("unlink")
	bad("token")
}

func homeosTicket(code string, claims map[string]any) string {
	b, _ := json.Marshal(claims)
	p := base64.RawURLEncoding.EncodeToString(b)
	return "v1." + p + "." + base64.RawURLEncoding.EncodeToString(hmacSHA256([]byte(code), []byte("v1."+p)))
}

func TestHomeOSSignIn(t *testing.T) {
	s := start(t)
	c := s.setup("admin", "password1")
	expect(t, s.do("POST", "/api/auth/homeos-link", map[string]any{"password": "x"}, cookie(c)), 400, "link with bad password")
	code := s.do("POST", "/api/auth/homeos-link", map[string]any{"password": "password1"}, cookie(c)).json(t)["code"].(string)
	if !strings.HasPrefix(code, "hos_") {
		t.Fatal(code)
	}
	now := time.Now().Unix()
	tk := homeosTicket(code, map[string]any{"iss": "homeos", "user": "me", "iat": now, "exp": now + 60, "nonce": "nonce-0123456789ab"})
	path := "/api/auth/homeos?ticket=" + url.QueryEscape(tk) + "&next=" + url.QueryEscape("/settings#security")
	r := s.get(path)
	if r.StatusCode != 302 || r.Header.Get("Location") != "/settings#security" || r.sessionCookie() == nil {
		t.Fatalf("ticket sign-in: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	if r.Header.Get("Referrer-Policy") != "no-referrer" || r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", r.Header)
	}
	expect(t, s.get("/api/auth/security", cookie(r.sessionCookie().Value)), 200, "session from ticket")
	r = s.get(path)
	if r.StatusCode != 302 || r.Header.Get("Location") != "/login?rd=/settings%23security" || r.sessionCookie() != nil {
		t.Fatalf("replayed ticket: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	tk = homeosTicket(code, map[string]any{"iss": "homeos", "iat": now, "exp": now + 60, "nonce": "nonce-0123456789cd"})
	r = s.get("/api/auth/homeos?ticket=" + url.QueryEscape(tk) + "&next=" + url.QueryEscape("//evil.example"))
	if r.Header.Get("Location") != "/" {
		t.Fatalf("open redirect: %q", r.Header.Get("Location"))
	}
	expect(t, s.do("DELETE", "/api/auth/homeos-link", map[string]any{"password": "password1"}, cookie(c)), 200, "unlink")
	if s.get("/api/auth/security", cookie(c)).json(t)["homeos"].(map[string]any)["enabled"] != false {
		t.Fatal("link still enabled")
	}
}

func TestEnvAccount(t *testing.T) {
	s := start(t, "ADMIN_USER=boss", "ADMIN_PASS=env-password")
	st := s.get("/api/auth/status").json(t)
	if st["mode"] != "env" || st["can_change_password"] != false {
		t.Fatalf("status %v", st)
	}
	expect(t, s.do("POST", "/api/auth/setup", map[string]any{"username": "x", "password": "password1"}), 409, "setup in env mode")
	expect(t, s.login("admin", "env-password", nil), 401, "wrong user")
	r := s.login("boss", "env-password", nil)
	expect(t, r, 200, "env login")
	c := r.sessionCookie().Value
	expect(t, s.do("POST", "/api/auth/password", map[string]any{"current_password": "env-password", "new_password": "password2"}, cookie(c)), 400, "password change in env mode")
}

func TestAuthDisabled(t *testing.T) {
	s := start(t, "AUTH_DISABLED=1")
	if s.get("/api/auth/status").json(t)["mode"] != "disabled" {
		t.Fatal("mode")
	}
	expect(t, s.get("/api/auth/security"), 200, "api open")
	expect(t, s.get("/"), 200, "index open")
	if r := s.get("/login"); r.StatusCode != 302 || r.Header.Get("Location") != "/" {
		t.Fatalf("login page: %d", r.StatusCode)
	}
}

func TestStaticAndManifest(t *testing.T) {
	s := start(t)
	r := s.get("/static/js/api.js")
	expect(t, r, 200, "static file")
	if r.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("unversioned Cache-Control %q", r.Header.Get("Cache-Control"))
	}
	if r = s.get("/static/js/api.js?v=abc"); !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("versioned Cache-Control %q", r.Header.Get("Cache-Control"))
	}
	if r = s.get("/static/js/"); r.StatusCode == 200 {
		t.Errorf("directory listing served")
	}
	if r = s.get("/static/%2e%2e/login.html"); r.StatusCode == 200 {
		t.Errorf("path traversal served a file")
	}
	m := s.get("/manifest.json").json(t)
	if m["start_url"] != "./" || m["name"] != "Backup Manager" {
		t.Errorf("manifest %v", m)
	}
	c := s.setup("admin", "password1")
	html := string(s.get("/", cookie(c)).body)
	if !regexp.MustCompile(`src="static/js/[a-z]+\.js\?v=[0-9a-f]{10}"`).MatchString(html) {
		t.Error("static links in the page are not versioned")
	}
}
