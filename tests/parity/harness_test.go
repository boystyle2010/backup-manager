// Package parity is a black-box HTTP test suite for docs/API.md. It starts a real server on a fresh
// BACKUP_ROOT and talks to it over HTTP, so the same tests check the Python and the Go server.
//
//	go test ./tests/parity                                   # Go server
//	PARITY_SERVER=python PARITY_PYTHON=.venv/bin/python go test ./tests/parity
//
// PARITY_PYTHON (a python with requirements.txt installed) also enables the upgrade test
// (Python writes BACKUP_ROOT, Go reads it).
package parity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	repoRoot string
	goBinary string
)

func TestMain(m *testing.M) {
	wd, _ := os.Getwd()
	repoRoot = filepath.Clean(filepath.Join(wd, "..", ".."))
	// A relative PARITY_PYTHON (.venv/bin/python) is relative to the repo root, not to this package.
	if py := os.Getenv("PARITY_PYTHON"); py != "" && !filepath.IsAbs(py) && strings.ContainsRune(py, '/') {
		os.Setenv("PARITY_PYTHON", filepath.Join(repoRoot, py))
	}
	dir, err := os.MkdirTemp("", "parity-bin")
	if err != nil {
		panic(err)
	}
	goBinary = filepath.Join(dir, "backup-manager")
	args := []string{"build", "-o", goBinary}
	if os.Getenv("PARITY_RACE") != "" { // the server under test is built with the race detector
		args = append(args, "-race")
	}
	build := exec.Command("go", append(args, "./cmd/backup-manager")...)
	build.Dir, build.Stdout, build.Stderr = repoRoot, os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		panic("go build: " + err.Error())
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func kind() string {
	if k := os.Getenv("PARITY_SERVER"); k != "" {
		return k
	}
	return "go"
}

type server struct {
	t    *testing.T
	kind string
	root string
	base string
	cmd  *exec.Cmd
	log  *bytes.Buffer
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// start runs a server of the configured kind on a new BACKUP_ROOT.
func start(t *testing.T, env ...string) *server { return startOn(t, kind(), t.TempDir(), env...) }

func startOn(t *testing.T, k, root string, env ...string) *server {
	t.Helper()
	port := freePort(t)
	s := &server{t: t, kind: k, root: root, base: fmt.Sprintf("http://127.0.0.1:%d", port), log: &bytes.Buffer{}}
	base := []string{
		"BACKUP_ROOT=" + root, "WEB_ROOT=" + filepath.Join(repoRoot, "web"), "APP_VERSION=parity",
		"RCLONE_CONFIG=" + filepath.Join(root, "rclone", "rclone.conf"), "UPDATE_CHECK=0",
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
		"DOCKER_HOST=unix:///nonexistent/docker.sock", // tests never touch the real Docker
	}
	switch k {
	case "go":
		s.cmd = exec.Command(goBinary)
		base = append(base, fmt.Sprintf("LISTEN_ADDR=127.0.0.1:%d", port))
	case "python":
		py := os.Getenv("PARITY_PYTHON")
		if py == "" {
			py = "python3"
		}
		s.cmd = exec.Command(py, "-m", "uvicorn", "main:app", "--app-dir", filepath.Join(repoRoot, "app"),
			"--host", "127.0.0.1", "--port", fmt.Sprint(port), "--log-level", "warning")
	default:
		t.Fatalf("PARITY_SERVER=%q: use go or python", k)
	}
	s.cmd.Env = append(base, env...)
	s.cmd.Stdout, s.cmd.Stderr = s.log, s.log
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if r, err := http.Get(s.base + "/api/health"); err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				return s
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s server did not start:\n%s", k, s.log)
	return nil
}

func (s *server) stop() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = s.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = s.cmd.Process.Kill()
			<-done // the output copiers are done only after Wait
		}
		s.cmd = nil
		if strings.Contains(s.log.String(), "WARNING: DATA RACE") {
			s.t.Errorf("data race in the %s server:\n%s", s.kind, s.log)
		}
	}
}

// resp is a finished response with its body read.
type resp struct {
	*http.Response
	body []byte
}

func (r resp) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("not JSON (%d): %s", r.StatusCode, r.body)
	}
	return m
}

func (r resp) detail() string {
	var m map[string]any
	_ = json.Unmarshal(r.body, &m)
	d, _ := m["detail"].(string)
	return d
}

// sessionCookie returns the cbm_sess value set by this response ("" if none).
func (r resp) sessionCookie() *http.Cookie {
	for _, c := range r.Cookies() {
		if c.Name == "cbm_sess" {
			return c
		}
	}
	return nil
}

// req options
type opt func(*http.Request)

func cookie(v string) opt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "cbm_sess", Value: v}) }
}
func header(k, v string) opt {
	return func(r *http.Request) { r.Header.Set(k, v) }
}
func noCSRF() opt { return func(r *http.Request) { r.Header.Del("X-CBM-CSRF") } }

var noRedirect = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *server) do(method, path string, body any, opts ...opt) resp {
	s.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.base+path, rd)
	if err != nil {
		s.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-CBM-CSRF", "1")
	for _, o := range opts {
		o(req)
	}
	r, err := noRedirect.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return resp{r, b}
}

func (s *server) get(path string, opts ...opt) resp { return s.do("GET", path, nil, opts...) }

func expect(t *testing.T, r resp, status int, what string) {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("%s: status %d, want %d; body %s", what, r.StatusCode, status, strings.TrimSpace(string(r.body)))
	}
}

// setup creates the admin account and returns its session cookie value.
func (s *server) setup(user, pass string) string {
	s.t.Helper()
	r := s.do("POST", "/api/auth/setup", map[string]any{"username": user, "password": pass})
	expect(s.t, r, 200, "setup")
	c := r.sessionCookie()
	if c == nil || c.Value == "" {
		s.t.Fatal("setup: no session cookie")
	}
	return c.Value
}

func (s *server) login(user, pass string, extra map[string]any) resp {
	s.t.Helper()
	b := map[string]any{"username": user, "password": pass}
	for k, v := range extra {
		b[k] = v
	}
	return s.do("POST", "/api/login", b)
}
