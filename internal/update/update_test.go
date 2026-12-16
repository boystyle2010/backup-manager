package update

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCheck(t *testing.T) {
	var calls atomic.Int32
	fail := atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		fmt.Fprint(w, `{"tag_name":"v1.2.0","html_url":"https://evil.example/x","body":"notes","published_at":"2026-12-01T00:00:00Z"}`)
	}))
	defer srv.Close()

	c := New("1.1.11", true)
	c.URL = srv.URL
	out, err := c.Check(false)
	if err != nil || out["has_update"] != true || out["latest"] != "1.2.0" {
		t.Fatalf("%v %v", out, err)
	}
	if out["url"] != "https://github.com/"+Repo+"/releases" {
		t.Fatalf("a link outside the repo must not be shown: %v", out["url"])
	}
	c.Check(false)
	if calls.Load() != 1 {
		t.Fatal("not cached")
	}

	// GitHub down and nothing cached: fails fast after the first try
	c2 := New("1.1.11", true)
	c2.URL = srv.URL
	fail.Store(true)
	for i := 0; i < 3; i++ {
		if _, err := c2.Check(true); !errors.Is(err, ErrFailed) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("GitHub asked %d times while down", calls.Load()-1)
	}

	if out, _ := New("1.1.11", false).Check(true); out["has_update"] != false {
		t.Fatal("disabled")
	}
	if !newer(verTuple("1.10.0"), verTuple("v1.9.9")) || newer(verTuple("1.2"), verTuple("1.2.0")) {
		t.Fatal("version compare")
	}
}
