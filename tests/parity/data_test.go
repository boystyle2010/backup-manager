package parity

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ---- helpers for the data / task routes ----

// startData runs a server with auth off, the fake Docker and RESTORE_ROOTS = data.
func startData(t *testing.T, d *fakeDocker, data string, env ...string) *server {
	return startDataOn(t, t.TempDir(), d, data, env...)
}

func startDataOn(t *testing.T, root string, d *fakeDocker, data string, env ...string) *server {
	s := startOn(t, root, append([]string{"AUTH_DISABLED=1", d.host(), "RESTORE_ROOTS=" + data}, env...)...)
	expect(t, s.do("POST", "/api/settings", map[string]any{"min_free_ssd_gb": 0, "backup_mode": "local"}), 200, "settings")
	return s
}

// waitTask waits until the running task ends and returns its final state.
func (s *server) waitTask() map[string]any {
	s.t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		st := s.get("/api/task-status").json(s.t)
		if st["active"] == false {
			return st
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.t.Fatalf("task did not finish:\n%s", s.log)
	return nil
}

// run starts a task and waits for it; returns the final task state.
func (s *server) run(method, path string, body any) map[string]any {
	s.t.Helper()
	expect(s.t, s.do(method, path, body), 200, path)
	return s.waitTask()
}

func (s *server) versions(app string) []string {
	s.t.Helper()
	var out []string
	for _, b := range s.get("/api/overview").json(s.t)["backups"].([]any) {
		m := b.(map[string]any)
		if m["app_name"] == app {
			out = append(out, m["version_id"].(string))
		}
	}
	return out
}

func readJSONFile(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeFile(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, mode)
}

func fileIs(t *testing.T, p, content string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || string(b) != content {
		t.Fatalf("%s = %q (%v), want %q", p, b, err, content)
	}
}

func gone(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); err == nil {
		t.Fatalf("%s should not exist", p)
	}
}

var isRoot = os.Geteuid() == 0

// appData builds an app folder with the cases a restore must get right.
func appData(t *testing.T, data string) (dir, single string) {
	dir, single = filepath.Join(data, "app1"), filepath.Join(data, "single.conf")
	writeFile(t, filepath.Join(dir, "config", "settings.yml"), "port: 80\n", 0o640)
	writeFile(t, filepath.Join(dir, "db", "data"), "rows", 0o600)
	os.Chmod(filepath.Join(dir, "db"), 0o700)
	if isRoot {
		os.Chown(filepath.Join(dir, "db"), 999, 998)
		os.Chown(filepath.Join(dir, "db", "data"), 999, 998)
	}
	os.Symlink("/usr/share/zoneinfo/UTC", filepath.Join(dir, "tz"))
	writeFile(t, filepath.Join(dir, "cache", "big"), "cached", 0o644)
	writeFile(t, filepath.Join(dir, "app.log.1"), "old log", 0o644)
	writeFile(t, single, "single=1\n", 0o644)
	return
}

func checkRestored(t *testing.T, dir, single string) {
	t.Helper()
	fileIs(t, filepath.Join(dir, "config", "settings.yml"), "port: 80\n")
	fileIs(t, filepath.Join(dir, "db", "data"), "rows")
	fileIs(t, filepath.Join(dir, "dump.sql"), "dump\n")
	fileIs(t, single, "single=1\n")
	gone(t, filepath.Join(dir, "junk"))
	gone(t, filepath.Join(dir, "cache"))     // excluded
	gone(t, filepath.Join(dir, "app.log.1")) // ignored
	if l, err := os.Readlink(filepath.Join(dir, "tz")); err != nil || l != "/usr/share/zoneinfo/UTC" {
		t.Fatalf("symlink: %q %v", l, err)
	}
	for p, mode := range map[string]os.FileMode{"db": 0o700, "db/data": 0o600, "config/settings.yml": 0o640} {
		fi, err := os.Stat(filepath.Join(dir, p))
		if err != nil || fi.Mode().Perm() != mode {
			t.Fatalf("%s mode %v (%v), want %v", p, fi.Mode().Perm(), err, mode)
		}
		if isRoot && strings.HasPrefix(p, "db") {
			if st := fi.Sys().(*syscall.Stat_t); st.Uid != 999 || st.Gid != 998 {
				t.Fatalf("%s owner %d:%d, want 999:998", p, st.Uid, st.Gid)
			}
		}
	}
}

func mutate(t *testing.T, dir, single string) {
	os.RemoveAll(filepath.Join(dir, "db"))
	writeFile(t, filepath.Join(dir, "junk"), "junk", 0o644)
	writeFile(t, filepath.Join(dir, "config", "settings.yml"), "changed", 0o644)
	writeFile(t, single, "changed", 0o644)
}

// historyIs waits (the Python server writes history just after the task state) until the newest entry
// of kind has the status, and returns it.
func historyIs(t *testing.T, s *server, kind, status string) map[string]any {
	t.Helper()
	var last map[string]any
	for i := 0; i < 50; i++ {
		items := s.get("/api/history?kind=" + kind).json(t)["items"].([]any)
		if len(items) > 0 {
			if last = items[0].(map[string]any); last["status"] == status {
				return last
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("newest %s history: %v, want status %s", kind, last, status)
	return nil
}

// ---- tests ----

func TestBackupRestoreRoundTrip(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "example/app1:1.2", [2]string{dir, "/config"}, [2]string{single, "/etc/app.conf"},
		[2]string{"/var/run/docker.sock", "/var/run/docker.sock"})
	d.add("backup-manager", "self:latest")
	s := startData(t, d, data)

	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"excludes": []string{"cache"},
		"pre_cmd": "echo dump > " + filepath.Join(dir, "dump.sql"), "stop_during_backup": true}), 200, "app settings")
	st := s.run("POST", "/api/backup/app1", nil)
	if st["status"] != "completed" {
		t.Fatalf("backup: %v\n%s", st, s.log)
	}
	ev := strings.Join(d.events(), ",")
	if !strings.Contains(ev, "stop app1,start app1") || d.byName("app1").Status != "running" {
		t.Fatalf("stop / start around the backup: %s", ev)
	}
	ov := s.get("/api/overview").json(t)
	var names []string
	for _, c := range ov["containers"].([]any) {
		names = append(names, c.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "app1" {
		t.Fatalf("containers %v", names)
	}
	c := ov["containers"].([]any)[0].(map[string]any)
	if len(c["data_mounts"].([]any)) != 2 || c["backup_count"] != 1.0 || c["image"] != "example/app1:1.2" {
		t.Fatalf("container %v", c)
	}
	b := ov["backups"].([]any)[0].(map[string]any)
	if b["signed"] != true || b["sig"] != nil || b["on_ssd"] != true || b["archive_file"] != "appdata.tar.gz" {
		t.Fatalf("backup %v", b)
	}
	ver := b["version_id"].(string)
	mf := readJSONFile(t, filepath.Join(s.root, "apps", "app1", ver, "manifest.json"))
	if len(mf["mounts_map"].([]any)) != 2 || mf["encrypted"] != false {
		t.Fatalf("manifest %v", mf)
	}
	if fi, _ := os.Stat(filepath.Join(s.root, "apps", "app1", ver, "container_spec.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("container_spec.json mode %v", fi.Mode())
	}
	historyIs(t, s, "backup", "success")
	if rep := ov["last_report"].(map[string]any); len(rep["succeeded"].([]any)) != 1 {
		t.Fatalf("report %v", rep)
	}

	mutate(t, dir, single)
	st = s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver})
	if st["status"] != "completed" {
		t.Fatalf("restore: %v\n%s", st, s.log)
	}
	checkRestored(t, dir, single)
	if d.byName("app1").Status != "running" {
		t.Fatal("app not running after restore")
	}
	historyIs(t, s, "restore", "success")

	// recreate the container from container_spec.json
	mutate(t, dir, single)
	st = s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver, "recreate_container": true})
	if st["status"] != "completed" {
		t.Fatalf("restore + recreate: %v\n%s", st, s.log)
	}
	checkRestored(t, dir, single)
	ev = strings.Join(d.events(), ",")
	if !strings.Contains(ev, "network appnet,create app1,start app1,remove app1-cbm-old-") {
		t.Fatalf("recreate events: %s", ev)
	}
	created := d.byName("app1").Created
	hc := created["HostConfig"].(map[string]any)
	if created["Image"] != "example/app1:1.2" || hc["NetworkMode"] != "appnet" || len(hc["Binds"].([]any)) != 3 ||
		created["ExposedPorts"] == nil || hc["RestartPolicy"] == nil {
		t.Fatalf("created %v", created)
	}
}

func TestBackupErrorsAndBatch(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	d.add("bad", "img", [2]string{filepath.Join(data, "bad"), "/data"})
	os.MkdirAll(filepath.Join(data, "bad"), 0o755)
	s := startData(t, d, data)

	expect(t, s.do("POST", "/api/apps/bad/settings", map[string]any{"pre_cmd": "echo boom >&2; exit 3"}), 200, "app settings")
	st := s.run("POST", "/api/backup/bad", nil)
	if st["status"] != "error" || !strings.Contains(st["detail"].(string), "pre_cmd lỗi (exit 3)") || !strings.Contains(st["detail"].(string), "boom") {
		t.Fatalf("pre_cmd failure: %v", st)
	}
	entries, _ := os.ReadDir(filepath.Join(s.root, "apps", "bad"))
	if len(entries) != 0 {
		t.Fatalf("failed backup left %d folders", len(entries))
	}
	expect(t, s.do("POST", "/api/backup/missing", nil), 200, "start")
	if st = s.waitTask(); st["status"] != "error" || st["detail"] != "Không tìm thấy container missing" {
		t.Fatalf("missing container: %v", st)
	}
	expect(t, s.do("POST", "/api/backup/a%20b", nil), 400, "bad name") // never reaches the task
	expect(t, s.do("POST", "/api/backup-batch", map[string]any{"app_names": []string{}}), 400, "empty batch")
	expect(t, s.do("POST", "/api/backup-batch", map[string]any{"app_names": "x"}), 422, "bad batch body")

	st = s.run("POST", "/api/backup-batch", map[string]any{"app_names": []string{"app1", "bad"}})
	if st["status"] != "completed" || st["detail"] != "Đã lưu 1/2 app. Lỗi: bad" {
		t.Fatalf("batch: %v", st)
	}
	h := historyIs(t, s, "backup", "warning")
	if len(h["items"].([]any)) != 2 {
		t.Fatalf("history %v", h)
	}
	rep := s.get("/api/overview").json(t)["last_report"].(map[string]any)
	if rep["unread_by_admin"] != true || rep["has_warnings"] != true {
		t.Fatalf("report %v", rep)
	}
	expect(t, s.do("POST", "/api/report/ack", nil), 200, "ack")
	if s.get("/api/overview").json(t)["last_report"].(map[string]any)["unread_by_admin"] != false {
		t.Fatal("ack")
	}

	// oversize: max_app_size_gb is tiny -> skipped with the reason
	expect(t, s.do("POST", "/api/settings", map[string]any{"max_app_size_gb": 0.1}), 200, "settings")
	writeFile(t, filepath.Join(dir, "huge"), "", 0o644)
	os.Truncate(filepath.Join(dir, "huge"), 200<<20) // sparse
	st = s.run("POST", "/api/backup/app1", nil)
	if st["status"] != "error" || st["detail"] != "Đã lưu 0/1 app. Bỏ qua: app1" {
		t.Fatalf("oversize: %v", st)
	}
	rep = s.get("/api/overview").json(t)["last_report"].(map[string]any)
	skip := rep["skipped"].([]any)[0].(map[string]any)
	if skip["type"] != "oversize" || !strings.HasPrefix(skip["reason"].(string), "Phình quá mức cho phép (nặng hơn ") {
		t.Fatalf("oversize report: %v", rep)
	}
}

func TestEncryptedZstdVerify(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	s := startData(t, d, data)
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"excludes": []string{"cache"},
		"pre_cmd": "echo dump > " + filepath.Join(dir, "dump.sql")}), 200, "app settings")
	expect(t, s.do("POST", "/api/settings", map[string]any{"encryption_enabled": true}), 400, "encryption without password")
	r := s.do("POST", "/api/settings", map[string]any{"encryption_enabled": true, "encryption_password": "pa55 wörd", "compression": "zstd"})
	expect(t, r, 200, "settings")
	if pub := r.json(t)["settings"].(map[string]any); pub["encryption_password"] != nil || pub["encryption_password_set"] != true {
		t.Fatalf("public settings %v", pub)
	}
	if st := s.run("POST", "/api/backup/app1", nil); st["status"] != "completed" {
		t.Fatalf("backup: %v\n%s", st, s.log)
	}
	ver := s.versions("app1")[0]
	mf := readJSONFile(t, filepath.Join(s.root, "apps", "app1", ver, "manifest.json"))
	if mf["archive_file"] != "appdata.tar.zst.enc" || mf["encrypted"] != true || mf["encryption"] != "aes-256-gcm" || mf["compression"] != "zstd" {
		t.Fatalf("manifest %v", mf)
	}
	if st := s.run("POST", "/api/verify/run", nil); st["status"] != "completed" {
		t.Fatalf("verify: %v", st)
	}
	rep := s.get("/api/verify/report").json(t)
	item := rep["items"].([]any)[0].(map[string]any)
	if rep["problems"] != 0.0 || item["ok"] != true || fmt.Sprint(item["notes"]) != "[test read OK]" {
		t.Fatalf("verify report %v", rep)
	}

	// wrong password: restore refuses, verify reports it
	expect(t, s.do("POST", "/api/settings", map[string]any{"encryption_password": "other"}), 200, "settings")
	mutate(t, dir, single)
	st := s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver})
	if st["status"] != "error" || st["detail"] != "Giải mã thất bại: Sai mật khẩu!" {
		t.Fatalf("wrong password restore: %v", st)
	}
	if d.byName("app1").Status != "running" {
		t.Fatal("app must run again after a failed restore")
	}
	s.run("POST", "/api/verify/run", nil)
	item = s.get("/api/verify/report").json(t)["items"].([]any)[0].(map[string]any)
	if fmt.Sprint(item["issues"]) != "[decrypt failed (wrong password?)]" {
		t.Fatalf("verify wrong password: %v", item)
	}
	if left, _ := filepath.Glob(filepath.Join(s.root, "apps", "app1", ver, "*temp*")); len(left) != 0 {
		t.Fatalf("decrypted copy left on disk: %v", left)
	}

	expect(t, s.do("POST", "/api/settings", map[string]any{"encryption_password": "pa55 wörd"}), 200, "settings")
	if st := s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver}); st["status"] != "completed" {
		t.Fatalf("restore: %v\n%s", st, s.log)
	}
	checkRestored(t, dir, single)

	// a changed archive: sha256 no longer matches
	arc := filepath.Join(s.root, "apps", "app1", ver, "appdata.tar.zst.enc")
	f, _ := os.OpenFile(arc, os.O_WRONLY|os.O_APPEND, 0)
	f.Write([]byte("x"))
	f.Close()
	if st := s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver}); st["detail"] != "Lỗi toàn vẹn dữ liệu: Mã SHA-256 không khớp!" {
		t.Fatalf("changed archive: %v", st)
	}
	s.run("POST", "/api/verify/run", nil)
	if item = s.get("/api/verify/report").json(t)["items"].([]any)[0].(map[string]any); fmt.Sprint(item["issues"]) != "[sha256 mismatch]" {
		t.Fatalf("verify changed archive: %v", item)
	}
}

func TestRestoreRefusals(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "x"), "x", 0o644)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	d.add("app2", "img", [2]string{outside, "/data"})
	s := startData(t, d, data)
	s.run("POST", "/api/backup/app1", nil)
	s.run("POST", "/api/backup/app2", nil)
	ver := s.versions("app1")[0]
	mfPath := filepath.Join(s.root, "apps", "app1", ver, "manifest.json")
	orig, _ := os.ReadFile(mfPath)

	// outside RESTORE_ROOTS: refused with the list of paths
	st := s.run("POST", "/api/restore", map[string]any{"app_name": "app2", "version_id": s.versions("app2")[0]})
	if st["status"] != "error" || !strings.HasPrefix(st["detail"].(string), "Đường dẫn khôi phục không được phép: "+outside+" — chỉ ghi được vào RESTORE_ROOTS ("+data+")") {
		t.Fatalf("outside RESTORE_ROOTS: %v", st)
	}

	// manifest changed after signing
	mf := readJSONFile(t, mfPath)
	mf["mounts_map"].([]any)[0].(map[string]any)["source"] = filepath.Join(data, "elsewhere")
	b, _ := json.Marshal(mf)
	os.WriteFile(mfPath, b, 0o600)
	st = s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver})
	if st["detail"] != "Chữ ký gói sao lưu không hợp lệ: gói có thể đã bị sửa đổi. Đã từ chối khôi phục!" {
		t.Fatalf("changed manifest: %v", st)
	}

	// unsigned (older version): needs confirmation
	mf = map[string]any{}
	json.Unmarshal(orig, &mf)
	delete(mf, "sig")
	b, _ = json.Marshal(mf)
	os.WriteFile(mfPath, b, 0o600)
	st = s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver})
	if st["status"] != "needs_confirm" {
		t.Fatalf("unsigned: %v", st)
	}
	historyIs(t, s, "restore", "needs_confirm")
	mutate(t, dir, single)
	st = s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver, "allow_unverified": true})
	if st["status"] != "completed" {
		t.Fatalf("unsigned confirmed: %v\n%s", st, s.log)
	}
	expect(t, s.do("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver, "source": "usb"}), 400, "bad source")
	expect(t, s.do("POST", "/api/restore", map[string]any{"app_name": "app1"}), 422, "missing version")
	st = s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": "20990101_000000"})
	if st["detail"] != "Chưa cấu hình Rclone Remote để tải từ Cloud" && !strings.HasPrefix(fmt.Sprint(st["detail"]), "Không thể tải từ Cloud") {
		t.Fatalf("unknown version: %v", st)
	}
}

func TestRetentionAndDelete(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	s := startData(t, d, data)
	expect(t, s.do("POST", "/api/settings", map[string]any{"retention_count": 2}), 200, "settings")
	for i := 0; i < 3; i++ {
		if i > 0 {
			time.Sleep(1100 * time.Millisecond) // version ids are per second
		}
		s.run("POST", "/api/backup/app1", nil)
	}
	vers := s.versions("app1")
	if len(vers) != 2 {
		t.Fatalf("kept %v", vers)
	}
	// per-app override
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"retention_count": 1}), 200, "app settings")
	got := s.get("/api/apps/app1/settings").json(t)
	if got["retention_count"] != 1.0 || got["auto"] != true {
		t.Fatalf("app settings %v", got)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(s.versions("app1")) != 1 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if v := s.versions("app1"); len(v) != 1 || v[0] != vers[0] {
		t.Fatalf("per-app retention kept %v", v)
	}
	expect(t, s.do("DELETE", "/api/backup/app1/"+vers[0]+"?target=usb", nil), 400, "bad target")
	r := s.do("DELETE", "/api/backup/app1/"+vers[0], nil)
	expect(t, r, 200, "delete")
	if r.json(t)["status"] != "deleted" || len(s.versions("app1")) != 0 {
		t.Fatalf("delete: %s", r.body)
	}
	if _, err := os.Stat(filepath.Join(s.root, "apps", "app1")); err == nil {
		t.Fatal("empty app folder left")
	}
	// excluded from the auto backup
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"auto": false}), 200, "app settings")
	if ex := s.get("/api/overview").json(t)["settings"].(map[string]any)["excluded_auto_apps"]; fmt.Sprint(ex) != "[app1]" {
		t.Fatalf("excluded %v", ex)
	}
}

func TestSettingsValidation(t *testing.T) {
	d := newFakeDocker(t)
	s := startData(t, d, t.TempDir())
	cases := map[string]map[string]any{
		"retention_count: must be between 1 and 100":               {"retention_count": 0},
		"max_app_size_gb: must be between 0.1 and 10000":           {"max_app_size_gb": 0},
		"schedule: invalid cron expression":                        {"schedule": "61 * * * *"},
		"backup_mode: invalid value":                               {"backup_mode": "usb"},
		"rclone_remote: use the form remote:folder":                {"rclone_remote": "-x"},
		"rclone_bwlimit: use e.g. 10M, off, or 08:00,2M 23:00,off": {"rclone_bwlimit": "fast"},
		"notify_telegram_token: looks wrong (123456:ABC...)":       {"notify_telegram_token": "abc"},
		"notify_ntfy_url: must start with http:// or https://":     {"notify_ntfy_url": "ftp://x"},
		"schedule_enabled: expected true/false":                    {"schedule_enabled": "yes"},
		"excluded_auto_apps: invalid list":                         {"excluded_auto_apps": []string{"../x"}},
		"encryption_password: required when encryption is on":      {"encryption_enabled": true},
		"notify_telegram_chat: numeric chat id or @channel":        {"notify_telegram_chat": "chat"},
		"gfs_daily: must be between 0 and 120":                     {"gfs_daily": 500},
	}
	for want, body := range cases {
		if r := s.do("POST", "/api/settings", body); r.StatusCode != 400 || r.detail() != want {
			t.Errorf("%v: %d %q, want %q", body, r.StatusCode, r.detail(), want)
		}
	}
	r := s.do("POST", "/api/settings", map[string]any{"schedule": "30 3 * * 7", "schedule_enabled": true, "notify_webhook_url": "https://example.com/h",
		"last_cloud_sync": "hacked", "unknown_key": 1, "retention_mode": "gfs", "gfs_weekly": 8})
	expect(t, r, 200, "valid settings")
	pub := r.json(t)["settings"].(map[string]any)
	if pub["notify_webhook_url"] != nil || pub["notify_webhook_url_set"] != true || pub["last_cloud_sync"] == "hacked" ||
		pub["unknown_key"] != nil || pub["retention_mode"] != "gfs" || pub["gfs_weekly"] != 8.0 {
		t.Fatalf("settings %v", pub)
	}
	r = s.get("/api/overview")
	if r.StatusCode != 200 {
		t.Fatalf("overview %d:\n%s", r.StatusCode, s.log)
	}
	ov := r.json(t)
	if fmt.Sprint(ov["notify_channels"]) != "[webhook]" || ov["schedule_next"].(map[string]any)["auto_backup_all"] == nil {
		t.Fatalf("overview %v %v", ov["notify_channels"], ov["schedule_next"])
	}
	next := ov["schedule_next"].(map[string]any)["auto_backup_all"].(string)
	if ts, err := time.ParseInLocation("2006-01-02 15:04:05", next, time.Local); err != nil || ts.Weekday() != time.Sunday {
		t.Fatalf("7 = Sunday: next run %s", next)
	}
	for want, body := range map[string]map[string]any{
		"excludes: invalid pattern ../x":             {"excludes": []string{"../x"}},
		"pre_cmd: at most 1000 characters":           {"pre_cmd": strings.Repeat("x", 1001)},
		"retention_count: must be between 0 and 100": {"retention_count": 101},
	} {
		if r := s.do("POST", "/api/apps/app1/settings", body); r.StatusCode != 400 || r.detail() != want {
			t.Errorf("app %v: %d %q", body, r.StatusCode, r.detail())
		}
	}
	expect(t, s.do("POST", "/api/notify/test", nil), 200, "notify test") // webhook to example.com may fail: still 200
	expect(t, s.get("/api/apps/a%20b/settings"), 400, "bad app name in URL")
	expect(t, s.get("/api/history?kind=nope"), 400, "bad history kind")
}

func TestRecoveryKey(t *testing.T) {
	d := newFakeDocker(t)
	s := startData(t, d, t.TempDir())
	os.MkdirAll(filepath.Join(s.root, "rclone"), 0o755)
	expect(t, s.do("POST", "/api/rclone/config", map[string]any{"config_text": "[loc]\ntype = local\n"}), 200, "rclone config")
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"pre_cmd": "pg_dump"}), 200, "app settings")
	expect(t, s.do("POST", "/api/recovery-key/export", map[string]any{"passphrase": "short"}), 400, "short passphrase")
	r := s.do("POST", "/api/recovery-key/export", map[string]any{"passphrase": "long enough"})
	expect(t, r, 200, "export")
	key := r.json(t)["recovery_key"].(string)
	if !strings.HasPrefix(key, "CBMKEY2:") {
		t.Fatalf("key %s", key)
	}
	// import on a fresh server
	s2 := startData(t, d, t.TempDir())
	r = s2.do("POST", "/api/recovery-key/import", map[string]any{"recovery_key": key, "passphrase": "wrong one"})
	if r.StatusCode != 400 || r.detail() != "Khóa khôi phục không hợp lệ: wrong passphrase" {
		t.Fatalf("wrong passphrase: %d %s", r.StatusCode, r.body)
	}
	expect(t, s2.do("POST", "/api/recovery-key/import", map[string]any{"recovery_key": key, "passphrase": "long enough"}), 200, "import")
	if s2.get("/api/rclone/config").json(t)["config_text"] != "[loc]\ntype = local\n" {
		t.Fatal("rclone.conf not restored")
	}
	if s2.get("/api/apps/app1/settings").json(t)["pre_cmd"] != "pg_dump" {
		t.Fatal("app settings not restored")
	}
	k1, _ := os.ReadFile(filepath.Join(s.root, ".manifest_keys"))
	k2, _ := os.ReadFile(filepath.Join(s2.root, ".manifest_keys"))
	var a, b []string
	json.Unmarshal(k1, &a)
	json.Unmarshal(k2, &b)
	if len(b) != 2 || b[1] != a[0] {
		t.Fatalf("signing keys %v -> %v", a, b)
	}
}

func rcloneInstalled(t *testing.T) {
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Skip("rclone not installed")
	}
}

func TestCloudLocalRemote(t *testing.T) {
	rcloneInstalled(t)
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	cloud, mirror := t.TempDir(), t.TempDir()
	s := startData(t, d, data)
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"excludes": []string{"cache"},
		"pre_cmd": "echo dump > " + filepath.Join(dir, "dump.sql")}), 200, "app settings")
	expect(t, s.do("POST", "/api/rclone/config", map[string]any{"config_text": "[loc]\ntype = local\n"}), 200, "rclone config")
	expect(t, s.do("POST", "/api/settings", map[string]any{"backup_mode": "local_cloud", "rclone_remote": "loc:" + cloud,
		"rclone_remote_2": "loc:" + mirror}), 200, "settings")
	r := s.do("POST", "/api/cloud/test", map[string]any{"which": 1})
	if r.StatusCode != 200 || r.json(t)["ok"] != true {
		t.Fatalf("cloud test: %s", r.body)
	}
	if st := s.run("POST", "/api/backup/app1", nil); st["status"] != "completed" {
		t.Fatalf("backup: %v\n%s", st, s.log)
	}
	ver := s.versions("app1")[0]
	for _, root := range []string{cloud, mirror} {
		mf := readJSONFile(t, filepath.Join(root, "apps", "app1", ver, "manifest.json"))
		if mf["synced_cloud"] != true {
			t.Fatalf("cloud manifest %v", mf)
		}
	}
	if apps := s.get("/api/cloud/apps").json(t)["apps"]; fmt.Sprint(apps) != "[app1]" {
		t.Fatalf("cloud apps %v", apps)
	}
	// only on the Cloud now: restore downloads it
	expect(t, s.do("DELETE", "/api/backup/app1/"+ver+"?target=ssd", nil), 200, "delete ssd copy")
	ov := s.get("/api/overview").json(t)
	b := ov["backups"].([]any)[0].(map[string]any)
	if b["on_ssd"] != false || b["on_cloud"] != true {
		t.Fatalf("after deleting the SSD copy %v", b)
	}
	mutate(t, dir, single)
	if st := s.run("POST", "/api/restore", map[string]any{"app_name": "app1", "version_id": ver, "source": "cloud"}); st["status"] != "completed" {
		t.Fatalf("restore from cloud: %v\n%s", st, s.log)
	}
	checkRestored(t, dir, single)
	if st := s.run("POST", "/api/verify/run", nil); st["status"] != "completed" {
		t.Fatalf("verify with cloud: %v %v", st, s.get("/api/verify/report").json(t))
	}
	// push / pull buttons
	if st := s.run("POST", "/api/cloud/sync-up", map[string]any{"app_name": "app1"}); st["status"] != "completed" {
		t.Fatalf("sync-up: %v", st)
	}
	os.RemoveAll(filepath.Join(s.root, "apps", "app1"))
	if st := s.run("POST", "/api/cloud/pull-catalog", map[string]any{}); st["status"] != "completed" {
		t.Fatalf("pull: %v", st)
	}
	if _, err := os.Stat(filepath.Join(s.root, "apps", "app1", ver, "manifest.json")); err != nil {
		t.Fatal("pull did not bring the backup back")
	}
	historyIs(t, s, "cloud_pull", "success")
	// delete everywhere
	expect(t, s.do("DELETE", "/api/backup/app1/"+ver+"?target=both", nil), 200, "delete")
	if _, err := os.Stat(filepath.Join(cloud, "apps", "app1", ver)); err == nil {
		t.Fatal("cloud copy not deleted")
	}
}

// docker stop during a backup that stopped the app: the server cancels the task and starts the app again
// before it exits.
func TestShutdownDuringBackup(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir, single := appData(t, data)
	// a large sparse file keeps the archiving (app stopped) busy for a while
	big, err := os.Create(filepath.Join(dir, "big.img"))
	if err != nil {
		t.Fatal(err)
	}
	big.Truncate(40 << 30)
	big.Close()
	c := d.add("app1", "img", [2]string{dir, "/config"}, [2]string{single, "/c"})
	s := startData(t, d, data)
	expect(t, s.do("POST", "/api/settings", map[string]any{"max_app_size_gb": 10000}), 200, "settings")
	expect(t, s.do("POST", "/api/apps/app1/settings", map[string]any{"stop_during_backup": true}), 200, "app settings")
	expect(t, s.do("POST", "/api/backup/app1", nil), 200, "backup")
	for i := 0; i < 100 && !strings.Contains(strings.Join(d.events(), " "), "stop "); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if st := d.status(c); st != "exited" {
		t.Fatalf("app not stopped for the backup: %s %v", st, d.events())
	}
	started := time.Now()
	s.stop()
	if time.Since(started) > 15*time.Second {
		t.Fatal("shutdown took too long")
	}
	if st := d.status(c); st != "running" {
		t.Fatalf("app left %s after shutdown: %v\n%s", st, d.events(), s.log)
	}
	// no half-written snapshot is left behind
	left, _ := os.ReadDir(filepath.Join(s.root, "apps", "app1"))
	if len(left) != 0 {
		t.Fatalf("partial backup left: %v", left)
	}
}

// AppManager keeps its own backups of other apps in app-backups/ and the Trivy scanner in trivy/: they
// are not archived with it, and a restore leaves them where they are.
func TestAppManagerBuiltinExcludes(t *testing.T) {
	d := newFakeDocker(t)
	data := t.TempDir()
	dir := filepath.Join(data, "appmanager", "data")
	for rel, body := range map[string]string{"app.db": "v1", "app-backups/home-os/1.tar.gz": "big",
		"trivy/cache/db.bin": "scanner", "compose-good/x.yml": "kept in the archive"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644)
	}
	d.add("manager", "ghcr.io/boystyle2010/appmanager-pro:latest", [2]string{dir, "/app/data"})
	s := startData(t, d, data)
	if st := s.run("POST", "/api/backup/manager", nil); st["status"] != "completed" {
		t.Fatalf("backup: %v\n%s", st, s.log)
	}
	ver := s.versions("manager")[0]
	f, err := os.Open(filepath.Join(s.root, "apps", "manager", ver, "appdata.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gz, _ := gzip.NewReader(f)
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	f.Close()
	all := strings.Join(names, "\n")
	if strings.Contains(all, "app-backups") || strings.Contains(all, "trivy") || !strings.Contains(all, "compose-good/x.yml") {
		t.Fatalf("archive:\n%s", all)
	}
	if b := s.get("/api/apps/manager/settings").json(t)["builtin_excludes"]; fmt.Sprint(b) != "[app-backups trivy]" {
		t.Fatalf("builtin_excludes %v", b)
	}

	os.WriteFile(filepath.Join(dir, "app.db"), []byte("v2"), 0o644)
	os.WriteFile(filepath.Join(dir, "app-backups", "home-os", "2.tar.gz"), []byte("newer"), 0o644)
	if st := s.run("POST", "/api/restore", map[string]any{"app_name": "manager", "version_id": ver}); st["status"] != "completed" {
		t.Fatalf("restore: %v\n%s", st, s.log)
	}
	for rel, want := range map[string]string{"app.db": "v1", "app-backups/home-os/1.tar.gz": "big",
		"app-backups/home-os/2.tar.gz": "newer", "trivy/cache/db.bin": "scanner", "compose-good/x.yml": "kept in the archive"} {
		if b, _ := os.ReadFile(filepath.Join(dir, rel)); string(b) != want {
			t.Errorf("%s = %q, want %q", rel, b, want)
		}
	}
}
