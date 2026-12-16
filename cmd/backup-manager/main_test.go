package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthcheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	if healthcheck("0.0.0.0:"+port) != 0 {
		t.Fatal("healthy server reported unhealthy")
	}
	srv.Close()
	if healthcheck("0.0.0.0:"+port) != 1 || healthcheck("no-port") != 1 {
		t.Fatal("down server reported healthy")
	}
}
