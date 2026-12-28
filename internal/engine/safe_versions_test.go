package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/boystyle2010/backup-manager/internal/safety"
)

// Proofs of the four ways a version or live data could be lost. They only use entry points that the
// older code had too, so each of them can be run against it.

// cloud sets up rclone with a primary and a mirror remote (folders), and "off:" that never answers.
func (x *flow) cloud() (primary, mirror string) {
	x.Helper()
	if _, err := exec.LookPath("rclone"); err != nil {
		x.Skip("rclone not installed")
	}
	conf := "[loc]\ntype = local\n[off]\ntype = webdav\nurl = http://127.0.0.1:1/\nvendor = other\n"
	if err := os.WriteFile(filepath.Join(x.root, "rclone.conf"), []byte(conf), 0o600); err != nil {
		x.Fatal(err)
	}
	primary, mirror = filepath.Join(x.root, "c1"), filepath.Join(x.root, "c2")
	x.set("rclone_remote", "loc:"+primary)
	x.set("rclone_remote_2", "loc:"+mirror)
	return
}

// version makes a signed, restorable version with the given id on the SSD.
func (x *flow) version(ver string) {
	x.Helper()
	made := x.backup()
	if err := os.Rename(x.verDir("app", made), x.verDir("app", ver)); err != nil {
		x.Fatal(err)
	}
	x.resign(ver, func(m map[string]any) { m["version_id"] = ver })
}

func (x *flow) push() {
	x.Helper()
	r := x.Tasks.Claim("cloud_sync", "t", "", 1)
	defer r.Finish()
	if ok, msg := x.SyncToCloud(r, "app", "", false); !ok {
		x.Fatal(msg)
	}
}

func (x *flow) pull(app string) TaskState {
	r := x.Tasks.Claim("cloud_pull", "t", "", 1)
	x.CloudPullJob(r, app)
	return r.State()
}

func (x *flow) ssd() string { return names(filepath.Join(x.appsDir(), "app")) }

func (x *flow) retain(n int) {
	x.Helper()
	x.set("retention_count", n)
	st, err := x.Settings.Load()
	if err != nil {
		x.Fatal(err)
	}
	x.ApplyRetention(x.Context(), "app", st)
}

func bind(t *testing.T, src, dst string) {
	t.Helper()
	os.MkdirAll(src, 0o755)
	os.MkdirAll(dst, 0o755)
	if err := syscall.Mount(src, dst, "", syscall.MS_BIND, ""); err != nil {
		if os.Getenv("CI_NEED_MOUNT") != "" {
			t.Fatal(err)
		}
		t.Skip("cannot mount here: ", err)
	}
	t.Cleanup(func() { syscall.Unmount(dst, syscall.MNT_DETACH) })
}

const v1, v2, v3 = "20260101_030000", "20260102_030000", "20260103_030000"

// ---- 1. retention ----

func TestPoCRetentionCountsOnlyRealVersions(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	x.version(v1)
	x.version(v2)
	good, _ := os.ReadFile(filepath.Join(x.verDir("app", v2), "manifest.json"))
	junk := func(ver, manifest string, files ...string) {
		os.MkdirAll(x.verDir("app", ver), 0o700)
		os.WriteFile(filepath.Join(x.verDir("app", ver), "manifest.json"), []byte(manifest), 0o600)
		for _, f := range files {
			os.WriteFile(filepath.Join(x.verDir("app", ver), f), []byte("x"), 0o600)
		}
	}
	junk("20270101_000001", "{ cut off")
	junk("20270101_000002", "{}", "appdata.tar.gz")
	junk("20270101_000003", string(good), "appdata.tar.gz")                                                                  // of another version
	junk("20270101_000004", strings.ReplaceAll(string(good), v2, "20270101_000004"), "appdata.tar.gz")                       // signature does not fit
	junk("20270101_000005", `{"app_name":"app","version_id":"20270101_000005","archive_file":"appdata.tar.gz"}`)             // no archive
	junk("zzz", `{"app_name":"app","version_id":"zzz","archive_file":"appdata.tar.gz"}`, "appdata.tar.gz")                   // not a version name
	x.saveCloudCache(map[string]map[string]any{"app/20270101_000009": {"app_name": "app", "version_id": "20270101_000009"}}) // ghost
	x.retain(2)
	for _, v := range []string{v1, v2} {
		if _, err := x.completeVersion("app", v); err != nil {
			t.Errorf("%s was pushed out: %v (left: %s)", v, err, x.ssd())
		}
	}
	x.retain(1)
	if s := x.ssd(); strings.Contains(s, v1) || !strings.Contains(s, v2) {
		t.Errorf("keep 1: %s", s)
	}
}

func TestPoCRetentionWhenPrimaryCannotBeListed(t *testing.T) {
	x := newFlow(t, "a")
	primary, mirror := x.cloud()
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	for _, v := range []string{v1, v2, v3} {
		x.version(v)
	}
	x.push()
	x.RefreshCloudCache(x.Context())
	// cloud only: the copies on the SSD are gone. Junk hides behind a listing that fails.
	os.RemoveAll(filepath.Join(x.appsDir(), "app"))
	// what the remote answers to: reading is refused, deleting would work
	dir := filepath.Join(x.root, "bin")
	os.MkdirAll(dir, 0o755)
	real, _ := exec.LookPath("rclone")
	os.WriteFile(filepath.Join(dir, "rclone"), []byte("#!/bin/sh\ncase \"$1 $2\" in lsf*c1*|lsjson*c1*) echo timeout >&2; exit 1;; esac\n"+
		"case \"$*\" in lsjson*c1*) echo timeout >&2; exit 1;; esac\nexec "+real+" \"$@\"\n"), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	x.retain(1)
	want := v1 + " " + v2 + " " + v3
	if got := names(filepath.Join(primary, "apps/app")); got != want {
		t.Errorf("primary purged without a listing: %q", got)
	}
	if got := names(filepath.Join(mirror, "apps/app")); got != want {
		t.Errorf("mirror purged although nobody knows what the primary holds: %q", got)
	}
}

func TestPoCRetentionCloudJunk(t *testing.T) {
	x := newFlow(t, "a")
	primary, mirror := x.cloud()
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	x.version(v1)
	x.version(v2)
	x.push()
	for _, c := range []string{primary, mirror} {
		for _, j := range []string{"20270101_000001", "20270101_000002"} {
			os.MkdirAll(filepath.Join(c, "apps/app", j), 0o755)
			os.WriteFile(filepath.Join(c, "apps/app", j, "manifest.json"), []byte("{}"), 0o600)
		}
	}
	x.retain(2)
	for name, l := range map[string]string{"ssd": x.ssd(), "primary": names(filepath.Join(primary, "apps/app")), "mirror": names(filepath.Join(mirror, "apps/app"))} {
		if !strings.Contains(l, v1) || !strings.Contains(l, v2) {
			t.Errorf("%s: a real version was pushed out: %s", name, l)
		}
	}
	x.retain(1)
	for name, l := range map[string]string{"ssd": x.ssd(), "primary": names(filepath.Join(primary, "apps/app")), "mirror": names(filepath.Join(mirror, "apps/app"))} {
		if strings.Contains(l, v1) || !strings.Contains(l, v2) {
			t.Errorf("%s: keep 1: %s", name, l)
		}
	}
}

// ---- 2. version ids ----

func TestPoCSameSecond(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.set("retention_count", 50)
	// a complete version already has every id of the next seconds
	first := x.backup()
	now := time.Now()
	taken := map[string]string{}
	for i := range 4 {
		v := now.Add(time.Duration(i) * time.Second).Format("20060102_150405")
		if v != first {
			if err := copyTree(x.verDir("app", first), x.verDir("app", v), ".", bounds{}); err != nil {
				t.Fatal(err)
			}
			x.resign(v, func(m map[string]any) { m["version_id"] = v })
		}
		b, _ := os.ReadFile(filepath.Join(x.verDir("app", v), "manifest.json"))
		taken[v] = string(b)
	}
	made := x.backup()
	if taken[made] != "" {
		t.Errorf("%s was used twice", made)
	}
	// and a backup that fails must not take the complete version with it
	if err := x.SaveAppsConfig(map[string]safety.AppSettings{"app": {PreCmd: "false", Excludes: []string{}}}); err != nil {
		t.Fatal(err)
	}
	r := x.Tasks.Claim("backup", "t", "", 1)
	if _, err := x.BackupApp(r, "app", true); err == nil {
		t.Error("the hook must fail")
	}
	r.Finish()
	for v, m := range taken {
		if b, _ := os.ReadFile(filepath.Join(x.verDir("app", v), "manifest.json")); string(b) != m {
			t.Errorf("%s was written to or deleted", v)
		}
	}
}

// ---- 3. mounts inside a mount ----

func TestPoCNestedMount(t *testing.T) {
	x := newFlow(t, "a")
	other := filepath.Join(x.root, "other-disk")
	x.put("a/x", "saved")
	x.put("a/sub/y", "saved")
	x.put("a/sub/media/placeholder", "under the mount")
	bind(t, other, filepath.Join(x.data, "a/sub/media"))
	os.WriteFile(filepath.Join(other, "film"), []byte("of another app"), 0o644)
	ver := x.backup()
	got := listArchive(t, filepath.Join(x.verDir("app", ver), "appdata.tar.gz"))
	if strings.Contains(got, "film") {
		t.Errorf("the other mount was packed: %s", got)
	}
	x.put("a/x", "live")
	x.put("a/sub/y", "live")
	x.put("a/sub/new", "live")
	msg, err := x.restore(RestoreRequest{Version: ver})
	if err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, "film")); string(b) != "of another app" {
		t.Fatalf("the content of the other mount was deleted (%s)", msg)
	}
	x.want("a/sub/media/film", "of another app") // and is still mounted there
	x.want("a/x", "saved")
	x.want("a/sub/y", "saved")
	if _, err := os.Stat(filepath.Join(x.data, "a/sub/new")); err == nil {
		t.Error("a file that is not in the backup is still there")
	}
}

func TestPoCOtherAppsMount(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.put("a/db/rows", "of the db app")
	x.d.others = map[string]map[string]any{"db": {"Mounts": []any{map[string]any{"Type": "bind", "Source": filepath.Join(x.data, "a/db"), "Destination": "/d", "RW": true}}}}
	ver := x.backup()
	if got := listArchive(t, filepath.Join(x.verDir("app", ver), "appdata.tar.gz")); strings.Contains(got, "rows") {
		t.Errorf("packed the data of another app: %s", got)
	}
	x.put("a/x", "live")
	x.put("a/db/rows", "newer rows")
	before := inodeOf(t, filepath.Join(x.data, "a/db"))
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")
	x.want("a/db/rows", "newer rows")
	if inodeOf(t, filepath.Join(x.data, "a/db")) != before {
		t.Error("the running app lost its folder")
	}
}

// ---- 4. pulling from the Cloud ----

func TestPoCPullDoesNotTouchGoodVersions(t *testing.T) {
	x := newFlow(t, "a")
	primary, _ := x.cloud()
	x.put("a/x", "saved")
	x.version(v1)
	x.push()
	x.set("rclone_remote_2", "")
	d := filepath.Join(primary, "apps/app", v1)
	before, _ := os.ReadFile(filepath.Join(x.verDir("app", v1), "appdata.tar.gz"))
	os.WriteFile(filepath.Join(d, "appdata.tar.gz"), []byte("replaced on the Cloud"), 0o600)
	os.WriteFile(filepath.Join(d, "extra"), []byte("planted"), 0o600)
	// a version that somebody planted, and one with a broken archive
	copyTree(d, filepath.Join(primary, "apps/app", v2), ".", bounds{})
	x.pull("app")
	if b, _ := os.ReadFile(filepath.Join(x.verDir("app", v1), "appdata.tar.gz")); string(b) != string(before) {
		t.Error("the good archive on the SSD was overwritten")
	}
	if got := names(x.verDir("app", v1)); strings.Contains(got, "extra") {
		t.Errorf("merged into the local version: %s", got)
	}
	if got := x.ssd(); got != v1 {
		t.Errorf("unchecked versions arrived: %s", got)
	}
}

func TestPoCPullUsesTheMirror(t *testing.T) {
	x := newFlow(t, "a")
	primary, _ := x.cloud()
	x.put("a/x", "saved")
	x.version(v1)
	x.version(v2)
	x.push()
	os.RemoveAll(filepath.Join(x.appsDir(), "app"))
	os.WriteFile(filepath.Join(primary, "apps/app", v1, "appdata.tar.gz"), []byte("rotten"), 0o600)
	if s := x.pull("app"); s.Status != "completed" {
		t.Errorf("%+v", s)
	}
	for _, v := range []string{v1, v2} {
		x.put("a/x", "live")
		if _, err := x.restore(RestoreRequest{Version: v}); err != nil {
			t.Errorf("%s: %v", v, err)
			continue
		}
		x.want("a/x", "saved")
	}
	os.RemoveAll(filepath.Join(x.appsDir(), "app"))
	x.set("rclone_remote", "off:x")
	if s := x.pull("app"); s.Status != "completed" || x.ssd() != v1+" "+v2 {
		t.Errorf("primary offline: %+v, ssd: %s", s, x.ssd())
	}
}

func listArchive(t *testing.T, p string) string {
	t.Helper()
	dir := t.TempDir()
	r, done, err := openArchive(p, false, "", noCheck)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if err := extract(r, dir, noCheck); err != nil {
		t.Fatal(err)
	}
	var out []string
	filepath.Walk(dir, func(p string, _ os.FileInfo, _ error) error {
		out = append(out, strings.TrimPrefix(p, dir))
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}
