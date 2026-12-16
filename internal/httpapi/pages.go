package httpapi

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Cache busting: every "static/..." link in a page gets ?v=<hash of the web files>, so an update never
// runs new HTML with JS / CSS the browser kept from the previous version. Versioned files are cached
// for a year; anything else under /static is revalidated.
var staticRef = regexp.MustCompile(`((?:src|href)=")(static/[^"?#]+)(")`)

type pageCache struct {
	web   fs.FS
	ver   string
	mu    sync.Mutex
	pages map[string]string
}

func newPageCache(web fs.FS, version string) *pageCache {
	h := sha1.New()
	h.Write([]byte(version))
	var files []string
	_ = fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	for _, f := range files {
		b, err := fs.ReadFile(web, f)
		if err == nil {
			sum := sha1.Sum(b)
			fmt.Fprintf(h, "%s:%d:%x", f, len(b), sum)
		}
	}
	return &pageCache{web: web, ver: hex.EncodeToString(h.Sum(nil))[:10], pages: map[string]string{}}
}

func (p *pageCache) get(name string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if html, ok := p.pages[name]; ok {
		return html, nil
	}
	b, err := fs.ReadFile(p.web, name)
	if err != nil {
		return "", err
	}
	html := staticRef.ReplaceAllString(string(b), "${1}${2}?v="+p.ver+"${3}")
	p.pages[name] = html
	return html, nil
}

func (s *Server) pageRoutes() {
	m := s.mux
	m.HandleFunc("GET /{$}", s.servePage("index.html"))
	m.HandleFunc("GET /settings", s.servePage("settings.html"))
	m.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if s.auth.Mode() == "disabled" || sid(r) != "" {
			redirect(w, "/")
			return
		}
		s.servePage("login.html")(w, r)
	})
	m.HandleFunc("GET /manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{
			"name": "Backup Manager", "short_name": "Backup", "start_url": "./", "scope": "./", "display": "standalone",
			"background_color": "#090f1d", "theme_color": "#090f1d",
			"icons": []map[string]string{{"src": "static/icon.png", "sizes": "512x512", "type": "image/png"}},
		})
	})
	static, err := fs.Sub(s.web, "static")
	if err == nil {
		files := http.StripPrefix("/static/", http.FileServerFS(static))
		m.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
			name := strings.TrimPrefix(r.URL.Path, "/static/")
			// files only: no directory listings, no index.html redirects
			if st, err := fs.Stat(static, name); err != nil || st.IsDir() || !fs.ValidPath(name) {
				fail(w, 404, "Not Found")
				return
			}
			files.ServeHTTP(w, r)
		})
	}
}

func (s *Server) servePage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		html, err := s.page.get(name)
		if err != nil {
			fail(w, 500, "Web UI chưa được build ("+name+"). Chạy: cd web && npm ci && npm run build")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte(html))
	}
}
