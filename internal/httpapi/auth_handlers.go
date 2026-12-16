package httpapi

import (
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/auth"
)

const (
	failDelay   = 500 * time.Millisecond
	rememberTTL = 30 * 24 * time.Hour
	shortTTL    = 24 * time.Hour
)

var (
	proxyPrefix = regexp.MustCompile(`^/proxy/[A-Za-z0-9_-]{1,64}$`)
	sidRe       = regexp.MustCompile(`^[a-f0-9]{24}$`)
	tokenIDRe   = regexp.MustCompile(`^[a-f0-9]{12}$`)
)

func (s *Server) authRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/auth/status", s.authStatus)
	m.HandleFunc("POST /api/login", s.login)
	m.HandleFunc("POST /api/auth/setup", s.setup)
	m.HandleFunc("POST /api/auth/password", s.changePassword)
	m.HandleFunc("POST /api/logout", s.logout)
	m.HandleFunc("GET /api/auth/security", s.securityInfo)
	m.HandleFunc("DELETE /api/auth/sessions/{sid}", s.revokeSession)
	m.HandleFunc("POST /api/auth/sessions/revoke-others", s.revokeOthers)
	m.HandleFunc("POST /api/auth/2fa/begin", s.totpBegin)
	m.HandleFunc("POST /api/auth/2fa/confirm", s.totpConfirm)
	m.HandleFunc("POST /api/auth/2fa/disable", s.totpDisable)
	m.HandleFunc("GET /api/auth/homeos", s.homeosSignIn)
	m.HandleFunc("POST /api/auth/homeos-link", s.homeosLinkCreate)
	m.HandleFunc("DELETE /api/auth/homeos-link", s.homeosLinkRemove)
	m.HandleFunc("POST /api/auth/tokens", s.createToken)
	m.HandleFunc("DELETE /api/auth/tokens/{id}", s.revokeToken)
	m.HandleFunc("DELETE /api/auth/blocked-ips/{ip}", s.unblockIP)
}

// checkLock answers 403 ip_blocked or 429 too_many_attempts; true = may go on.
func (s *Server) checkLock(w http.ResponseWriter, ip string) bool {
	switch s.auth.LockState(ip) {
	case "blocked":
		fail(w, 403, "ip_blocked")
		return false
	case "locked":
		fail(w, 429, "too_many_attempts")
		return false
	}
	return true
}

var ipParam = regexp.MustCompile(`^[0-9A-Fa-f:.]{2,64}$`)

// unblockIP lifts a block / lock; ?trust=true: the admin knows this IP, it is never blocked again.
func (s *Server) unblockIP(w http.ResponseWriter, r *http.Request) {
	ip := r.PathValue("ip")
	if !ipParam.MatchString(ip) {
		fail(w, 400, "bad_ip")
		return
	}
	trust := queryBool(r, "trust")
	found := s.auth.Unblock(ip, trust)
	reason := ""
	if trust {
		reason = "trusted"
	}
	s.hist.Add("security", "success", "ip_unblocked "+ip, time.Now(), reason, "manual",
		[]map[string]any{{"app": ip, "ok": true, "reason": reason}}, 0)
	writeJSON(w, 200, map[string]bool{"ok": true, "found": found})
}

// onAuthEvent: access guard -> history (kind "security") and, for a block, a notification.
func (s *Server) onAuthEvent(kind, ip string, info map[string]any) {
	reason, _ := info["reason"].(string)
	item := []map[string]any{{"app": ip, "ok": false, "reason": reason}}
	switch kind {
	case "ip_blocked":
		s.hist.Add("security", "error", "ip_blocked "+ip, time.Now(), reason, "auto", item, 0)
		if s.notify != nil {
			s.notify("error", "ip_blocked", "IP "+ip+" ("+reason+")", "ip_blocked", map[string]any{"ip": ip, "reason": reason})
		}
	case "ip_locked":
		s.hist.Add("security", "partial", "ip_locked "+ip, time.Now(), reason, "auto", item, 0)
	}
}

// cookiePath: opened through the Home OS proxy (/proxy/<id>/) the cookie belongs to this app only.
func cookiePath(r *http.Request) string {
	if p := r.Header.Get("X-Forwarded-Prefix"); proxyPrefix.MatchString(p) {
		return p + "/"
	}
	return "/"
}

func isHTTPS(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") ||
		strings.Contains(strings.ToLower(r.Header.Get("Cf-Visitor")), "https") || r.TLS != nil
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, ttl time.Duration, ua string) {
	tok := s.auth.CreateSession(ttl, s.clientIP(r), ua)
	http.SetCookie(w, &http.Cookie{
		Name: auth.SessionCookie, Value: tok, MaxAge: int(ttl / time.Second), Path: cookiePath(r),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r),
	})
}

func (s *Server) sessionResponse(w http.ResponseWriter, r *http.Request, remember bool) {
	ttl := shortTTL
	if remember {
		ttl = rememberTTL
	}
	s.setSession(w, r, ttl, r.UserAgent())
	writeJSON(w, 200, ok)
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	mode := s.auth.Mode()
	writeJSON(w, 200, map[string]any{
		"mode": mode, "setup_required": mode == "setup", "logged_in": sid(r) != "",
		"blocked": s.auth.LockState(s.clientIP(r)) == "blocked",
		"totp":    s.auth.TOTPEnabled(), "can_change_password": mode == "stored", "version": s.cfg.Version,
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	user, pass := b.str("username", true, ""), b.str("password", true, "")
	remember, code := b.boolean("remember", true), b.str("code", false, "")
	if b.invalid(w) {
		return
	}
	switch s.auth.Mode() {
	case "disabled":
		writeJSON(w, 200, ok)
		return
	case "setup":
		fail(w, 409, "setup_required")
		return
	}
	ip := s.clientIP(r)
	if !s.checkLock(w, ip) {
		return
	}
	if !s.auth.CheckPassword(truncate(user, 128), truncate(pass, 512)) {
		s.auth.RecordFail(ip, "login")
		log.Printf("[auth] failed login from %s", ip)
		time.Sleep(failDelay)
		fail(w, 401, "Sai tên đăng nhập hoặc mật khẩu")
		return
	}
	// Two-step verification: password is right, now the 6-digit code (or a recovery code).
	if s.auth.TOTPEnabled() {
		if strings.TrimSpace(code) == "" {
			fail(w, 401, "totp_required")
			return
		}
		if !s.auth.TOTPVerify(truncate(code, 20)) {
			s.auth.RecordFail(ip, "totp")
			time.Sleep(failDelay)
			fail(w, 401, "totp_invalid")
			return
		}
	}
	s.auth.ClearFails(ip)
	s.sessionResponse(w, r, remember)
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	user, pass := b.str("username", true, ""), b.str("password", true, "")
	if b.invalid(w) {
		return
	}
	if s.auth.Mode() != "setup" {
		fail(w, 409, "already_configured")
		return
	}
	user = strings.TrimSpace(user)
	if e := auth.ValidateNewCredentials(user, pass); e != "" {
		fail(w, 400, e)
		return
	}
	if !s.auth.CreateFirstAccount(user, pass) {
		fail(w, 409, "already_configured")
		return
	}
	log.Printf("[auth] admin account '%s' created from %s", user, peerIP(r))
	s.sessionResponse(w, r, true)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	cur, nw := b.str("current_password", true, ""), b.str("new_password", true, "")
	if b.invalid(w) {
		return
	}
	if s.auth.Mode() != "stored" {
		fail(w, 400, "Mật khẩu đang được đặt bằng ADMIN_PASS trong docker-compose")
		return
	}
	ip := s.clientIP(r)
	if !s.checkLock(w, ip) {
		return
	}
	if !s.auth.CheckPassword(s.auth.Username(), truncate(cur, 512)) {
		s.auth.RecordFail(ip, "password")
		time.Sleep(failDelay)
		fail(w, 400, "Mật khẩu hiện tại không đúng")
		return
	}
	if e := auth.ValidateNewCredentials(s.auth.Username(), nw); e != "" {
		fail(w, 400, e)
		return
	}
	if err := s.auth.ChangePassword(nw); err != nil {
		fail(w, 500, err.Error())
		return
	}
	// Every old session ends; this device gets a new one.
	s.sessionResponse(w, r, true)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if id := sid(r); id != "" && id != "disabled" {
		s.auth.RevokeSession(id)
	}
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookie, Value: "", MaxAge: -1, Path: cookiePath(r),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: time.Unix(0, 0)})
	writeJSON(w, 200, ok)
}

// requirePassword checks the account password for sensitive changes (rate limited).
func (s *Server) requirePassword(w http.ResponseWriter, r *http.Request, password string) bool {
	ip := s.clientIP(r)
	if !s.checkLock(w, ip) {
		return false
	}
	if !s.auth.CheckPassword(s.auth.Username(), truncate(password, 512)) {
		s.auth.RecordFail(ip, "password")
		time.Sleep(failDelay)
		fail(w, 400, "bad_password")
		return false
	}
	return true
}

func (s *Server) canManage() bool { m := s.auth.Mode(); return m == "stored" || m == "env" }

func (s *Server) securityInfo(w http.ResponseWriter, r *http.Request) {
	cur := sid(r)
	sessions := []map[string]any{}
	for _, v := range s.auth.ListSessions() {
		sessions = append(sessions, map[string]any{"id": v.ID, "created": v.Created, "exp": v.Exp,
			"last_seen": v.LastSeen, "ip": v.IP, "ua": v.UA, "current": v.ID == cur})
	}
	writeJSON(w, 200, map[string]any{
		"sessions": sessions, "totp": s.auth.TOTPStatus(), "tokens": s.auth.ListTokens(),
		"homeos": s.auth.HomeOSStatus(), "can_manage": s.canManage(),
		"blocked_ips": s.auth.BlockedList(), "this_ip": s.clientIP(r),
	})
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("sid")
	if !sidRe.MatchString(id) {
		fail(w, 400, "bad_id")
		return
	}
	s.auth.RevokeSession(id)
	writeJSON(w, 200, map[string]bool{"ok": true, "self": id == sid(r)})
}

func (s *Server) revokeOthers(w http.ResponseWriter, r *http.Request) {
	s.auth.RevokeAllSessions(sid(r))
	writeJSON(w, 200, ok)
}

func (s *Server) totpBegin(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	pw := b.str("password", false, "")
	if b.invalid(w) {
		return
	}
	if !s.canManage() {
		fail(w, 400, "not_available")
		return
	}
	if !s.requirePassword(w, r, pw) {
		return
	}
	secret := s.auth.TOTPBegin()
	label := quote("Backup Manager:"+s.auth.Username(), "/")
	writeJSON(w, 200, map[string]string{"secret": secret,
		"uri": "otpauth://totp/" + label + "?secret=" + secret + "&issuer=Backup%20Manager&digits=6&period=30"})
}

func (s *Server) totpConfirm(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	code := b.str("code", false, "")
	if b.invalid(w) {
		return
	}
	ip := s.clientIP(r)
	if !s.checkLock(w, ip) {
		return
	}
	codes := s.auth.TOTPConfirm(truncate(code, 20))
	if codes == nil {
		s.auth.RecordFail(ip, "totp")
		fail(w, 400, "totp_invalid")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "recovery_codes": codes})
}

func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	pw, code := b.str("password", false, ""), b.str("code", false, "")
	if b.invalid(w) || !s.requirePassword(w, r, pw) {
		return
	}
	if s.auth.TOTPEnabled() && !s.auth.TOTPVerify(truncate(code, 20)) {
		s.auth.RecordFail(s.clientIP(r), "totp")
		fail(w, 400, "totp_invalid")
		return
	}
	s.auth.TOTPDisable()
	writeJSON(w, 200, ok)
}

// safeNext: a path inside this app, never another host or an API URL (same rule as Home OS).
func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.Contains(n, `\`) ||
		strings.HasPrefix(n, "/api/") || len([]rune(n)) > 1024 || strings.ContainsAny(n, "\r\n\t") {
		return "/"
	}
	return n
}

func (s *Server) homeosSignIn(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	nxt := "/"
	if _, has := q["next"]; has {
		nxt = q.Get("next")
	}
	nxt, ticket := safeNext(nxt), q.Get("ticket")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	mode := s.auth.Mode()
	if mode == "disabled" || sid(r) != "" { // already signed in: keep that session
		redirect(w, nxt)
		return
	}
	ip := s.clientIP(r)
	locked := s.auth.IsLocked(ip)
	if mode == "setup" || locked || !s.auth.HomeOSVerify(ticket) {
		if ticket != "" && mode != "setup" && !locked {
			s.auth.RecordFail(ip, "homeos")
			log.Printf("[auth] rejected Home OS ticket from %s", ip)
		}
		redirect(w, "/login?rd="+quote(nxt, "/"))
		return
	}
	s.auth.ClearFails(ip)
	s.setSession(w, r, rememberTTL, "Home OS · "+r.UserAgent())
	redirect(w, nxt)
}

func (s *Server) homeosLinkCreate(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	pw := b.str("password", false, "")
	if b.invalid(w) {
		return
	}
	if !s.canManage() {
		fail(w, 400, "not_available")
		return
	}
	if !s.requirePassword(w, r, pw) {
		return
	}
	writeJSON(w, 200, map[string]string{"code": s.auth.HomeOSCreate()})
}

func (s *Server) homeosLinkRemove(w http.ResponseWriter, _ *http.Request) {
	s.auth.HomeOSRemove()
	writeJSON(w, 200, ok)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	name, scope := strings.TrimSpace(b.str("name", true, "")), b.str("scope", false, "backup")
	if b.invalid(w) {
		return
	}
	if name == "" || len([]rune(name)) > 40 || (scope != "read" && scope != "backup") {
		fail(w, 400, "bad_token_request")
		return
	}
	tok, err := s.auth.CreateToken(name, scope)
	if errors.Is(err, auth.ErrTooManyTokens) {
		fail(w, 400, "too_many_tokens")
		return
	} else if err != nil {
		fail(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"token": tok})
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !tokenIDRe.MatchString(id) {
		fail(w, 400, "bad_id")
		return
	}
	s.auth.RevokeToken(id)
	writeJSON(w, 200, ok)
}

func truncate(s string, n int) string {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}
