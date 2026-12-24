package auth

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDamagedAuthIsNotSetup(t *testing.T) {
	for _, body := range []string{"{", "{}", "[]", "null", `{"user":1}`, `{"user":"a"}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".auth.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := New(Options{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if s.Mode() != "damaged" || !s.Damaged() {
			t.Fatalf("%q mode %s damaged %v", body, s.Mode(), s.Damaged())
		}
		if s.CreateFirstAccount("admin", "password1") {
			t.Fatal("setup ran on a damaged auth file")
		}
		// ADMIN_PASS does not use the file: env login stays available, setup still does not.
		env, err := New(Options{DataDir: dir, AdminPass: "from-env"})
		if err != nil {
			t.Fatal(err)
		}
		if env.Mode() != "env" || env.Damaged() {
			t.Fatalf("%q env mode %s damaged %v", body, env.Mode(), env.Damaged())
		}
		if env.CreateFirstAccount("admin", "password1") {
			t.Fatal("setup ran in env mode")
		}
		if !env.CheckPassword("admin", "from-env") {
			t.Fatal("env password rejected")
		}
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".auth.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{DataDir: dir, Disabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Mode() != "disabled" || s.Damaged() {
		t.Fatalf("AUTH_DISABLED must ignore a damaged auth file: mode %s damaged %v", s.Mode(), s.Damaged())
	}
	s2, err := New(Options{DataDir: t.TempDir(), Disabled: true})
	if err != nil || s2.Mode() != "disabled" || s2.Damaged() {
		t.Fatalf("missing file with AUTH_DISABLED: %v %s", err, s2.Mode())
	}
}

func TestHoldStopsLoginBurst(t *testing.T) {
	s, err := New(Options{DataDir: t.TempDir(), LockSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	if !s.CreateFirstAccount("admin", "correcthorsebattery") {
		t.Fatal("setup")
	}
	const n = 8
	var wg sync.WaitGroup
	var hashed atomic.Int32
	start := make(chan struct{})
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			<-start
			release := s.Hold("10.0.0.9")
			defer release()
			if s.LockState("10.0.0.9") != "" {
				return
			}
			rel, ok := s.AcquireHash(context.Background())
			if !ok {
				return
			}
			good := s.CheckPassword("admin", "wrong-password")
			rel()
			hashed.Add(1)
			if good {
				t.Error("wrong password accepted")
				return
			}
			s.RecordFail("10.0.0.9", "login")
		}()
	}
	close(start)
	wg.Wait()
	if hashed.Load() != lockFails {
		t.Fatalf("scrypt ran %d times, want %d", hashed.Load(), lockFails)
	}
	if s.LockState("10.0.0.9") == "" {
		t.Fatal("IP not locked")
	}
	if len(s.gates) != 0 {
		t.Fatalf("gate leaked: %d", len(s.gates))
	}
}

func TestAcquireHashTimesOut(t *testing.T) {
	s, err := New(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := s.AcquireHash(context.Background())
	if !ok {
		t.Fatal("slot 1")
	}
	b, ok := s.AcquireHash(context.Background())
	if !ok {
		t.Fatal("slot 2")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, ok := s.AcquireHash(ctx); ok {
		t.Fatal("third slot should wait and then fail")
	}
	got := make(chan struct{})
	go func() {
		rel, ok := s.AcquireHash(context.Background())
		if !ok {
			t.Error("acquire after release")
			return
		}
		rel()
		close(got)
	}()
	time.Sleep(20 * time.Millisecond)
	a()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("waiter stuck")
	}
	b()
}
