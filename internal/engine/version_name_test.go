package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Retention never expires a version whose name is not a date and time, so none may come from the Cloud.
func TestCloudVersionNames(t *testing.T) {
	bad := []string{"zzz", "20261301_030000", "20260230_030000", "20260101_250000", "20260101_030000.5", "20260101_030000-1", "20260101"}
	for _, signed := range []bool{true, false} {
		x := newFlow(t, "a")
		c := x.onlyCloud(v1)
		good, _ := readManifest(filepath.Join(c, v1, "manifest.json"))
		for _, v := range bad {
			if err := copyTree(filepath.Join(c, v1), filepath.Join(c, v), ".", bounds{}); err != nil {
				t.Fatal(err)
			}
			m := map[string]any{}
			for k, val := range good {
				m[k] = val
			}
			m["version_id"] = v
			delete(m, "sig")
			if signed {
				m["sig"] = x.Signer.Sign(m)
			}
			writeJSON(filepath.Join(c, v, "manifest.json"), m)
		}
		s := x.pull("app")
		if s.Status != "error" || !strings.Contains(s.Detail, "Không nhận 7 bản") || !strings.Contains(s.Detail, "tên phiên bản") {
			t.Errorf("signed %v: %+v", signed, s)
		}
		if got := x.ssd(); got != v1 { // the good one still arrives
			t.Errorf("signed %v: on the SSD: %s", signed, got)
		}
		x.put("a/x", "live")
		for _, v := range bad {
			for _, src := range []string{"cloud", "ssd"} { // "ssd" falls back to the Cloud
				_, err := x.restore(RestoreRequest{Version: v, Source: src, AllowUnverified: true})
				if err == nil || !strings.Contains(err.Error(), "tên phiên bản") {
					t.Errorf("signed %v: %s from %s: %v", signed, v, src, err)
				}
			}
		}
		x.want("a/x", "live")
		if got := x.ssd(); got != v1 {
			t.Errorf("signed %v: after the restores: %s", signed, got)
		}
		x.clean()
		if got := names(c); len(strings.Fields(got)) != len(bad)+1 { // nothing is deleted on the Cloud
			t.Errorf("Cloud: %s", got)
		}
	}
}

// One that is on the SSD already (from an older release) can still be restored.
func TestOddVersionNameOnTheSSD(t *testing.T) {
	x := newFlow(t, "a")
	x.put("a/x", "saved")
	x.version("zzz")
	x.put("a/x", "live")
	if _, err := x.restore(RestoreRequest{Version: "zzz"}); err != nil {
		t.Fatal(err)
	}
	x.want("a/x", "saved")
	if _, err := os.Stat(x.verDir("app", "zzz")); err != nil {
		t.Fatal(err)
	}
}

// Pushing one would make every later pull fail, and deleting it on the Cloud would only help until the next push.
func TestPushLeavesOddVersionNames(t *testing.T) {
	x := newFlow(t, "a")
	primary, mirror := x.cloud()
	x.put("a/x", "saved")
	x.set("retention_count", 9)
	x.version("zzz")
	push := func(app, ver string) (bool, string) {
		r := x.Tasks.Claim("cloud_sync", "t", "", 1)
		defer r.Finish()
		return x.SyncToCloud(r, app, ver, true)
	}
	for _, c := range [][2]string{{"ALL", ""}, {"app", ""}, {"app", "zzz"}} { // nothing else to push
		if ok, msg := push(c[0], c[1]); ok || !strings.Contains(msg, "app/zzz") || strings.Contains(msg, "chưa hoàn tất") {
			t.Errorf("only zzz, %v: %v %s", c, ok, msg)
		}
	}
	x.version("20260230_030000")
	x.version(v1)
	os.MkdirAll(x.verDir("app", "20260102_030000"), 0o700) // cut off: a warning of its own
	for _, app := range []string{"ALL", "app"} {
		ok, msg := push(app, "")
		if !ok || !strings.Contains(msg, "ngày giờ (YYYYMMDD_HHMMSS): app/20260230_030000, app/zzz.") ||
			!strings.Contains(msg, "chưa hoàn tất: app/20260102_030000.") {
			t.Errorf("%s: %v %s", app, ok, msg)
		}
	}
	for _, c := range []string{primary, mirror} {
		if got := names(filepath.Join(c, "apps/app")); got != v1 {
			t.Errorf("on the Cloud: %s", got)
		}
	}
	for k := range x.loadCloudCache() {
		if k != "app/"+v1 {
			t.Errorf("in the Cloud catalog: %s", k)
		}
	}
	if s := x.pull("app"); s.Status != "completed" {
		t.Errorf("pull after the push: %+v", s)
	}
	if got := x.ssd(); got != v1+" 20260102_030000 20260230_030000 zzz" {
		t.Errorf("on the SSD: %s", got)
	}
}
