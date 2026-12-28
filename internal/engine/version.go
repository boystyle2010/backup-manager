package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/rclone"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

const versionLayout = "20060102_150405"

// newVersion creates the folder of a new version and returns its id and time. The id is the second it
// was made in; one that is taken moves on to the next free second (two runs in one second, or the hour
// that comes twice when summer time ends). Mkdir fails on a folder that exists, so the folder is empty
// and belongs to this backup alone. Ids on the Cloud count too: a version uploaded over another one
// would replace its files.
func (e *Engine) newVersion(ctx context.Context, app string, st settings.S) (string, time.Time, error) {
	if err := os.MkdirAll(filepath.Join(e.appsDir(), app), 0o700); err != nil {
		return "", time.Time{}, err
	}
	taken := map[string]bool{}
	for k := range e.loadCloudCache() {
		if v, ok := strings.CutPrefix(k, app+"/"); ok {
			taken[v] = true
		}
	}
	if m := st.Str("backup_mode"); (m == "cloud" || m == "local_cloud") && len(e.Rclone.Remotes()) > 0 {
		for _, r := range st.Remotes() { // a remote that does not answer: the upload will tell
			res, err := e.Rclone.Run(ctx, 35*time.Second, "lsf", r+"/apps/"+app, "--dirs-only", "--contimeout", "15s", "--timeout", "30s")
			if err != nil || res.Code != 0 {
				continue
			}
			for _, l := range rclone.Lines(res.Stdout) {
				taken[strings.TrimRight(l, "/")] = true
			}
		}
	}
	t := time.Now()
	for range 2 * 3600 {
		if ver := t.Format(versionLayout); !taken[ver] {
			err := os.Mkdir(e.verDir(app, ver), 0o700)
			if err == nil {
				return ver, t, nil
			}
			if !os.IsExist(err) {
				return "", time.Time{}, err
			}
		}
		t = t.Add(time.Second)
	}
	return "", time.Time{}, fmt.Errorf("không tạo được mã phiên bản mới cho %s", app)
}

// isVersionID: the form of the names that newVersion makes, and a date that exists. (time.Parse alone
// would also take fractions of a second.)
func isVersionID(ver string) bool {
	_, err := time.Parse(versionLayout, ver)
	return err == nil && versionName.MatchString(ver)
}

// genuine tells whether a manifest may count as a version: right shape and names, a version id, and a
// signature that verifies. signed is false for one from an older release, which has no signature.
func (e *Engine) genuine(m map[string]any, app, ver string) (signed, ok bool) {
	if !isVersionID(ver) || safety.CheckManifestShape(m, app, ver) != nil {
		return false, false
	}
	if _, has := m["sig"]; !has {
		return false, true
	}
	return true, e.Signer.Verify(m)
}

// realVersion is genuine for a version on the SSD, with its archive there.
func (e *Engine) realVersion(app, ver string) (m map[string]any, signed, ok bool) {
	m, err := e.completeVersion(app, ver)
	if err != nil {
		return nil, false, false
	}
	if fi, err := os.Stat(filepath.Join(e.verDir(app, ver), str(m, "archive_file"))); err != nil || fi.Size() == 0 {
		return nil, false, false
	}
	signed, ok = e.genuine(m, app, ver)
	return m, signed, ok
}
