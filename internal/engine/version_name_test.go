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
