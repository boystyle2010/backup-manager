package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/boystyle2010/backup-manager/internal/store"
)

func newStore(t *testing.T, o Options) *Store {
	t.Helper()
	o.DataDir = t.TempDir()
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Same value as hashlib.scrypt in app/auth.py.
func TestScryptMatchesPython(t *testing.T) {
	h, err := hashPassword("password1", "00112233445566778899aabbccddeeff")
	if err != nil {
		t.Fatal(err)
	}
	if h != "9ed27133d5ca82e95cac017fcd398e1cbbb85c1d0586b0eacc696928c50205e1" {
		t.Fatalf("scrypt mismatch: %s", h)
	}
}

// RFC 6238 appendix B, SHA-1, T = 59 s -> 94287082 (last 6 digits).
func TestTOTPRFCVector(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	c, err := TOTPCode(secret, 59/30)
	if err != nil || c != "287082" {
		t.Fatalf("got %q %v", c, err)
	}
}

func TestSetupLoginSessions(t *testing.T) {
	s := newStore(t, Options{})
	if s.Mode() != "setup" {
		t.Fatal(s.Mode())
	}
	if !s.CreateFirstAccount(" admin ", "password1") || s.CreateFirstAccount("x", "password2") {
		t.Fatal("first account")
	}
	if s.Mode() != "stored" || s.Username() != "admin" {
		t.Fatal(s.Mode(), s.Username())
	}
	if !s.CheckPassword("ADMIN ", "password1") || s.CheckPassword("admin", "nope") {
		t.Fatal("password check")
	}
	tok := s.CreateSession(time.Hour, "1.2.3.4", "ua")
	sid := s.VerifySession(tok, "")
	if len(sid) != 24 {
		t.Fatalf("sid %q", sid)
	}
	if s.VerifySession(tok+"0", "") != "" || s.VerifySession(strings.Replace(tok, "a", "b", 1), "") != "" {
		t.Fatal("tampered cookie accepted")
	}
	// another process (fresh Store over the same dir) sees the session
	s2, _ := New(Options{DataDir: s.dir})
	if s2.VerifySession(tok, "") != sid {
		t.Fatal("session not persisted")
	}
	s.RevokeSession(sid)
	if s.VerifySession(tok, "") != "" {
		t.Fatal("revoked session accepted")
	}
	tok = s.CreateSession(time.Hour, "", "")
	if err := s.ChangePassword("password2"); err != nil {
		t.Fatal(err)
	}
	if s.VerifySession(tok, "") != "" {
		t.Fatal("session survived a password change")
	}
}

// A cookie made the Python way (base64 with padding, rsplit on "|") is accepted.
func TestPythonCookieFormat(t *testing.T) {
	s := newStore(t, Options{AdminPass: "secretpass", AdminUser: "admin"})
	sid := "0123456789abcdef01234567"
	exp := time.Now().Unix() + 3600
	s.sessions = map[string]*Session{sid: {Exp: exp}}
	payload := base64.URLEncoding.EncodeToString([]byte(fmt.Sprintf("admin|%d|%s", exp, sid)))
	fp := sha256.Sum256([]byte("env:admin:secretpass"))
	key := sha256.Sum256([]byte(s.secret + ":" + fmt.Sprintf("%x", fp)))
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte(payload))
	if got := s.VerifySession(payload+"."+fmt.Sprintf("%x", m.Sum(nil)), ""); got != sid {
		t.Fatalf("python cookie rejected: %q", got)
	}
}

func TestTOTPFlow(t *testing.T) {
	s := newStore(t, Options{AdminPass: "secretpass"})
	secret := s.TOTPBegin()
	now := time.Now().Unix() / 30
	code, _ := TOTPCode(secret, now)
	codes := s.TOTPConfirm(code)
	if len(codes) != 8 || !s.TOTPEnabled() || len(codes[0]) != 33 {
		t.Fatal("confirm failed", codes)
	}
	if s.TOTPVerify(code) {
		t.Fatal("code reused")
	}
	next, _ := TOTPCode(secret, now+1)
	if !s.TOTPVerify(next) {
		t.Fatal("next step rejected")
	}
	if !s.TOTPVerify(strings.ToUpper(codes[0])) || s.TOTPVerify(codes[0]) {
		t.Fatal("recovery code not one-time")
	}
	if s.TOTPStatus()["recovery_left"] != 7 {
		t.Fatal(s.TOTPStatus())
	}
}

func TestRecoveryV1Refused(t *testing.T) {
	s := newStore(t, Options{AdminPass: "secretpass"})
	oldCode, newCode := "ab12-cd34", "0123456789abcdef-0123456789abcdef"
	secret := b32.EncodeToString(randBytes(20))
	if err := store.WriteJSON(s.path(".totp.json"), map[string]any{
		"enabled": true, "secret": secret, "recovery": []string{sha256Hex(oldCode), recoveryHashV2(newCode), "v2:", "v2:aa", "v2:aa:bb", "v2:zz:" + sha256Hex("x")},
	}); err != nil {
		t.Fatal(err)
	}
	if st := s.TOTPStatus(); st["recovery_old"] != 1 || st["recovery_left"] != 1 {
		t.Fatal(st)
	}
	if s.TOTPVerify(oldCode) || s.TOTPVerify(sha256Hex(oldCode)) || s.TOTPVerify("-") {
		t.Fatal("v1 recovery code accepted")
	}
	// the other ways in still work
	if !s.TOTPVerify(newCode) || s.TOTPVerify(newCode) {
		t.Fatal("v2 recovery code")
	}
	code, _ := TOTPCode(secret, time.Now().Unix()/30)
	if !s.TOTPVerify(code) {
		t.Fatal("authenticator code")
	}
}

func ticket(code string, claims map[string]any) string {
	b, _ := json.Marshal(claims)
	p := base64.RawURLEncoding.EncodeToString(b)
	m := hmac.New(sha256.New, []byte(code))
	m.Write([]byte("v1." + p))
	return "v1." + p + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func TestHomeOSTicket(t *testing.T) {
	s := newStore(t, Options{AdminPass: "secretpass"})
	code := s.HomeOSCreate()
	now := time.Now().Unix()
	ok := map[string]any{"iss": "homeos", "user": "a", "iat": now, "exp": now + 60, "nonce": "0123456789abcdef"}
	tk := ticket(code, ok)
	if !s.HomeOSVerify(tk) || s.HomeOSVerify(tk) {
		t.Fatal("ticket must work exactly once")
	}
	for name, c := range map[string]map[string]any{
		"long":    {"iss": "homeos", "iat": now, "exp": now + 121, "nonce": "0123456789abcdeX"},
		"expired": {"iss": "homeos", "iat": now - 200, "exp": now - 100, "nonce": "0123456789abcdeY"},
		"iss":     {"iss": "x", "iat": now, "exp": now + 60, "nonce": "0123456789abcdeZ"},
		"float":   {"iss": "homeos", "iat": float64(now) + 0.5, "exp": now + 60, "nonce": "0123456789abcdeW"},
		"nonce":   {"iss": "homeos", "iat": now, "exp": now + 60, "nonce": "short"},
	} {
		if s.HomeOSVerify(ticket(code, c)) {
			t.Errorf("%s: accepted", name)
		}
	}
	if s.HomeOSVerify(ticket("hos_wrong", map[string]any{"iss": "homeos", "iat": now, "exp": now + 60, "nonce": "0123456789abcdeV"})) {
		t.Fatal("wrong key accepted")
	}
}

func TestTokens(t *testing.T) {
	s := newStore(t, Options{AdminPass: "secretpass"})
	raw, err := s.CreateToken("ha", "read")
	if err != nil || !strings.HasPrefix(raw, "cbm_") {
		t.Fatal(raw, err)
	}
	tk := s.VerifyToken(raw)
	if tk == nil || tk.Scope != "read" || tk.LastUsed == nil {
		t.Fatal("verify")
	}
	if s.VerifyToken(raw+"x") != nil {
		t.Fatal("bad token accepted")
	}
	s.RevokeToken(tk.ID)
	if s.VerifyToken(raw) != nil {
		t.Fatal("revoked token accepted")
	}
}

func TestAccessGuard(t *testing.T) {
	s := newStore(t, Options{TrustedProxies: "10.0.0.0/8, 192.168.1.1", ProxyHeader: "x-real-ip", LockSeconds: 2})
	var events []string
	s.OnEvent = func(kind, ip string, _ map[string]any) { events = append(events, kind+" "+ip) }
	fail3 := func(ip string) {
		for i := 0; i < 3; i++ {
			s.RecordFail(ip, "login")
		}
	}
	fail3("1.1.1.1")
	if s.LockState("1.1.1.1") != "locked" || s.LockState("2.2.2.2") != "" {
		t.Fatal("3 failures must lock that IP only")
	}
	time.Sleep(2100 * time.Millisecond)
	if s.LockState("1.1.1.1") != "" {
		t.Fatal("lock must expire")
	}
	fail3("1.1.1.1")
	if s.LockState("1.1.1.1") != "blocked" {
		t.Fatal("second round must block an unknown IP")
	}
	// a known IP is only ever locked
	s.ClearFails("3.3.3.3")
	fail3("3.3.3.3")
	time.Sleep(2100 * time.Millisecond)
	fail3("3.3.3.3")
	if s.LockState("3.3.3.3") != "locked" {
		t.Fatalf("known IP: %q", s.LockState("3.3.3.3"))
	}
	if len(events) != 4 || events[1] != "ip_blocked 1.1.1.1" {
		t.Fatalf("events %v", events)
	}
	if len(s.BlockedList()) != 2 || !s.Unblock("1.1.1.1", true) || s.LockState("1.1.1.1") != "" {
		t.Fatal("unblock")
	}
	// state survives a restart, and the trusted IP is now known
	s2, _ := New(Options{DataDir: s.dir, LockSeconds: 2})
	fail3("1.1.1.1")
	time.Sleep(2100 * time.Millisecond)
	for i := 0; i < 3; i++ {
		s2.RecordFail("1.1.1.1", "login")
	}
	if s2.LockState("1.1.1.1") == "blocked" {
		t.Fatal("trusted IP blocked")
	}
	h := map[string][]string{"X-Real-Ip": {"9.9.9.9"}}
	if s.ClientIP("10.1.2.3", h) != "9.9.9.9" || s.ClientIP("8.8.8.8", h) != "8.8.8.8" || s.ClientIP("192.168.1.1", h) != "9.9.9.9" {
		t.Fatal("client ip")
	}
	xff := map[string][]string{"X-Forwarded-For": {"9.9.9.9, 10.0.0.2"}}
	if s.ClientIP("10.1.2.3", xff) != "10.1.2.3" {
		t.Fatal("xff must be ignored")
	}
	bad := map[string][]string{"X-Real-Ip": {"not-an-ip"}}
	if s.ClientIP("10.1.2.3", bad) != "10.1.2.3" {
		t.Fatal("non-ip header")
	}
	cf := map[string][]string{"Cf-Connecting-Ip": {"203.0.113.9"}, "X-Real-Ip": {"9.9.9.9"}}
	if s.ClientIP("10.1.2.3", cf) != "9.9.9.9" {
		t.Fatal("only TRUSTED_PROXY_HEADER counts: a client can send the other one")
	}
	twice := map[string][]string{"X-Real-Ip": {"1.2.3.4", "9.9.9.9"}}
	if s.ClientIP("10.1.2.3", twice) != "10.1.2.3" {
		t.Fatal("a repeated header is ambiguous")
	}
	for _, name := range []string{"", "X-Forwarded-For"} {
		none := newStore(t, Options{TrustedProxies: "10.0.0.0/8", ProxyHeader: name})
		if none.ClientIP("10.1.2.3", h) != "10.1.2.3" || none.ClientIP("10.1.2.3", map[string][]string{"X-Forwarded-For": {"9.9.9.9"}}) != "10.1.2.3" {
			t.Fatalf("header %q must trust nothing", name)
		}
	}
}

// The address of a reverse proxy is everybody behind it: locked, never blocked for good.
func TestSharedProxyIsNotBlocked(t *testing.T) {
	s := newStore(t, Options{LockSeconds: 1})
	xff := map[string][]string{"X-Forwarded-For": {"9.9.9.9"}}
	if !s.SharedIP("172.17.0.1", "172.17.0.1", xff) || s.SharedIP("172.17.0.1", "172.17.0.1", nil) ||
		s.SharedIP("8.8.8.8", "8.8.8.8", xff) || s.SharedIP("9.9.9.9", "172.17.0.1", xff) {
		t.Fatal("SharedIP")
	}
	for i := 0; i < 9; i++ {
		s.RecordSharedFail("172.17.0.1", "login")
	}
	if st := s.LockState("172.17.0.1"); st != "locked" {
		t.Fatalf("shared address: %q", st)
	}
	// blocked by an older version, now configured as the proxy
	s.g().Blocked["172.17.0.1"] = blockInfo{Since: 1, Reason: "login"}
	s.saveGuard()
	s2, err := New(Options{DataDir: s.dir, TrustedProxies: "172.17.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if !s2.SharedIP("172.17.0.1", "172.17.0.1", nil) || s2.LockState("172.17.0.1") == "blocked" {
		t.Fatal("trusted proxy still blocked")
	}
}

func TestBlockedListIsBounded(t *testing.T) {
	s := newStore(t, Options{})
	for i := 0; i < maxBlocked; i++ {
		s.g().Blocked[fmt.Sprintf("10.0.%d.%d", i/250, i%250)] = blockInfo{Since: int64(i + 1), Reason: "login"}
	}
	for i := 0; i < 2*lockFails; i++ {
		s.RecordFail("9.9.9.9", "login")
	}
	if len(s.g().Blocked) != maxBlocked || s.LockState("9.9.9.9") != "blocked" || s.LockState("10.0.0.0") != "" || s.LockState("10.0.0.1") != "blocked" {
		t.Fatalf("%d blocked", len(s.g().Blocked))
	}
}

func TestValidateNewCredentials(t *testing.T) {
	cases := map[[2]string]string{
		{"admin", "password1"}:  "",
		{"", "password1"}:       "bad_username",
		{"ad min", "password1"}: "bad_username",
		{"a@b.c-d_e", "short"}:  "weak_password",
		{"người", "password12"}: "",
	}
	for in, want := range cases {
		if got := ValidateNewCredentials(in[0], in[1]); got != want {
			t.Errorf("%v: %q want %q", in, got, want)
		}
	}
}
