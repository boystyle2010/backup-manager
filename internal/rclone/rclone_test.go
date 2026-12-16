package rclone

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	t.Setenv("ADMIN_PASS", "secret-pass")
	res, err := Run(context.Background(), 5*time.Second, []string{"X_EXTRA=1"}, "sh", "-c", `echo out; echo err >&2; env; exit 3`)
	if err != nil || res.Code != 3 || !strings.HasPrefix(res.Stdout, "out\n") || res.Stderr != "err\n" {
		t.Fatalf("%v %+v", err, res)
	}
	if strings.Contains(res.Stdout, "secret-pass") || !strings.Contains(res.Stdout, "X_EXTRA=1") {
		t.Fatal("child environment: ADMIN_PASS must be removed, extra env kept")
	}
	if res, _ := Run(context.Background(), time.Second, nil, "/nonexistent/bin"); res.Code != -1 {
		t.Fatalf("missing binary: %+v", res)
	}
}

func TestRunTimeoutAndCancel(t *testing.T) {
	start := time.Now()
	if _, err := Run(context.Background(), 200*time.Millisecond, nil, "sleep", "10"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := Run(ctx, time.Minute, nil, "sleep", "10"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("children were not killed")
	}
}

// Output that nobody would read can never block the child; only the tail is kept.
func TestRunLargeOutput(t *testing.T) {
	res, err := Run(context.Background(), 20*time.Second, nil, "sh", "-c", `head -c 5000000 /dev/zero | tr '\0' a; echo END`)
	if err != nil || res.Code != 0 || len(res.Stdout) != 1<<20 || !strings.HasSuffix(res.Stdout, "aEND\n") {
		t.Fatalf("%v code=%d len=%d", err, res.Code, len(res.Stdout))
	}
}

func TestLines(t *testing.T) {
	if l := Lines(" a \n\n b\n"); len(l) != 2 || l[0] != "a" || l[1] != "b" {
		t.Fatal(l)
	}
}
