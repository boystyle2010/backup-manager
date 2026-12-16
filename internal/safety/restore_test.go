package safety

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeRestoreTarget(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	data := filepath.Join(base, "DATA")
	vols := filepath.Join(base, "volumes")
	outside := filepath.Join(base, "etc")
	backups := filepath.Join(data, "Backups")
	for _, d := range []string{data + "/AppData/app", data + "/disk2/AppData", vols, outside, backups} {
		os.MkdirAll(d, 0o755)
	}
	os.Symlink(outside, data+"/AppData/evil")            // planted link to outside
	os.Symlink(data+"/disk2/AppData", data+"/AppData2")  // link that stays inside /DATA
	os.Symlink(backups, data+"/AppData/bk")              // link into BACKUP_ROOT
	os.Symlink(outside, data+"/AppData/app/target_link") // the target itself is a link: replaced, not followed
	roots := []string{data, vols}
	cases := map[string]bool{
		data + "/AppData/app/config":      true,
		data + "/AppData/app/new/deeper":  true, // missing folders are fine
		vols + "/x/_data":                 true,
		data + "/AppData2/app":            true, // symlink inside the allowed folders
		data + "/AppData/app/target_link": true,
		data + "/AppData/evil/passwd":     false,
		data + "/AppData/evil/new/passwd": false,
		data + "/AppData/bk/x":            false,
		backups + "/x":                    false,
		outside + "/x":                    false,
		data:                              false,
		data + "/AppData/../../etc/x":     false,
		"relative/path":                   false,
		data + "/AppData//app":            false,
		"/":                               false,
	}
	for p, want := range cases {
		if got := SafeRestoreTarget(p, backups, roots); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

func TestNames(t *testing.T) {
	for v, want := range map[string]bool{"app": true, "a.b-c_1": true, "..": false, ".": false, "a/b": false, "": false} {
		if IsSafeName(v) != want {
			t.Errorf("%q", v)
		}
	}
	if !IsArcname("mount_0") || IsArcname("mount_x") || IsArcname("../mount_0") {
		t.Error("arcname")
	}
}
