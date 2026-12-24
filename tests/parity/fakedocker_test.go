package parity

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDocker is a tiny Docker Engine API on a unix socket: enough for the Python docker SDK and the
// Go client (list, inspect, stop / start, exec, create, remove, networks, images). "exec" runs the
// command with sh on the test machine.
type fakeDocker struct {
	sock string
	mu   sync.Mutex
	ctrs map[string]*fakeCtr // by id
	nets []string
	exec map[string]*fakeExec
	log  []string // "start app1", "stop app1", "create app1", "remove app1", "pull img"
}

type fakeCtr struct {
	ID, Name, Image, Status string
	Mounts                  []map[string]any
	Created                 map[string]any // body of POST /containers/create (recreated containers)
	Env                     []string
}

type fakeExec struct {
	ctr  string
	cmd  []string
	code int
	done bool
}

func newFakeDocker(t *testing.T) *fakeDocker {
	d := &fakeDocker{sock: filepath.Join(shortTemp(t), "docker.sock"), ctrs: map[string]*fakeCtr{},
		nets: []string{"bridge", "host", "none"}, exec: map[string]*fakeExec{}}
	l, err := net.Listen("unix", d.sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: d}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return d
}

// shortTemp: unix socket paths must stay under ~100 bytes.
func shortTemp(t *testing.T) string {
	dir, err := makeShortDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeAll(dir) })
	return dir
}

func (d *fakeDocker) host() string { return "DOCKER_HOST=unix://" + d.sock }

func randID() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// add creates a running container with bind mounts (source -> destination).
func (d *fakeDocker) add(name, image string, mounts ...[2]string) *fakeCtr {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := &fakeCtr{ID: randID(), Name: name, Image: image, Status: "running", Env: []string{"SECRET=x"}}
	for _, m := range mounts {
		c.Mounts = append(c.Mounts, map[string]any{"Type": "bind", "Source": m[0], "Destination": m[1], "RW": true})
	}
	d.ctrs[c.ID] = c
	return c
}

func (d *fakeDocker) byName(name string) *fakeCtr {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.ctrs {
		if c.Name == name || c.ID == name || strings.HasPrefix(c.ID, name) && len(name) >= 12 {
			return c
		}
	}
	return nil
}

func (d *fakeDocker) status(c *fakeCtr) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return c.Status
}

func (d *fakeDocker) events() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.log...)
}

func (c *fakeCtr) inspect() map[string]any {
	binds := []any{}
	for _, m := range c.Mounts {
		binds = append(binds, fmt.Sprintf("%s:%s", m["Source"], m["Destination"]))
	}
	return map[string]any{
		"Id": c.ID, "Name": "/" + c.Name, "Created": "2026-01-01T00:00:00Z",
		"State":  map[string]any{"Status": c.Status, "Running": c.Status == "running"},
		"Config": map[string]any{"Image": c.Image, "Hostname": c.Name, "Env": c.Env, "Cmd": []any{"run"}, "Labels": map[string]any{"a": "b"}, "ExposedPorts": map[string]any{"80/tcp": map[string]any{}}},
		"HostConfig": map[string]any{"NetworkMode": "appnet", "Binds": binds, "RestartPolicy": map[string]any{"Name": "unless-stopped"},
			"PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostPort": "8080"}}}, "Privileged": false},
		"Mounts": c.Mounts,
	}
}

var versionPrefix = regexp.MustCompile(`^/v[0-9.]+`)

func writeJ(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (d *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := versionPrefix.ReplaceAllString(r.URL.Path, "")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	notFound := func() { writeJ(w, 404, map[string]string{"message": "No such object: " + p}) }
	switch {
	case p == "/_ping":
		w.Write([]byte("OK"))
	case p == "/version":
		writeJ(w, 200, map[string]any{"ApiVersion": "1.45", "Version": "26.0.0", "MinAPIVersion": "1.24"})
	case p == "/containers/json":
		d.mu.Lock()
		out := []map[string]any{}
		for _, c := range d.ctrs {
			out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "Image": c.Image, "State": c.Status})
		}
		d.mu.Unlock()
		writeJ(w, 200, out)
	case p == "/containers/create" && r.Method == "POST":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		name := r.URL.Query().Get("name")
		if d.byName(name) != nil {
			writeJ(w, 409, map[string]string{"message": "Conflict. The container name is already in use"})
			return
		}
		img, _ := body["Image"].(string)
		c := &fakeCtr{ID: randID(), Name: name, Image: img, Status: "created", Created: body}
		d.mu.Lock()
		d.ctrs[c.ID] = c
		d.log = append(d.log, "create "+name)
		d.mu.Unlock()
		writeJ(w, 201, map[string]any{"Id": c.ID, "Warnings": []any{}})
	case len(parts) >= 2 && parts[0] == "containers":
		c := d.byName(parts[1])
		if c == nil {
			notFound()
			return
		}
		action := ""
		if len(parts) > 2 {
			action = parts[2]
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		switch {
		case r.Method == "GET" && action == "json":
			writeJ(w, 200, c.inspect())
		case r.Method == "POST" && action == "stop":
			c.Status = "exited"
			d.log = append(d.log, "stop "+c.Name)
			w.WriteHeader(204)
		case r.Method == "POST" && action == "start":
			c.Status = "running"
			d.log = append(d.log, "start "+c.Name)
			w.WriteHeader(204)
		case r.Method == "POST" && action == "rename":
			name := r.URL.Query().Get("name")
			for _, o := range d.ctrs { // d.mu is held: byName would deadlock
				if o.Name == name {
					writeJ(w, 409, map[string]string{"message": "Conflict. The container name is already in use"})
					return
				}
			}
			c.Name = name
			w.WriteHeader(204)
		case r.Method == "DELETE" && action == "":
			delete(d.ctrs, c.ID)
			d.log = append(d.log, "remove "+c.Name)
			w.WriteHeader(204)
		case r.Method == "POST" && action == "exec":
			var body struct{ Cmd []string }
			json.NewDecoder(r.Body).Decode(&body)
			id := randID()
			d.exec[id] = &fakeExec{ctr: c.ID, cmd: body.Cmd}
			writeJ(w, 201, map[string]string{"Id": id})
		default:
			notFound()
		}
	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "start":
		d.mu.Lock()
		ex := d.exec[parts[1]]
		d.mu.Unlock()
		if ex == nil {
			notFound()
			return
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(ex.cmd[0], ex.cmd[1:]...)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			code = 127
		}
		d.mu.Lock()
		ex.code, ex.done = code, true
		d.mu.Unlock()
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		buf.Flush()
		time.Sleep(50 * time.Millisecond) // like Docker: the output comes after the upgrade answer
		frame := func(stream byte, data []byte) {
			if len(data) == 0 {
				return
			}
			h := make([]byte, 8)
			h[0] = stream
			binary.BigEndian.PutUint32(h[4:], uint32(len(data)))
			buf.Write(h)
			buf.Write(data)
		}
		frame(1, stdout.Bytes())
		frame(2, stderr.Bytes())
		buf.Flush()
	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "json":
		d.mu.Lock()
		ex := d.exec[parts[1]]
		d.mu.Unlock()
		if ex == nil {
			notFound()
			return
		}
		writeJ(w, 200, map[string]any{"ExitCode": ex.code, "Running": !ex.done, "ID": parts[1]})
	case p == "/networks" && r.Method == "GET":
		d.mu.Lock()
		out := []map[string]any{}
		for _, n := range d.nets {
			out = append(out, map[string]any{"Name": n, "Id": n})
		}
		d.mu.Unlock()
		writeJ(w, 200, out)
	case p == "/networks/create" && r.Method == "POST":
		var body struct{ Name string }
		json.NewDecoder(r.Body).Decode(&body)
		d.mu.Lock()
		d.nets = append(d.nets, body.Name)
		d.log = append(d.log, "network "+body.Name)
		d.mu.Unlock()
		writeJ(w, 201, map[string]string{"Id": body.Name})
	case len(parts) == 2 && parts[0] == "networks":
		writeJ(w, 200, map[string]any{"Name": parts[1], "Id": parts[1]})
	case p == "/images/create" && r.Method == "POST":
		d.mu.Lock()
		d.log = append(d.log, "pull "+r.URL.Query().Get("fromImage")+":"+r.URL.Query().Get("tag"))
		d.mu.Unlock()
		writeJ(w, 200, map[string]string{"status": "Downloaded"})
	case len(parts) >= 3 && parts[0] == "images" && parts[len(parts)-1] == "json":
		writeJ(w, 200, map[string]any{"Id": "sha256:" + randID(), "RepoTags": []string{strings.Join(parts[1:len(parts)-1], "/")}})
	default:
		notFound()
	}
}

var _ = bufio.NewReader
