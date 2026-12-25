// Package rclone runs the rclone binary (copy, lsf, cat, purge, about) and other external commands
// with a timeout and cancellation. Output is kept in memory (last 1 MiB of each stream): a pipe that
// nobody reads can never block the child.
package rclone

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ErrTimeout is returned when a command ran longer than its timeout.
var ErrTimeout = errors.New("Quá thời gian thực thi (Timeout)")

type tailBuf struct {
	b   []byte
	max int
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2*t.max {
		t.b = append([]byte(nil), t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	if len(t.b) > t.max {
		return string(t.b[len(t.b)-t.max:])
	}
	return string(t.b)
}

// childEnv is the server's environment without the account credentials: child processes (rclone and
// the ssh it may run for sftp) never need them.
func childEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "ADMIN_PASS=") || strings.HasPrefix(kv, "ADMIN_USER=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Result of a command. Code is -1 when it could not start.
type Result struct {
	Code           int
	Stdout, Stderr string
}

// Run runs name with args. ctx cancels it (the error is ctx.Err()); timeout kills it (ErrTimeout).
func Run(ctx context.Context, timeout time.Duration, env []string, name string, args ...string) (Result, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, name, args...)
	cmd.Env = append(childEnv(), env...)
	out, errb := &tailBuf{max: 1 << 20}, &tailBuf{max: 1 << 20}
	cmd.Stdout, cmd.Stderr = out, errb
	cmd.WaitDelay = 3 * time.Second
	err := cmd.Run()
	res := Result{Stdout: out.String(), Stderr: errb.String()}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if tctx.Err() != nil {
		return res, ErrTimeout
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.Code = ee.ExitCode()
	default:
		res.Code = -1
		res.Stderr = err.Error()
		return res, nil
	}
	return res, nil
}

// R runs rclone; ConfigPath is RCLONE_CONFIG (rclone reads it from the environment too).
type R struct{ ConfigPath string }

func (r R) Run(ctx context.Context, timeout time.Duration, args ...string) (Result, error) {
	return Run(ctx, timeout, []string{"RCLONE_CONFIG=" + r.ConfigPath}, "rclone", args...)
}

// Configured: rclone.conf exists and is not empty.
func (r R) Configured() bool {
	st, err := os.Stat(r.ConfigPath)
	return err == nil && st.Size() > 0
}

// Remotes lists the remotes of rclone.conf ("gdrive:", ...); empty without a config.
func (r R) Remotes() []string {
	if _, err := os.Stat(r.ConfigPath); err != nil {
		return []string{}
	}
	res, err := r.Run(context.Background(), 8*time.Second, "listremotes")
	out := []string{}
	if err != nil || res.Code != 0 {
		return out
	}
	for _, l := range strings.Split(res.Stdout, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Type is the backend of a remote path ("gdrive:x" -> "drive"), "" when unknown.
func (r R) Type(remote string) string {
	name, _, ok := strings.Cut(remote, ":")
	if !ok || name == "" {
		return ""
	}
	res, err := r.Run(context.Background(), 8*time.Second, "listremotes", "--long")
	if err != nil || res.Code != 0 {
		return ""
	}
	for _, l := range Lines(res.Stdout) {
		if n, t, ok := strings.Cut(l, ":"); ok && n == name {
			if f := strings.Fields(t); len(f) > 0 {
				return f[0]
			}
		}
	}
	return ""
}

// Lines splits output into trimmed non-empty lines.
func Lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
