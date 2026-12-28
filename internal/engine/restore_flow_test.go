package engine

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boystyle2010/backup-manager/internal/config"
	"github.com/boystyle2010/backup-manager/internal/docker"
	"github.com/boystyle2010/backup-manager/internal/history"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

// flowDocker is one container "app" plus whatever a restore creates.
type flowDocker struct {
	stops int
	state func() map[string]any // of a started container
	sync.Mutex
	names                 map[string]string // id -> name
	running               map[string]bool
	inspect, created      map[string]any
	failCreate, failStart bool
	failConnect           bool
	nets                  []string                  // network calls
	others                map[string]map[string]any // running, only listed and inspected
}

func (f *flowDocker) byName(n string) string {
	for id, name := range f.names {
		if n == id || n == name {
			return id
		}
	}
	return ""
}

func (f *flowDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	refuse := func(code int) { w.WriteHeader(code); io.WriteString(w, `{"message":"refused"}`) }
	if parts[0] == "networks" && r.Method == "POST" {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		if parts[1] == "create" {
			f.nets = append(f.nets, "create "+b["Name"].(string))
			return
		}
		j, _ := json.Marshal(b["EndpointConfig"])
		f.nets = append(f.nets, "connect "+parts[1]+" "+string(j))
		if f.failConnect {
			refuse(500)
		}
		return
	}
	if parts[0] != "containers" {
		io.WriteString(w, `[]`)
		return
	}
	if parts[1] == "json" {
		ids := []map[string]any{{"Id": f.byName("app"), "Names": []string{"/app"}, "Mounts": f.inspect["Mounts"]}}
		for n, o := range f.others {
			ids = append(ids, map[string]any{"Id": n, "Names": []string{"/" + n}, "Mounts": o["Mounts"], "Labels": o["Labels"]})
		}
		json.NewEncoder(w).Encode(ids)
		return
	}
	if o := f.others[parts[1]]; o != nil {
		o["Id"], o["Name"], o["State"] = parts[1], "/"+parts[1], map[string]any{"Status": "running"}
		json.NewEncoder(w).Encode(o)
		return
	}
	if parts[1] == "create" {
		if f.failCreate || f.byName(r.URL.Query().Get("name")) != "" {
			refuse(409)
			return
		}
		f.created = map[string]any{}
		json.NewDecoder(r.Body).Decode(&f.created)
		f.names["new"] = r.URL.Query().Get("name")
		io.WriteString(w, `{"Id":"new"}`)
		return
	}
	id := f.byName(parts[1])
	if id == "" {
		refuse(404)
		return
	}
	switch {
	case r.Method == "DELETE":
		delete(f.names, id)
	case parts[2] == "stop":
		f.running[id] = false
		f.stops++
	case parts[2] == "start":
		if id == "new" && f.failStart {
			refuse(500)
			return
		}
		f.running[id] = true
	case parts[2] == "rename":
		if f.byName(r.URL.Query().Get("name")) != "" {
			refuse(409)
			return
		}
		f.names[id] = r.URL.Query().Get("name")
	default:
		out := map[string]any{}
		for k, v := range f.inspect {
			out[k] = v
		}
		out["Id"] = id
		out["State"] = map[string]any{"Status": map[bool]string{true: "running", false: "exited"}[f.running[id]]}
		if f.running[id] && f.state != nil {
			out["State"] = f.state()
		}
		json.NewEncoder(w).Encode(out)
	}
}

type flow struct {
	*testing.T
	*Engine
	d          *flowDocker
	root, data string
}

func newFlow(t *testing.T, mounts ...string) *flow {
	startWatch, startPoll = 60*time.Millisecond, 10*time.Millisecond
	root := t.TempDir()
	x := &flow{T: t, root: root, data: filepath.Join(root, "data")}
	var ms []any
	for _, m := range mounts {
		ms = append(ms, map[string]any{"Type": "bind", "Source": filepath.Join(x.data, m), "Destination": "/" + m})
	}
	x.d = &flowDocker{names: map[string]string{"old": "app"}, running: map[string]bool{"old": true}, inspect: map[string]any{
		"Name": "/app", "Config": map[string]any{"Image": "img", "Env": []any{"TOKEN=SECRET123"}}, "Mounts": ms,
		"HostConfig": map[string]any{"NetworkMode": "bridge"}}}
	srv := httptest.NewServer(x.d)
	t.Cleanup(srv.Close)
	br := filepath.Join(root, "bk")
	st := settings.NewStore(br)
	os.MkdirAll(filepath.Join(br, "apps"), 0o755)
	if err := st.Update(func(s settings.S) {
		s["min_free_ssd_gb"], s["backup_mode"], s["encryption_password"] = 0.0, "local", "pw-of-the-backup"
	}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{BackupRoot: br, SelfContainer: "backup-manager", RestoreRoots: []string{x.data},
		RcloneConfig: filepath.Join(root, "rclone.conf")}, st, history.New(filepath.Join(br, "history.json")),
		docker.New("tcp://"+strings.TrimPrefix(srv.URL, "http://")))
	if err != nil {
		t.Fatal(err)
	}
	x.Engine = e
	return x
}

func (x *flow) put(name, s string) {
	x.Helper()
	p := filepath.Join(x.data, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		x.Fatal(err)
	}
}

func (x *flow) want(name, s string) {
	x.Helper()
	if b, err := os.ReadFile(filepath.Join(x.data, name)); err != nil || string(b) != s {
		x.Fatalf("%s = %q (%v), want %q", name, b, err, s)
	}
}

func (x *flow) set(k string, v any) {
	if err := x.Settings.Update(func(s settings.S) { s[k] = v }); err != nil {
		x.Fatal(err)
	}
}

func (x *flow) backup() string {
	x.Helper()
	r := x.Tasks.Claim("backup", "t", "", 1)
	defer r.Finish()
	m, err := x.BackupApp(r, "app", true)
	if err != nil {
		x.Fatal(err)
	}
	return str(m, "version_id")
}

func (x *flow) restore(q RestoreRequest) (string, error) {
	q.App = "app"
	r := x.Tasks.Claim("restore", "t", "", 1)
	defer r.Finish()
	return x.Restore(r, q)
}

func (x *flow) resign(ver string, change func(m map[string]any)) {
	p := filepath.Join(x.verDir("app", ver), "manifest.json")
	m, err := readManifest(p)
	if err != nil {
		x.Fatal(err)
	}
	change(m)
	delete(m, "sig")
	m["sig"] = x.Signer.Sign(m)
	writeJSON(p, m)
}

// legacy turns an encrypted version into what 2.0.4 wrote: plaintext spec, its hash signed.
func (x *flow) legacy() string {
	x.Helper()
	x.set("encryption_enabled", true)
	ver := x.backup()
	d := x.verDir("app", ver)
	b, err := decryptSpec(filepath.Join(d, specEncName), "pw-of-the-backup")
	if err != nil {
		x.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, specName), b, 0o600)
	os.Remove(filepath.Join(d, specEncName))
	x.resign(ver, func(m map[string]any) { m["spec_sha256"] = sha256Hex(b) })
	return ver
}

func names(dir string) string {
	var out []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

// ---- mounts missing from the archive ----

func TestRestoreStopsBeforeSwapWhenMountedFileIsMissing(t *testing.T) {
	x := newFlow(t, "a", "conf.old")
	x.put("a/x", "saved")
	x.put("conf.old", "saved")
	ver := x.backup()
	x.put("a/x", "live")
	x.put("conf.old", "live")
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	x.want("conf.old", "saved") // a mounted file is backed up whatever its name

	// a version up to 2.0.8 lists the mount but left the file out
	x.resign(ver, func(m map[string]any) { m["mounts_map"].([]any)[1].(map[string]any)["arcname"] = "mount_9" })
	x.put("a/x", "live")
	_, err := x.restore(RestoreRequest{Version: ver})
	if ue, ok := err.(*UserError); !ok || ue.Status != 409 || !strings.Contains(ue.Msg, "conf.old") {
		t.Fatalf("must stop: %v", err)
	}
	x.want("a/x", "live") // nothing swapped
	if !x.d.running["old"] {
		t.Fatal("container not started again")
	}
	msg, err := x.restore(RestoreRequest{Version: ver, AllowMissing: true})
	if err != nil || !strings.Contains(msg, "Cảnh báo") || !strings.Contains(msg, "conf.old") {
		t.Fatalf("%q %v", msg, err)
	}
	x.want("a/x", "saved")
}

func TestRestoreWarnsAboutSocket(t *testing.T) {
	x := newFlow(t, "a", "s.sock")
	x.put("a/x", "saved")
	l, err := net.Listen("unix", filepath.Join(x.data, "s.sock"))
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	msg, err := x.restore(RestoreRequest{Version: x.backup()})
	if err != nil || !strings.Contains(msg, "Cảnh báo") || !strings.Contains(msg, "s.sock") {
		t.Fatalf("%q %v", msg, err)
	}
}

func TestRestorePutsMountsBackWhenOneFails(t *testing.T) {
	x := newFlow(t, "a", "a/in", "new", "p/b") // a/in lies inside a; new does not exist any more
	for _, f := range []string{"a/x", "a/in/x", "new/x", "p/b/x"} {
		x.put(f, "saved")
	}
	ver := x.backup()
	x.put("a/x", "live")
	x.put("a/in/x", "live")
	os.RemoveAll(filepath.Join(x.data, "new"))
	os.RemoveAll(filepath.Join(x.data, "p"))
	x.put("p", "a file where the folder should be")
	if _, err := x.restore(RestoreRequest{Version: ver}); err == nil {
		t.Fatal("must fail")
	}
	x.want("a/x", "live")
	x.want("a/in/x", "live")
	if got := names(x.data); got != "a p" { // nothing left behind either
		t.Fatalf("data folder: %s", got)
	}
	if !x.d.running["old"] {
		t.Fatal("container not started again")
	}
	os.Remove(filepath.Join(x.data, "p"))
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a/x", "a/in/x", "new/x", "p/b/x"} {
		x.want(f, "saved")
	}
	if got := names(x.data); got != "a new p" {
		t.Fatalf("data folder: %s", got)
	}
}

func TestRestoreNamesContainersThatShareData(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	ver := x.backup()
	ct := func(src string) map[string]any {
		return map[string]any{"Mounts": []any{map[string]any{"Type": "bind", "Source": src, "Destination": "/d"}}}
	}
	x.d.others = map[string]map[string]any{"same": ct(filepath.Join(x.data, "a")), "inside": ct(filepath.Join(x.data, "a/sub")),
		"parent": ct(x.data), "similar": ct(filepath.Join(x.data, "ab"))}
	msg, err := x.restore(RestoreRequest{Version: ver})
	if err != nil || !strings.HasSuffix(msg, ": inside, same.") {
		t.Fatalf("%q %v", msg, err)
	}
}

// ---- recreate ----

func TestRecreateKeepsOldContainerUntilNewOneRuns(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	host := x.d.inspect["HostConfig"].(map[string]any)
	extra := map[string]any{"Mounts": []any{map[string]any{"Type": "volume", "Source": "v", "Target": "/v"}},
		"Tmpfs": map[string]any{"/t": ""}, "DeviceRequests": []any{map[string]any{"Driver": "nvidia"}}, "ShmSize": 1 << 27,
		"SecurityOpt": []any{"no-new-privileges"}, "Runtime": "nvidia", "Sysctls": map[string]any{"net.core.somaxconn": "1"},
		"Memory": 1 << 28, "MemorySwap": 1 << 29, "MemoryReservation": 1 << 27}
	for k, v := range extra {
		host[k] = v
	}
	x.d.inspect["NetworkSettings"] = map[string]any{"Networks": map[string]any{"second": map[string]any{}}}
	ver := x.backup()
	for _, c := range []struct{ create, start, connect bool }{{true, false, false}, {false, true, false}, {false, false, true}} {
		x.put("a/x", "live")
		x.d.failCreate, x.d.failStart, x.d.failConnect = c.create, c.start, c.connect
		if _, err := x.restore(RestoreRequest{Version: ver, Recreate: true}); err == nil {
			t.Fatal("must fail")
		}
		if len(x.d.names) != 1 || x.d.names["old"] != "app" || !x.d.running["old"] {
			t.Fatalf("%+v: old container not put back: %v %v", c, x.d.names, x.d.running)
		}
		x.want("a/x", "live") // and its data
		if got := names(x.data); got != "a" {
			t.Fatalf("left behind: %s", got)
		}
	}
	x.d.failCreate, x.d.failStart, x.d.failConnect = false, false, false
	if _, err := x.restore(RestoreRequest{Version: ver, Recreate: true}); err != nil {
		t.Fatal(err)
	}
	if len(x.d.names) != 1 || x.d.names["new"] != "app" || !x.d.running["new"] {
		t.Fatalf("%v %v", x.d.names, x.d.running)
	}
	got := x.d.created["HostConfig"].(map[string]any)
	for k, v := range extra {
		a, _ := json.Marshal(got[k])
		b, _ := json.Marshal(v)
		if string(a) != string(b) {
			t.Errorf("%s = %s, want %s", k, a, b)
		}
	}
}

func TestRestoreWarnsWhenContainerDies(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	ver := x.backup()
	n, slow := 0, 0
	for name, c := range map[string]struct {
		state func() map[string]any
		want  string
	}{
		"runs":    {func() map[string]any { return map[string]any{"Status": "running", "StartedAt": "1"} }, ""},
		"job":     {func() map[string]any { return map[string]any{"Status": "exited", "ExitCode": 0} }, ""},
		"paused":  {func() map[string]any { return map[string]any{"Status": "paused", "StartedAt": "1"} }, "(trạng thái paused)"},
		"created": {func() map[string]any { return map[string]any{"Status": "created", "ExitCode": 0} }, "(trạng thái created)"},
		"slow": {func() map[string]any { // created at first, then runs
			if slow++; slow%3 != 0 {
				return map[string]any{"Status": "created", "StartedAt": "1"}
			}
			slow--
			return map[string]any{"Status": "running", "StartedAt": "1"}
		}, ""},
		"dies":  {func() map[string]any { return map[string]any{"Status": "exited", "ExitCode": 3} }, "(mã thoát 3)"},
		"loops": {func() map[string]any { return map[string]any{"Status": "restarting", "ExitCode": 3} }, "khởi động lại liên tục"},
		"between": {func() map[string]any {
			n++
			return map[string]any{"Status": "running", "StartedAt": string(rune('a' + n))}
		}, "khởi động lại liên tục"},
	} {
		for _, recreate := range []bool{false, true} {
			x.d.names, x.d.running, x.d.state = map[string]string{"old": "app"}, map[string]bool{"old": true}, nil
			x.put("a/x", "live")
			// only after the start: before it the container runs normally
			stopped := false
			x.d.state = func() map[string]any {
				if b, _ := os.ReadFile(filepath.Join(x.data, "a/x")); string(b) == "saved" {
					stopped = true
				}
				if !stopped {
					return map[string]any{"Status": "running"}
				}
				return c.state()
			}
			msg, err := x.restore(RestoreRequest{Version: ver, Recreate: recreate})
			if err != nil || strings.Contains(msg, "Cảnh báo") != (c.want != "") || !strings.Contains(msg, c.want) {
				t.Errorf("%s recreate=%v: %q %v", name, recreate, msg, err)
			}
			x.want("a/x", "saved") // never undone
		}
	}
}

func TestRestoreStopsACrashLoop(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	ver := x.backup()
	x.d.state = func() map[string]any { return map[string]any{"Status": "restarting"} }
	x.d.stops = 0
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil || x.d.stops != 1 || !x.d.running["old"] {
		t.Fatalf("stops %d %v", x.d.stops, err)
	}
}

func TestRestoreWithoutOldContainerKeepsData(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	ver := x.backup()
	x.put("a/x", "live")
	x.d.names, x.d.failStart = map[string]string{}, true
	if _, err := x.restore(RestoreRequest{Version: ver}); err == nil || !strings.Contains(err.Error(), "Dữ liệu đã khôi phục xong") {
		t.Fatal(err)
	}
	x.want("a/x", "saved")
	if got := names(x.data); got != "a" || len(x.d.names) != 0 {
		t.Fatalf("%s %v", got, x.d.names)
	}
}

func TestContainerBodyAndNetworks(t *testing.T) {
	var spec map[string]any
	json.Unmarshal([]byte(`{"Id":"0123456789abcdef","Config":{"Image":"img","Hostname":"h","Tty":true,"AttachStdout":true,"Healthcheck":{"Test":["NONE"]},"StopSignal":"SIGINT","Shell":null},
		"HostConfig":{"NetworkMode":"front","NanoCpus":5,"Ulimits":[{"Name":"nofile"}],"LogConfig":{"Type":"local"},"GroupAdd":["44"],"PidMode":"host","MaskedPaths":["/proc/kcore"],"ReadonlyPaths":[],"ContainerIDFile":"/x"},
		"NetworkSettings":{"Networks":{"front":{"Aliases":["web","0123456789ab"],"IPAMConfig":{"IPv4Address":"10.9.0.5"},"IPAddress":"10.9.0.5","MacAddress":"02:42:0a:09:00:05"},
			"back":{"Aliases":["db-client"],"IPAMConfig":{},"IPAddress":"10.8.0.2"},"aux":{"Aliases":null,"IPAMConfig":null}}}}`), &spec)
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	if got, want := js(containerBody(spec, "front")), `{"AttachStderr":false,"AttachStdin":false,"AttachStdout":false,"Healthcheck":{"Test":["NONE"]},`+
		`"HostConfig":{"GroupAdd":["44"],"LogConfig":{"Type":"local"},"NanoCpus":5,"NetworkMode":"front","PidMode":"host","ReadonlyPaths":[],"Ulimits":[{"Name":"nofile"}]},`+
		`"Hostname":"h","Image":"img","StopSignal":"SIGINT","Tty":true}`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if b := containerBody(spec, "container:vpn"); b["Hostname"] != nil {
		t.Fatal("the daemon refuses a hostname here")
	}
	got := ""
	for _, ep := range endpoints(spec, "front") {
		got += ep.net + js(ep.cfg) + " "
	}
	if want := `front{"Aliases":["web"],"IPAMConfig":{"IPv4Address":"10.9.0.5"}} aux{} back{"Aliases":["db-client"]} `; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	x := newFlow(t, "a") // the fake daemon has no networks: all are made, the fixed address is dropped
	x.put("a/x", "saved")
	x.d.inspect["NetworkSettings"] = spec["NetworkSettings"]
	x.d.inspect["HostConfig"] = spec["HostConfig"]
	msg, err := x.restore(RestoreRequest{Version: x.backup(), Recreate: true})
	if err != nil || !strings.Contains(msg, "Đã tạo lại mạng còn thiếu") {
		t.Fatalf("%q %v", msg, err)
	}
	if got, want := strings.Join(x.d.nets, "|"), `create front|create aux|create back|connect aux {}|connect back {"Aliases":["db-client"]}`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := js(x.d.created["NetworkingConfig"]); strings.Contains(got, "IPAMConfig") || !strings.Contains(got, `"web"`) {
		t.Fatal(got)
	}
}

func TestKeepVolumes(t *testing.T) {
	vol := func(name, dest string, rw bool) any {
		return map[string]any{"Type": "volume", "Name": name, "Source": "/v/" + name + "/_data", "Destination": dest, "RW": rw}
	}
	spec := map[string]any{"Mounts": []any{vol("anon1", "/data", true), vol("anon2", "/ro", false), vol("named", "/n", true),
		vol("anon3", "/m", true), vol("named2", "/m2", true), map[string]any{"Type": "bind", "Source": "/h", "Destination": "/h"}}}
	named2 := map[string]any{"Type": "volume", "Source": "named2", "Target": "/m2"}
	hc := map[string]any{"Binds": []any{"named:/n/:rw", "/h:/h"}, "Mounts": []any{map[string]any{"Type": "volume", "Target": "/m"}, named2}}
	keepVolumes(hc, spec)
	got, _ := json.Marshal(hc)
	want, _ := json.Marshal(map[string]any{"Binds": []any{"named:/n/:rw", "/h:/h", "anon1:/data", "anon2:/ro:ro", "anon3:/m"}, "Mounts": []any{named2}})
	if string(got) != string(want) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	hc = map[string]any{}
	if keepVolumes(hc, map[string]any{}); len(hc) != 0 {
		t.Fatal(hc)
	}
}

// ---- specs of older encrypted backups ----

func TestLegacySpecIsSealedForCloud(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	ver := x.legacy()
	d := x.verDir("app", ver)

	// password changed since: no .enc under another password, and the plaintext is not uploaded either
	p := x.planSync("ALL", "", "another password")
	if len(p.noSpec) != 1 || isRegular(filepath.Join(d, specEncName)) || !strings.Contains(strings.Join(p.filters, " "), "/app/"+ver+"/"+specName) {
		t.Fatalf("%+v", p)
	}
	p = x.planSync("ALL", "", "pw-of-the-backup")
	if len(p.noSpec) != 0 || len(p.synced) != 1 || !isRegular(filepath.Join(d, specEncName)) {
		t.Fatalf("%+v", p)
	}
	if f := strings.Join(p.filters, " "); f != "--exclude /app/"+ver+"/"+specName {
		t.Fatalf("filters %s", f)
	}

	// what the Cloud has: no plaintext spec. The signed hash is the one of the plaintext.
	os.Remove(filepath.Join(d, specName))
	x.put("a/x", "live")
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")

	// uploaded by 2.0.5 - 2.0.8: no spec at all, the copy in the archive has the signed hash
	enc, _ := os.ReadFile(filepath.Join(d, specEncName))
	os.Remove(filepath.Join(d, specEncName))
	x.put("a/x", "live")
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")

	// a spec that is there but changed is refused, not replaced by the copy in the archive
	enc[len(enc)-1] ^= 1
	os.WriteFile(filepath.Join(d, specEncName), enc, 0o600)
	x.put("a/x", "live")
	if _, err := x.restore(RestoreRequest{Version: ver}); err == nil { // one GCM chunk: reads like a wrong password
		t.Fatal("changed .enc accepted")
	}
	x.want("a/x", "live")
	os.Remove(filepath.Join(d, specEncName))
	os.WriteFile(filepath.Join(d, specName), []byte(`{"Config":{"Image":"evil"}}`), 0o600)
	if _, err := x.restore(RestoreRequest{Version: ver}); err == nil || !strings.Contains(err.Error(), "Chữ ký") {
		t.Fatalf("changed plaintext: %v", err)
	}
	if err := sealLegacySpec(d, map[string]any{"encrypted": true, "archive_file": "appdata.tar.gz.enc"}, "pw-of-the-backup"); err == nil {
		t.Fatal("a changed spec must not be sealed")
	}
}

// ---- unfinished versions ----

func TestOnlyCompleteVersionsAreSynced(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.set("encryption_enabled", true)
	ver := x.backup()
	d := x.verDir("app", ver)
	if got := names(d); got != "appdata.tar.gz.enc container_spec.json.enc manifest.json" {
		t.Fatalf("version folder: %s", got)
	}
	os.WriteFile(filepath.Join(d, "appdata.tar.gz"), []byte("plain"), 0o600) // beside a valid manifest
	cut := func(v string, mark bool) string {
		c := x.verDir("app", v)
		os.MkdirAll(c, 0o755)
		os.WriteFile(filepath.Join(c, specName), []byte("TOKEN=SECRET123"), 0o600)
		os.WriteFile(filepath.Join(c, "appdata.tar.gz"), []byte("plain"), 0o600)
		if mark {
			os.WriteFile(filepath.Join(c, incompleteMark), nil, 0o600)
		}
		return c
	}
	marked, old := cut("29990101_000000", true), cut("29990102_000000", false)
	p := x.planSync("app", "", "pw-of-the-backup")
	f := strings.Join(p.filters, " ")
	if len(p.synced) != 1 || len(p.skipped) != 2 || !strings.Contains(f, "/29990101_000000/**") ||
		!strings.Contains(f, "/29990102_000000/**") || !strings.Contains(f, "/"+ver+"/appdata.tar.gz") {
		t.Fatalf("%+v", p)
	}
	r := x.Tasks.Claim("s", "t", "", 1)
	x.set("rclone_remote", "r:")
	os.WriteFile(x.Cfg.RcloneConfig, []byte("[r]\ntype = alias\nremote = "+filepath.Join(x.root, "cloud")+"\n"), 0o600)
	if ok, _ := x.SyncToCloud(r, "app", "29990101_000000", false); ok {
		t.Fatal("an unfinished version was accepted")
	}
	if _, err := exec.LookPath("rclone"); err == nil { // the filters do what they should
		if ok, msg := x.SyncToCloud(r, "ALL", "", false); !ok || !strings.Contains(msg, "29990101_000000") {
			t.Fatal(msg)
		}
		if a, v := names(filepath.Join(x.root, "cloud/apps/app")), names(filepath.Join(x.root, "cloud/apps/app", ver)); a != ver ||
			v != "appdata.tar.gz.enc container_spec.json.enc manifest.json" {
			t.Fatalf("on the cloud: %s / %s", a, v)
		}
	}
	r.Finish()

	// retention: two cut-off folders must not push the only good version out
	x.set("rclone_remote", "")
	x.set("retention_count", 1)
	x.ApplyRetention(t.Context(), "app", nil)
	if _, err := os.Stat(d); err != nil {
		t.Fatal("good version removed")
	}
	x.cleanIncomplete("app")
	if _, err := os.Stat(marked); err == nil {
		t.Fatal("marked folder still there")
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("a folder without the mark must be left alone")
	}
}

func TestBackupRefusesWhatRestoreRefuses(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/1", "")
	x.put("a/2", "")
	defer func(n int) { extractMaxEntries = n }(extractMaxEntries)
	extractMaxEntries = 4 // spec, folder, 2 files
	if _, err := x.restore(RestoreRequest{Version: x.backup()}); err != nil {
		t.Fatal(err)
	}
	extractMaxEntries = 3
	r := x.Tasks.Claim("backup", "t", "", 1)
	defer r.Finish()
	if _, err := x.BackupApp(r, "app", true); err == nil || !strings.Contains(err.Error(), "không khôi phục được") {
		t.Fatalf("%v", err)
	}
}

func TestRcloneEscape(t *testing.T) {
	if got := rcloneEscape(`a[1]*?{b}\c`); got != `a\[1\]\*\?\{b\}\\c` {
		t.Fatal(got)
	}
}

func TestLeftoversOfOlderVersionsAreRemoved(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	ver := x.backup()
	old := time.Now().Add(-48 * time.Hour)
	mk := func(v string, at time.Time, files ...string) {
		d := x.verDir("app", v)
		os.MkdirAll(d, 0o755)
		for _, f := range files {
			p := filepath.Join(d, f)
			os.WriteFile(p, []byte("x"), 0o600)
			os.Chtimes(p, at, at)
		}
		os.Chtimes(d, at, at)
	}
	mk("20200101_000000", old, specName, "appdata.tar.gz")             // goes
	mk("20200102_000000", old, specName, "appdata.tar.gz", "note.txt") // someone's file
	mk("20200103_000000", time.Now(), specName)                        // maybe in use
	mk("20200104_000000", old, specName, "manifest.json")              // has a manifest
	mk("my-copy", old, "appdata.tar.gz")                               // not a version
	mk("29990101_000000", old, "appdata.tar.gz")                       // nothing complete is newer
	x.cleanIncomplete("app")
	if got, want := names(filepath.Join(x.appsDir(), "app")), "20200102_000000 20200103_000000 20200104_000000 "+ver+" 29990101_000000 my-copy"; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestVerifyWarnsAboutPlainCloudBackups(t *testing.T) {
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Skip("rclone not installed")
	}
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	conf := "[loc]\ntype = local\n[enc]\ntype = crypt\nremote = " + filepath.Join(x.root, "crypt") + "\npassword = " + "Zm9v" + "\n"
	os.WriteFile(filepath.Join(x.root, "rclone.conf"), []byte(conf), 0o600)
	if a, b := x.Rclone.Type("loc:x"), x.Rclone.Type("enc:"); a != "local" || b != "crypt" {
		t.Fatalf("types %q %q", a, b)
	}
	cloud := filepath.Join(x.root, "cloud")
	x.set("rclone_remote", "loc:"+cloud)
	x.backup()
	os.MkdirAll(cloud, 0o755)
	if out, err := exec.Command("cp", "-r", x.appsDir(), cloud+"/apps").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	x.Verify(x.Tasks.Claim("verify", "t", "", 1), "manual")
	m, err := readManifest(x.file("verify_report.json"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m)
	if m["status"] != "success" || !strings.Contains(string(b), `"warnings":["not encrypted on cloud"]`) || !strings.Contains(string(b), `"warnings":1`) {
		t.Fatalf("%s", b)
	}
}
