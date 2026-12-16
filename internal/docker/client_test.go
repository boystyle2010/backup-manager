package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestDemux(t *testing.T) {
	var in bytes.Buffer
	in.Write(frame(1, "out "))
	in.Write(frame(2, "err"))
	in.Write([]byte{1, 0, 0}) // cut header at the end of the stream: ignored
	var out bytes.Buffer
	if err := demux(&in, &out); err != nil || out.String() != "out err" {
		t.Fatalf("%v %q", err, out.String())
	}
}

type fake struct {
	mu   sync.Mutex
	reqs []string
}

func startFake(t *testing.T) (*Client, *fake) {
	dir, err := os.MkdirTemp("/tmp", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
		switch {
		case r.URL.Path == "/containers/missing/json":
			w.WriteHeader(404)
		case r.URL.Path == "/containers/bad/start":
			w.WriteHeader(500)
			fmt.Fprint(w, `{"message":"cannot start"}`)
		case strings.HasSuffix(r.URL.Path, "/exec"):
			fmt.Fprint(w, `{"Id":"e1"}`)
		case r.URL.Path == "/exec/e1/start":
			conn, buf, _ := w.(http.Hijacker).Hijack()
			buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			buf.Write(frame(1, "dumped\n"))
			buf.Write(frame(2, "warning\n"))
			buf.Flush()
			conn.Close()
		case r.URL.Path == "/exec/e1/json":
			fmt.Fprint(w, `{"ExitCode":3,"Running":false}`)
		case r.URL.Path == "/images/create":
			fmt.Fprint(w, `{"status":"Pulling"}`+"\n"+`{"status":"Done"}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return New("unix://" + sock), f
}

func TestClient(t *testing.T) {
	c, f := startFake(t)
	ctx := context.Background()
	if _, err := c.Inspect(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	var api *APIError
	if err := c.Start(ctx, "bad"); !errors.As(err, &api) || api.Message != "cannot start" || api.Status != 500 {
		t.Fatalf("start error: %v", err)
	}
	code, out, err := c.Exec(ctx, "app1", []string{"sh", "-c", "pg_dump"})
	if err != nil || code != 3 || out != "dumped\nwarning\n" {
		t.Fatalf("exec: %d %q %v", code, out, err)
	}
	for _, img := range []string{"nginx", "nginx:1.27", "registry.lan:5000/team/app", "ghcr.io/a/b:v2"} {
		if err := c.Pull(ctx, img); err != nil {
			t.Fatal(img, err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	want := []string{"fromImage=nginx&tag=latest", "fromImage=nginx&tag=1.27", "fromImage=registry.lan%3A5000%2Fteam%2Fapp&tag=latest", "fromImage=ghcr.io%2Fa%2Fb&tag=v2"}
	i := 0
	for _, r := range f.reqs {
		if strings.HasPrefix(r, "POST /images/create?") {
			if r != "POST /images/create?"+want[i] {
				t.Errorf("pull %d: %s", i, r)
			}
			i++
		}
	}
}
