// Package docker is a small Docker Engine API client over the unix socket (DOCKER_HOST, default
// unix:///var/run/docker.sock): only what backup and restore need, no SDK.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrNotFound is returned for an unknown container / image.
var ErrNotFound = errors.New("not found")

type Client struct {
	network, addr string
	http          *http.Client
}

// New connects to host ("unix:///var/run/docker.sock" or "tcp://host:port").
func New(host string) *Client {
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	c := &Client{network: "unix", addr: strings.TrimPrefix(host, "unix://")}
	if strings.HasPrefix(host, "tcp://") {
		c.network, c.addr = "tcp", strings.TrimPrefix(host, "tcp://")
	}
	c.http = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, c.network, c.addr)
		},
		MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second,
	}}
	return c
}

// APIError is a non-2xx answer of the daemon.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("docker: %s (%d)", e.Message, e.Status) }

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	u := "http://docker" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return ErrNotFound
	}
	if resp.StatusCode >= 300 && resp.StatusCode != 304 {
		var e struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		if json.Unmarshal(b, &e) != nil || e.Message == "" {
			e.Message = strings.TrimSpace(string(b))
		}
		return &APIError{resp.StatusCode, e.Message}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	d := json.NewDecoder(resp.Body)
	d.UseNumber()
	return d.Decode(out)
}

func (c *Client) Ping(ctx context.Context) error { return c.do(ctx, "GET", "/_ping", nil, nil, nil) }

// Container is the output of inspect, kept raw (it is written to container_spec.json as is).
type Container map[string]any

func (c Container) str(path ...string) string {
	var cur any = map[string]any(c)
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[p]
	}
	s, _ := cur.(string)
	return s
}

func (c Container) ID() string     { return c.str("Id") }
func (c Container) Name() string   { return strings.TrimPrefix(c.str("Name"), "/") }
func (c Container) Image() string  { return c.str("Config", "Image") }
func (c Container) Status() string { return c.str("State", "Status") }
func (c Container) NetworkMode() string {
	if m := c.str("HostConfig", "NetworkMode"); m != "" {
		return m
	}
	return "default"
}

// Labels are Config.Labels (docker inspect). Values that are not strings are skipped.
func (c Container) Labels() map[string]string {
	cfg, _ := c["Config"].(map[string]any)
	if cfg == nil {
		return nil
	}
	return stringMap(cfg["Labels"])
}

func stringMap(v any) map[string]string {
	switch m := v.(type) {
	case map[string]string:
		return m
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, val := range m {
			if s, ok := val.(string); ok {
				out[k] = s
			}
		}
		return out
	default:
		return nil
	}
}

// Mount is one entry of "Mounts".
type Mount struct {
	Type, Source, Destination string
	ReadOnly                  bool
}

func (c Container) Mounts() []Mount {
	var out []Mount
	list, _ := c["Mounts"].([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		get := func(k string) string { s, _ := m[k].(string); return s }
		t := get("Type")
		if t == "" {
			t = "bind"
		}
		out = append(out, Mount{t, get("Source"), get("Destination"), m["RW"] == false})
	}
	return out
}

// Summaries returns name, labels and mounts of every container in one request (List inspects each).
func (c *Client) Summaries(ctx context.Context) ([]Container, error) {
	var short []struct {
		Id     string
		Names  []string
		Labels map[string]any
		Mounts []any
	}
	if err := c.do(ctx, "GET", "/containers/json", url.Values{"all": {"1"}}, nil, &short); err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(short))
	for _, s := range short {
		name := ""
		for _, n := range s.Names { // links add names like "/other/alias"
			if strings.Count(n, "/") == 1 {
				name = n
			}
		}
		out = append(out, Container{"Id": s.Id, "Name": name, "Config": map[string]any{"Labels": s.Labels}, "Mounts": s.Mounts})
	}
	return out, nil
}

// List returns every container (inspect data).
func (c *Client) List(ctx context.Context) ([]Container, error) {
	var short []struct{ Id string }
	if err := c.do(ctx, "GET", "/containers/json", url.Values{"all": {"1"}}, nil, &short); err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(short))
	for _, s := range short {
		ct, err := c.Inspect(ctx, s.Id)
		if errors.Is(err, ErrNotFound) {
			continue // removed meanwhile
		}
		if err != nil {
			return nil, err
		}
		out = append(out, ct)
	}
	return out, nil
}

func (c *Client) Inspect(ctx context.Context, name string) (Container, error) {
	var ct Container
	if err := c.do(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil, nil, &ct); err != nil {
		return nil, err
	}
	return ct, nil
}

func (c *Client) Stop(ctx context.Context, id string, timeoutSec int) error {
	err := c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/stop", url.Values{"t": {fmt.Sprint(timeoutSec)}}, nil, nil)
	return err
}

func (c *Client) Start(ctx context.Context, id string) error {
	return c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/start", nil, nil, nil)
}

// Rename gives a container another name. The daemon refuses a name that is in use (409).
func (c *Client) Rename(ctx context.Context, id, name string) error {
	return c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/rename", url.Values{"name": {name}}, nil, nil)
}

func (c *Client) Remove(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}}, nil, nil)
}

// Create creates a container from an API body (Image, Cmd, HostConfig, ...) and returns its id.
func (c *Client) Create(ctx context.Context, name string, body map[string]any) (string, error) {
	var res struct{ Id string }
	err := c.do(ctx, "POST", "/containers/create", url.Values{"name": {name}}, body, &res)
	return res.Id, err
}

func (c *Client) NetworkNames(ctx context.Context) ([]string, error) {
	var nets []struct{ Name string }
	if err := c.do(ctx, "GET", "/networks", nil, nil, &nets); err != nil {
		return nil, err
	}
	out := make([]string, len(nets))
	for i, n := range nets {
		out[i] = n.Name
	}
	return out, nil
}

func (c *Client) NetworkCreate(ctx context.Context, name string) error {
	return c.do(ctx, "POST", "/networks/create", nil, map[string]any{"Name": name, "Driver": "bridge"}, nil)
}

// NetworkConnect attaches a container to one more network. cfg is an EndpointSettings object.
func (c *Client) NetworkConnect(ctx context.Context, network, id string, cfg map[string]any) error {
	return c.do(ctx, "POST", "/networks/"+url.PathEscape(network)+"/connect", nil, map[string]any{"Container": id, "EndpointConfig": cfg}, nil)
}

func (c *Client) ImageExists(ctx context.Context, name string) (bool, error) {
	err := c.do(ctx, "GET", "/images/"+name+"/json", nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Pull pulls an image ("repo", "repo:tag", "host:5000/repo:tag" or "repo@sha256:...").
func (c *Client) Pull(ctx context.Context, image string) error {
	q := url.Values{"fromImage": {image}}
	if !strings.Contains(image, "@") {
		slash := strings.LastIndex(image, "/")
		if i := strings.LastIndex(image, ":"); i > slash {
			q.Set("fromImage", image[:i])
			q.Set("tag", image[i+1:])
		} else {
			q.Set("tag", "latest")
		}
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://docker/images/create?"+q.Encode(), nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &APIError{resp.StatusCode, strings.TrimSpace(string(b))}
	}
	d := json.NewDecoder(resp.Body)
	for {
		var msg struct{ Error string }
		if err := d.Decode(&msg); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if msg.Error != "" {
			return errors.New(msg.Error)
		}
	}
}

// Exec runs cmd inside a running container and returns its exit code and output (stdout + stderr,
// last 64 KiB). The context bounds the run.
func (c *Client) Exec(ctx context.Context, id string, cmd []string) (int, string, error) {
	var created struct{ Id string }
	err := c.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/exec", nil,
		map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": cmd}, &created)
	if err != nil {
		return -1, "", err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, c.network, c.addr)
	if err != nil {
		return -1, "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	body := `{"Detach":false,"Tty":false}`
	fmt.Fprintf(conn, "POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\n"+
		"Connection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s", created.Id, len(body), body)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return -1, "", err
	}
	if resp.StatusCode != 101 && resp.StatusCode != 200 {
		return -1, "", &APIError{resp.StatusCode, "exec start"}
	}
	var src io.Reader = br
	if resp.StatusCode == 200 && resp.Body != nil {
		src = resp.Body // daemon without upgrade: the stream is the body
	}
	out := &tail{max: 64 * 1024}
	if err := demux(src, out); err != nil && ctx.Err() != nil {
		return -1, out.String(), ctx.Err()
	}
	var info struct {
		ExitCode int
		Running  bool
	}
	for i := 0; i < 50; i++ { // the exit code can lag a moment behind the end of the stream
		if err := c.do(ctx, "GET", "/exec/"+created.Id+"/json", nil, nil, &info); err != nil {
			return -1, out.String(), err
		}
		if !info.Running {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return info.ExitCode, out.String(), nil
}

// demux reads Docker's multiplexed stream (8-byte header: stream, 0, 0, 0, size BE uint32).
func demux(r io.Reader, w io.Writer) error {
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		n := binary.BigEndian.Uint32(hdr[4:])
		if _, err := io.CopyN(w, r, int64(n)); err != nil {
			return err
		}
	}
}

type tail struct {
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.buf) }
