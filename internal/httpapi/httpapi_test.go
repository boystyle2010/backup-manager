package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boystyle2010/backup-manager/internal/config"
)

// (Routes, auth and CSRF end to end: tests/parity runs the real server.)

func TestTokenAllows(t *testing.T) {
	for _, c := range []struct {
		scope, method, path string
		want                bool
	}{
		{"read", "GET", "/api/overview", true},
		{"read", "POST", "/api/backup/app1", false},
		{"backup", "POST", "/api/backup/app1", true},
		{"backup", "POST", "/api/backup-batch", true},
		{"backup", "POST", "/api/settings", false},
		{"backup", "POST", "/api/restore", false},
		{"backup", "GET", "/api/auth/security", false},
		{"backup", "POST", "/api/backup/a/b", false},
		{"read", "GET", "/api/overview/", false},
	} {
		if got := tokenAllows(c.scope, c.method, c.path); got != c.want {
			t.Errorf("%s %s %s = %v", c.scope, c.method, c.path, got)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/settings#cloud": "/settings#cloud", "//evil.example": "/", `/\evil.example`: "/", "https://evil.example": "/",
		"/api/logout": "/", "/x\r\nSet-Cookie: a=b": "/", "": "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q", in, got)
		}
	}
}

func TestQuoteAndRedirect(t *testing.T) {
	if q := quote("/a b/ü?x", "/"); q != "/a%20b/%C3%BC%3Fx" {
		t.Fatal(q)
	}
	w := httptest.NewRecorder()
	redirect(w, "/login?rd="+quote("/x\r\nInjected: 1", "/"))
	if loc := w.Header().Get("Location"); strings.ContainsAny(loc, "\r\n") || w.Code != 302 {
		t.Fatalf("%d %q", w.Code, loc)
	}
}

func TestSecurityHeaders(t *testing.T) {
	s := &Server{cfg: config.Config{}}
	r := httptest.NewRequest("GET", "/api/overview", nil)
	w := httptest.NewRecorder()
	s.securityHeaders(w.Header(), r)
	h := w.Header()
	if h.Get("X-Frame-Options") != "SAMEORIGIN" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'self'") || !strings.Contains(h.Get("Content-Security-Policy"), "object-src 'none'") {
		t.Fatalf("%v", h)
	}
	s.cfg.EmbedOrigins = "https://home.lan"
	w = httptest.NewRecorder()
	s.securityHeaders(w.Header(), httptest.NewRequest("GET", "/static/js/app.js?v=1", nil))
	if w.Header().Get("X-Frame-Options") != "" || !strings.HasSuffix(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'self' https://home.lan") ||
		!strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("%v", w.Header())
	}
}
