package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// ---- retention ----

func TestUnsignedNeverPushesSignedOut(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	x.version(v1)
	x.version(v2)
	planted := "20270101_000001"
	copyTree(x.verDir("app", v2), x.verDir("app", planted), ".", bounds{})
	x.resign(planted, func(m map[string]any) { m["version_id"] = planted })
	p := filepath.Join(x.verDir("app", planted), "manifest.json")
	m, _ := readManifest(p)
	delete(m, "sig")
	writeJSON(p, m)
	x.retain(2)
	if got := x.ssd(); got != v1+" "+v2+" "+planted {
		t.Fatal(got)
	}
	// but old unsigned versions still go when newer signed ones fill the count
	os.Rename(x.verDir("app", planted), x.verDir("app", "20250101_000001"))
	m["version_id"] = "20250101_000001"
	writeJSON(filepath.Join(x.verDir("app", "20250101_000001"), "manifest.json"), m)
	x.retain(2)
	if got := x.ssd(); got != v1+" "+v2 {
		t.Fatal(got)
	}
}

func TestMirrorKeepsWhatThePrimaryLost(t *testing.T) {
	x := newFlow(t, "a")
	primary, mirror := x.cloud()
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	for _, v := range []string{v1, v2, v3} {
		x.version(v)
	}
	x.push()
	os.RemoveAll(filepath.Join(x.appsDir(), "app"))
	for _, v := range []string{v1, v2} { // only the newest is left on the primary
		os.RemoveAll(filepath.Join(primary, "apps/app", v))
	}
	x.retain(3)
	if got := names(filepath.Join(mirror, "apps/app")); got != v1+" "+v2+" "+v3 {
		t.Fatalf("mirror: %s", got)
	}
	x.retain(2)
	if got := names(filepath.Join(mirror, "apps/app")); got != v2+" "+v3 {
		t.Fatalf("mirror, keep 2: %s", got)
	}
}

func TestRetentionDeletesNothingWithDamagedKeys(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	x.version(v1)
	x.version(v2)
	os.WriteFile(x.file(".manifest_keys"), []byte("rubbish"), 0o600)
	x.retain(1)
	if got := x.ssd(); got != v1+" "+v2 {
		t.Fatal(got)
	}
}

// ---- version ids ----

func TestVersionIDIsFreeOnTheCloudToo(t *testing.T) {
	x := newFlow(t, "a")
	primary, _ := x.cloud()
	x.put("a/x", "saved")
	x.set("backup_mode", "cloud") // the SSD keeps nothing that could tell
	x.set("retention_count", 50)
	now := time.Now()
	for i := range 8 {
		d := filepath.Join(primary, "apps/app", now.Add(time.Duration(i)*time.Second).Format(versionLayout))
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "theirs"), []byte("x"), 0o600)
	}
	ver := x.backup()
	if got := names(filepath.Join(primary, "apps/app", ver)); got != "appdata.tar.gz container_spec.json manifest.json" {
		t.Fatalf("uploaded over another version: %s", got)
	}
}

func TestVersionIDsInParallel(t *testing.T) {
	x := newFlow(t, "a")
	st, _ := x.Settings.Load()
	ids := make(chan string, 20)
	for range 20 {
		go func() {
			v, _, err := x.newVersion(t.Context(), "app", st)
			if err != nil {
				v = err.Error()
			}
			ids <- v
		}()
	}
	seen := map[string]bool{}
	for range 20 {
		v := <-ids
		if seen[v] || !versionName.MatchString(v) {
			t.Fatalf("%q twice or invalid", v)
		}
		seen[v] = true
	}
}

// ---- bounds ----

func TestMountIsItselfAMount(t *testing.T) {
	x := newFlow(t, "a", "a/media")
	disk := filepath.Join(x.root, "disk")
	x.put("a/x", "saved")
	bind(t, disk, filepath.Join(x.data, "a/media")) // the app's own mount, on another disk
	x.put("a/media/film", "saved")
	x.put("a/media/dir/f", "saved")
	ver := x.backup()
	x.put("a/x", "live")
	x.put("a/media/film", "live")
	x.put("a/media/new", "live")
	if m, _ := readManifest(filepath.Join(x.verDir("app", ver), "manifest.json")); m["skipped_mounts"] != nil {
		t.Fatalf("it is saved as its own mount: %v", m["skipped_mounts"])
	}
	if msg, err := x.restore(RestoreRequest{Version: ver}); err != nil || strings.Contains(msg, "Giữ nguyên") {
		t.Fatal(msg, err)
	}
	x.want("a/x", "saved")
	x.want("a/media/film", "saved")
	if got := names(disk); got != "dir film" {
		t.Fatalf("on the disk: %s", got)
	}
}

func TestBoundsAreUndone(t *testing.T) {
	x := newFlow(t, "a", "p/b")
	x.put("a/x", "saved")
	x.put("a/sub/y", "saved")
	x.put("p/b/x", "saved")
	other := filepath.Join(x.root, "other")
	bind(t, other, filepath.Join(x.data, "a/sub/media"))
	os.WriteFile(filepath.Join(other, "film"), []byte("theirs"), 0o644)
	os.Chmod(filepath.Join(x.data, "a/sub"), 0o750)
	ver := x.backup()
	x.put("a/x", "live")
	x.put("a/sub/y", "live")
	x.put("a/sub/new", "live")
	os.Chmod(filepath.Join(x.data, "a/sub"), 0o711)
	os.RemoveAll(filepath.Join(x.data, "p"))
	x.put("p", "a file where the folder should be")
	if _, err := x.restore(RestoreRequest{Version: ver}); err == nil {
		t.Fatal("must fail")
	}
	for _, f := range []string{"a/x", "a/sub/y", "a/sub/new"} {
		x.want(f, "live")
	}
	x.want("a/sub/media/film", "theirs")
	if fi, _ := os.Stat(filepath.Join(x.data, "a/sub")); fi.Mode().Perm() != 0o711 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if got := names(x.data) + "|" + names(filepath.Join(x.data, "a")); got != "a p|sub x" {
		t.Fatalf("left behind: %s", got)
	}
	os.Remove(filepath.Join(x.data, "p"))
	msg, err := x.restore(RestoreRequest{Version: ver})
	if err != nil || !strings.Contains(msg, "a/sub/media") {
		t.Fatal(msg, err)
	}
	if fi, _ := os.Stat(filepath.Join(x.data, "a/sub")); fi.Mode().Perm() != 0o750 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if got := names(filepath.Join(x.data, "a")) + "|" + names(filepath.Join(x.data, "a/sub")); got != "sub x|media y" {
		t.Fatalf("after the restore: %s", got)
	}
}

// A backup from before this version holds the files of the mount: they stay out of it.
func TestOldArchiveDoesNotWriteIntoAMount(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.put("a/media/film", "packed by 2.1.1")
	ver := x.backup()
	other := filepath.Join(x.root, "other")
	bind(t, other, filepath.Join(x.data, "a/media"))
	os.WriteFile(filepath.Join(other, "film"), []byte("theirs"), 0o644)
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	x.want("a/media/film", "theirs")
	if got := names(other); got != "film" {
		t.Fatal(got)
	}
}

func TestFileMountInside(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.put("a/etc/hosts file", "under")
	theirs := filepath.Join(x.root, "theirs")
	os.WriteFile(theirs, []byte("theirs"), 0o644)
	dst := filepath.Join(x.data, "a/etc/hosts file") // a space is escaped in mountinfo
	if err := syscall.Mount(theirs, dst, "", syscall.MS_BIND, ""); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { syscall.Unmount(dst, syscall.MNT_DETACH) })
	ver := x.backup()
	if got := listArchive(t, filepath.Join(x.verDir("app", ver), "appdata.tar.gz")); strings.Contains(got, "hosts") {
		t.Fatal(got)
	}
	x.put("a/x", "live")
	if _, err := x.restore(RestoreRequest{Version: ver}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")
	x.want("a/etc/hosts file", "theirs")
}

func TestWhoOwnsANestedFolder(t *testing.T) {
	x := newFlow(t, "a", "a/own")
	ct := func(sub string, rw bool) map[string]any {
		return map[string]any{"Mounts": []any{map[string]any{"Source": filepath.Join(x.data, sub), "RW": rw}}}
	}
	x.put("a/db/f", "x")
	x.d.others = map[string]map[string]any{
		"db": ct("a/db", true), "viewer": ct("a/logs", false), "same": ct("a", true), "sharer": ct("a/own", true), "near": ct("ab", true),
		"backup-manager": ct("a/bm", true),
	}
	got, err := x.foreignMounts(t.Context(), "app", []string{filepath.Join(x.data, "a"), filepath.Join(x.data, "a/own")})
	if err != nil || fmt.Sprint(got) != "["+filepath.Join(x.data, "a/db")+"]" {
		t.Fatal(got, err)
	}
	// a container that looks into this app's AppData without owning it is not backed up there itself
	x.d.others = map[string]map[string]any{"viewer": {"Mounts": []any{map[string]any{"Source": AppDataDir + "/app/config"}}},
		"app-db": {"Labels": map[string]any{"com.docker.compose.project": "app"}, "Mounts": []any{map[string]any{"Source": AppDataDir + "/app/db"}}}}
	got, err = x.foreignMounts(t.Context(), "app", []string{AppDataDir + "/app"})
	if err != nil || fmt.Sprint(got) != "["+AppDataDir+"/app/db]" {
		t.Fatal(got, err)
	}
}

func TestRemoveTreeRefusesMounts(t *testing.T) {
	root := t.TempDir()
	bind(t, filepath.Join(root, "disk"), filepath.Join(root, "old/sub/m"))
	os.WriteFile(filepath.Join(root, "disk/f"), []byte("x"), 0o600)
	for _, p := range []string{"old", "old/sub/m"} {
		if removeTree(filepath.Join(root, p)) == nil {
			t.Errorf("%s was deleted", p)
		}
	}
	if !exists(filepath.Join(root, "disk/f")) {
		t.Fatal("content is gone")
	}
}

// ---- Cloud ----

func (x *flow) onlyCloud(vers ...string) string {
	x.Helper()
	primary, _ := x.cloud()
	x.set("rclone_remote_2", "")
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	for _, v := range vers {
		x.version(v)
	}
	x.push()
	os.RemoveAll(filepath.Join(x.appsDir(), "app"))
	return filepath.Join(primary, "apps/app")
}

func (x *flow) clean() {
	x.Helper()
	if got := names(x.stagingDir()); got != "" {
		x.Errorf("staging left: %s", got)
	}
}

func TestPullRefuses(t *testing.T) {
	x := newFlow(t, "a")
	c := x.onlyCloud(v1)
	ar, mf, sp := filepath.Join(c, v1, "appdata.tar.gz"), filepath.Join(c, v1, "manifest.json"), filepath.Join(c, v1, specName)
	keep := map[string][]byte{}
	for _, p := range []string{ar, mf, sp} {
		keep[p], _ = os.ReadFile(p)
	}
	flip := append([]byte(nil), keep[ar]...)
	flip[len(flip)/2] ^= 1
	for name, change := range map[string]func(){
		"changed archive, same size": func() { os.WriteFile(ar, flip, 0o600) },
		"changed manifest":           func() { os.WriteFile(mf, []byte(strings.Replace(string(keep[mf]), "/a", "/b", 1)), 0o600) },
		"changed spec":               func() { os.WriteFile(sp, []byte("{}"), 0o600) },
		"no archive":                 func() { os.Remove(ar) },
		"empty archive":              func() { os.WriteFile(ar, nil, 0o600) },
		"huge manifest":              func() { os.WriteFile(mf, []byte(strings.Repeat(" ", manifestMax)+string(keep[mf])), 0o600) },
		"archive name with a path": func() {
			os.WriteFile(mf, []byte(strings.Replace(string(keep[mf]), "appdata.tar.gz", "../../x.tar.gz", 1)), 0o600)
		},
		"too big": func() {
			x.set("max_app_size_gb", 0.1)
			f, _ := os.OpenFile(ar, os.O_WRONLY, 0)
			f.Truncate(1 << 30)
			f.Close()
		},
		"no room": func() { x.set("min_free_ssd_gb", 100000.0) },
	} {
		for p, b := range keep {
			os.WriteFile(p, b, 0o600)
		}
		x.set("max_app_size_gb", 10.0)
		x.set("min_free_ssd_gb", 0.0)
		change()
		if s := x.pull("app"); s.Status != "error" || x.ssd() != "" {
			t.Errorf("%s: %+v, ssd %q", name, s, x.ssd())
		}
		x.put("a/x", "live")
		if _, err := x.restore(RestoreRequest{Version: v1, Source: "cloud"}); err == nil {
			t.Errorf("%s: restored", name)
		}
		x.want("a/x", "live")
		x.clean()
	}
}

func TestPullRepairsABrokenLocalVersion(t *testing.T) {
	x := newFlow(t, "a")
	x.onlyCloud(v1)
	if s := x.pull("ALL"); s.Status != "completed" || x.ssd() != v1 {
		t.Fatalf("%+v %s", s, x.ssd())
	}
	os.WriteFile(filepath.Join(x.verDir("app", v1), "appdata.tar.gz"), []byte("cut"), 0o600)
	if s := x.pull("app"); s.Status != "completed" {
		t.Fatalf("%+v", s)
	}
	r := x.Tasks.Claim("verify", "", "", 0)
	defer r.Finish()
	if ok, _ := x.intact(r, "app", v1); !ok {
		t.Fatal("not repaired")
	}
	x.clean()
}

func TestUnsignedFromTheCloud(t *testing.T) {
	x := newFlow(t, "a")
	c := x.onlyCloud(v1)
	p := filepath.Join(c, v1, "manifest.json")
	m, _ := readManifest(p)
	delete(m, "sig")
	writeJSON(p, m)
	x.put("a/x", "live")
	if _, err := x.restore(RestoreRequest{Version: v1, Source: "cloud"}); err != errUnverified {
		t.Fatal(err)
	}
	if x.ssd() != "" {
		t.Fatal(x.ssd())
	}
	if _, err := x.restore(RestoreRequest{Version: v1, Source: "cloud", AllowUnverified: true}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")
	// it does not replace a broken version that is there
	os.WriteFile(filepath.Join(x.verDir("app", v1), "appdata.tar.gz"), []byte("cut"), 0o600)
	if s := x.pull("app"); s.Status != "error" {
		t.Fatalf("%+v", s)
	}
	if b, _ := os.ReadFile(filepath.Join(x.verDir("app", v1), "appdata.tar.gz")); string(b) != "cut" {
		t.Fatal("replaced")
	}
	x.clean()
}

func TestRestoreFromCloudLeavesTheGoodLocalVersion(t *testing.T) {
	x := newFlow(t, "a")
	primary, _ := x.cloud()
	x.put("a/x", "saved")
	x.version(v1)
	x.push()
	before := inodeOf(t, x.verDir("app", v1))
	x.put("a/x", "live")
	os.RemoveAll(filepath.Join(primary, "apps/app", v1)) // only the mirror has it
	if _, err := x.restore(RestoreRequest{Version: v1, Source: "cloud"}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")
	if inodeOf(t, x.verDir("app", v1)) != before {
		t.Fatal("the local version was replaced")
	}
	x.clean()
}

func TestStagingOfACrashIsRemoved(t *testing.T) {
	x := newFlow(t, "a")
	os.MkdirAll(filepath.Join(x.stagingDir(), "s-1"), 0o700)
	if _, err := New(x.Cfg, x.Settings, x.Hist, x.Docker); err != nil || exists(x.stagingDir()) {
		t.Fatal("still there", err)
	}
}
