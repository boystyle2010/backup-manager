package httpapi

// Settings → Security: devices, two-step verification, sign-in from Home OS, API tokens.

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/auth"
)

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
	g := s.holdIP(ip)
	defer g.release()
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
	ip := s.clientIP(r)
	g := s.holdIP(ip)
	defer g.release()
	if !s.checkLock(w, ip) {
		return
	}
	if s.auth.TOTPEnabled() && !s.auth.TOTPVerify(truncate(code, 80)) {
		s.auth.RecordFail(ip, "totp")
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
	g := s.holdIP(ip)
	defer g.release()
	locked := s.auth.IsLocked(ip)
	if mode == "setup" || locked || !s.auth.HomeOSVerify(ticket) {
		if ticket != "" && mode != "setup" && !locked {
			s.auth.RecordFail(ip, "homeos")
			log.Printf("[auth] rejected Home OS ticket from %s", ip)
		}
		g.release()
		redirect(w, "/login?rd="+quote(nxt, "/"))
		return
	}
	s.auth.ClearFails(ip)
	g.release()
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

func (s *Server) homeosLinkRemove(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	pw := b.str("password", false, "")
	if b.invalid(w) || !s.confirmAccount(w, r, pw) {
		return
	}
	s.auth.HomeOSRemove()
	writeJSON(w, 200, ok)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	name, scope := strings.TrimSpace(b.str("name", true, "")), b.str("scope", false, "backup")
	pw := b.str("password", false, "")
	if b.invalid(w) {
		return
	}
	if name == "" || len([]rune(name)) > 40 || (scope != "read" && scope != "backup") {
		fail(w, 400, "bad_token_request")
		return
	}
	if !s.confirmAccount(w, r, pw) {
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
