// Package httpapi is the HTTP layer: routes, middleware and handlers. Handlers only parse input
// and call a package; the contract is docs/API.md.
package httpapi

import (
	"context"
	"html"
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/auth"
	"github.com/boystyle2010/backup-manager/internal/config"
	"github.com/boystyle2010/backup-manager/internal/engine"
	"github.com/boystyle2010/backup-manager/internal/history"
	"github.com/boystyle2010/backup-manager/internal/update"
)

type Server struct {
	cfg    config.Config
	auth   *auth.Store
	eng    *engine.Engine
	hist   *history.History
	update *update.Checker
	web    fs.FS
	mux    *http.ServeMux
	page   *pageCache
	// notify(level, titleKey, message, event, extra) sends a notification when the settings allow it
	notify func(level, titleKey, message, event string, extra map[string]any)
}

func New(cfg config.Config, a *auth.Store, eng *engine.Engine, web fs.FS) *Server {
	s := &Server{cfg: cfg, auth: a, eng: eng, web: web, mux: http.NewServeMux(), hist: eng.Hist,
		notify: eng.Notify, update: update.New(cfg.Version, cfg.UpdateCheck)}
	a.OnEvent = s.onAuthEvent
	s.page = newPageCache(web, cfg.Version)
	s.routes()
	return s
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	s.authRoutes()
	s.miscRoutes()
	s.taskRoutes()
	s.cloudRoutes()
	s.settingsRoutes()
	s.pageRoutes()
	m.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fail(w, 404, "Not Found") })
}

type ctxKey int

const sidKey ctxKey = 0

// sid is the session id of the request ("" = not signed in, "disabled" = auth off).
func sid(r *http.Request) string {
	v, _ := r.Context().Value(sidKey).(string)
	return v
}

var publicPaths = map[string]bool{
	"/login": true, "/api/login": true, "/api/logout": true, "/api/health": true, "/api/auth/status": true,
	"/api/auth/setup": true, "/manifest.json": true, "/api/auth/homeos": true,
}

// API tokens (Settings -> Security) only reach these routes. "read" < "backup".
var (
	readRoute   = regexp.MustCompile(`^/api/(health|task-status|overview|history)$`)
	backupRoute = regexp.MustCompile(`^/api/backup/[A-Za-z0-9_.-]{1,128}$`)
)

func tokenAllows(scope, method, path string) bool {
	if method == "GET" && readRoute.MatchString(path) {
		return scope == "read" || scope == "backup"
	}
	if scope == "backup" && method == "POST" && (backupRoute.MatchString(path) || path == "/api/backup-batch") {
		return true
	}
	return false
}

func (s *Server) securityHeaders(h http.Header, r *http.Request) {
	path := r.URL.Path
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	if s.cfg.EmbedOrigins == "" {
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; "+
		"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; "+
		"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors "+strings.TrimSpace("'self' "+s.cfg.EmbedOrigins))
	switch {
	case strings.HasPrefix(path, "/api/"):
		h.Set("Cache-Control", "no-store")
	case strings.HasPrefix(path, "/static/"):
		if r.URL.Query().Get("v") != "" {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
	}
}

func isUnsafe(method string) bool {
	switch method {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// ServeHTTP is the security middleware of app/main.py, then the router.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	s.securityHeaders(w.Header(), r)
	// /api/health is not failed closed: Docker HEALTHCHECK and CasaOS only accept 200.
	// Token checks still apply (a bad bearer token is 401, including on health).
	if path != "/api/health" {
		if files := s.damagedFiles(); len(files) > 0 {
			s.writeDamaged(w, r, files)
			return
		}
	}
	api := strings.HasPrefix(path, "/api/")
	// A blocked IP gets nothing but health / status (the login page then explains why).
	if api && path != "/api/health" && path != "/api/auth/status" && s.auth.LockState(s.clientIP(r)) == "blocked" {
		fail(w, 403, "ip_blocked")
		return
	}

	// Bearer token (scripts, Home Assistant): no cookies, so no CSRF; limited to the token routes.
	if authz := r.Header.Get("Authorization"); api && len(authz) >= 7 && strings.EqualFold(authz[:7], "bearer ") {
		tok := s.auth.VerifyToken(strings.TrimSpace(authz[7:]))
		if tok == nil {
			fail(w, 401, "Invalid token")
			return
		}
		if !tokenAllows(tok.Scope, r.Method, path) {
			fail(w, 403, "Token scope does not allow this")
			return
		}
		s.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sidKey, "")))
		return
	}
	// CSRF: a custom header a cross-site page cannot send without a CORS preflight (CORS is off).
	if api && isUnsafe(r.Method) {
		if r.Header.Get("X-Cbm-Csrf") != "1" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			fail(w, 403, "CSRF check failed")
			return
		}
	}
	var cookie string
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		cookie = c.Value
	}
	id := s.auth.VerifySession(cookie, s.clientIP(r))
	r = r.WithContext(context.WithValue(r.Context(), sidKey, id))
	if id != "" || publicPaths[path] || strings.HasPrefix(path, "/static/") {
		s.mux.ServeHTTP(w, r)
		return
	}
	if api {
		fail(w, 401, "Unauthorized")
		return
	}
	rd := path
	if r.URL.RawQuery != "" {
		rd += "?" + r.URL.RawQuery
	}
	redirect(w, "/login?rd="+quote(rd, "/"))
}

func (s *Server) clientIP(r *http.Request) string { return s.auth.ClientIP(peerIP(r), r.Header) }

// recordFail counts a failure of ip; the address of a reverse proxy is only ever locked, not blocked.
func (s *Server) recordFail(r *http.Request, ip, what string) {
	if s.auth.SharedIP(ip, peerIP(r), r.Header) {
		s.auth.RecordSharedFail(ip, what)
		return
	}
	s.auth.RecordFail(ip, what)
}

// damagedFiles is .auth.json and/or settings.json. .manifest_keys is not here: a bad key file
// only blocks backup, restore and verify.
func (s *Server) damagedFiles() []string {
	var files []string
	if s.auth.Damaged() {
		files = append(files, ".auth.json")
	}
	if s.eng.Settings.Damaged() {
		files = append(files, "settings.json")
	}
	return files
}

func damagedDetail(files []string) string {
	return "Cấu hình hỏng (" + strings.Join(files, ", ") + "). Sửa file hoặc xoá rồi khởi động lại tiến trình. " +
		"Xoá .auth.json sẽ mất tài khoản và mở màn hình tạo tài khoản mới. " +
		"Xoá settings.json trở về mặc định (mã hoá tắt, giữ 5 bản). " +
		"Trạng thái này giữ đến khi khởi động lại."
}

func damagedCodes(files []string) []string {
	var codes []string
	for _, f := range files {
		switch f {
		case ".auth.json":
			codes = append(codes, "auth_damaged")
		case "settings.json":
			codes = append(codes, "settings_damaged")
		}
	}
	return codes
}

func (s *Server) writeDamaged(w http.ResponseWriter, r *http.Request, files []string) {
	msg := damagedDetail(files)
	if strings.HasPrefix(r.URL.Path, "/api/") {
		codes := damagedCodes(files)
		body := map[string]any{"detail": msg, "files": files, "codes": codes}
		if len(codes) > 0 {
			body["code"] = strings.Join(codes, ",")
		}
		writeJSON(w, 503, body)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(503)
	_, _ = w.Write([]byte("<!doctype html><meta charset=utf-8><title>Backup Manager</title><p>" + html.EscapeString(msg) + "</p>"))
}
