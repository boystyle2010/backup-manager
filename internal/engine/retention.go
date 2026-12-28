package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/retention"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

// retentionKeep: per-app override > Cloud count (on Cloud) > global rule (count or GFS).
func (e *Engine) retentionKeep(app string, versions []string, st settings.S, cloud bool) map[string]bool {
	if n := e.AppConfig(app).RetentionCount; n > 0 {
		return retention.Keep(versions, "count", n, 0, 0, 0)
	}
	if crc := st.Int("cloud_retention_count", 0); cloud && crc > 0 {
		return retention.Keep(versions, "count", crc, 0, 0, 0)
	}
	return retention.Keep(versions, st.Str("retention_mode"), st.Int("retention_count", 5),
		st.Int("gfs_daily", 7), st.Int("gfs_weekly", 4), st.Int("gfs_monthly", 6))
}

func union(a, b []string) []string {
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, x := range b {
		set[x] = true
	}
	return sortedKeys(set)
}

// versions of one app in one place (SSD or a remote).
type versions struct {
	signed, legacy []string // real ones: they can be restored. Legacy have no signature.
	unfinished     []string // a version id, but no manifest: cut off
}

func (v versions) real() []string { return union(v.signed, v.legacy) }

func (v *versions) add(ver string, signed bool) {
	if signed {
		v.signed = append(v.signed, ver)
	} else {
		v.legacy = append(v.legacy, ver)
	}
}

// keepOf applies the rule to the versions of all places together. Signed versions are also counted
// without the unsigned ones: anybody who can write to the Cloud can put an unsigned one there, and that
// must not push a signed one out.
func (e *Engine) keepOf(app string, st settings.S, cloud bool, places ...versions) map[string]bool {
	var signed, all []string
	for _, p := range places {
		signed, all = append(signed, p.signed...), append(all, p.real()...)
	}
	keep := e.retentionKeep(app, signed, st, cloud)
	for v := range e.retentionKeep(app, all, st, cloud) {
		keep[v] = true
	}
	return keep
}

func (e *Engine) ssdVersions(app string) versions {
	var out versions
	ents, _ := os.ReadDir(filepath.Join(e.appsDir(), app))
	for _, d := range ents {
		ver := d.Name()
		if !d.IsDir() {
			continue
		}
		if _, signed, ok := e.realVersion(app, ver); ok {
			out.add(ver, signed)
		} else if _, err := os.Lstat(filepath.Join(e.verDir(app, ver), "manifest.json")); os.IsNotExist(err) && versionName.MatchString(ver) {
			out.unfinished = append(out.unfinished, ver)
		} else {
			logf("[retention] %s/%s on the SSD is not a valid version: not counted, not deleted", app, ver)
		}
	}
	return out
}

// cloudVersions reads what a remote really holds: the list of files, and every manifest. An error means
// that nothing is known about the remote.
func (e *Engine) cloudVersions(ctx context.Context, remote, app string) (versions, error) {
	var out versions
	files, err := e.cloudFiles(ctx, 90*time.Second, remote+"/apps/"+app)
	if err != nil {
		return out, err
	}
	dirs, manifests := map[string]bool{}, false
	for p := range files {
		if ver, rest, ok := strings.Cut(p, "/"); ok && safety.IsSafeName(ver) {
			dirs[ver] = true
			manifests = manifests || rest == "manifest.json"
		}
	}
	if len(dirs) == 0 {
		return out, nil
	}
	tmp, err := e.newStage()
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(tmp)
	if manifests {
		res, err := e.Rclone.Run(ctx, 180*time.Second, "copy", remote+"/apps/"+app, tmp, "--include", "/*/manifest.json",
			"--max-size", "1M", "--transfers", "8", "--contimeout", "15s", "--timeout", "60s")
		if err != nil {
			return out, err
		}
		if res.Code != 0 {
			return out, rcloneError(res, "Lỗi rclone")
		}
	}
	for _, ver := range sortedKeys(dirs) {
		if _, ok := files[ver+"/manifest.json"]; !ok {
			if versionName.MatchString(ver) {
				out.unfinished = append(out.unfinished, ver)
			}
			continue
		}
		m, err := readManifest(filepath.Join(tmp, ver, "manifest.json"))
		if err == nil && files[ver+"/"+str(m, "archive_file")] > 0 {
			if signed, ok := e.genuine(m, app, ver); ok {
				out.add(ver, signed)
				continue
			}
		}
		logf("[retention] %s/%s on %s is not a valid version: not counted, not deleted", app, ver, remote)
	}
	return out, nil
}

// expired lists what the rule removes from one place: real versions it does not keep, and unfinished
// ones that are older than everything that is kept.
func (v versions) expired(keep map[string]bool) []string {
	var out []string
	kept := sortedKeys(keep)
	for _, ver := range v.real() {
		if !keep[ver] {
			out = append(out, ver)
		}
	}
	for _, ver := range v.unfinished {
		if len(kept) > 0 && ver < kept[0] {
			out = append(out, ver)
		}
	}
	return out
}

// ApplyRetention counts snapshots across SSD and Cloud together ("keep 3" = 3 versions in all), then
// removes the others on both sides. Only real versions count: a ghost in the cache, junk or a damaged
// manifest never takes the place of one, and is never deleted here. When the primary remote cannot be
// read, nothing on any remote is deleted: nobody knows which copy is the last one.
func (e *Engine) ApplyRetention(ctx context.Context, app string, st settings.S) {
	if !safety.IsSafeName(app) || e.Signer.Damaged() {
		return
	}
	if st == nil {
		loaded, lerr := e.Settings.Load()
		if lerr != nil {
			return
		}
		st = loaded
	}
	defer e.InvalidateSizes()
	ssd := e.ssdVersions(app)
	var remotes []string
	if len(e.Rclone.Remotes()) > 0 {
		remotes = st.Remotes()
	}
	cloud := map[string]versions{} // the remotes that could be read
	for i, r := range remotes {
		v, err := e.cloudVersions(ctx, r, app)
		if err != nil {
			logf("[retention] %s: cannot read %s, nothing is deleted there: %v", app, r, err)
			if i == 0 {
				break
			}
			continue
		}
		cloud[r] = v
	}
	places := []versions{ssd}
	if len(remotes) > 0 {
		places = append(places, cloud[remotes[0]])
	}
	keepAll := e.keepOf(app, st, false, places...)
	for _, v := range ssd.expired(keepAll) {
		if err := os.RemoveAll(e.verDir(app, v)); err != nil {
			logf("[retention] could not delete %s/%s: %v", app, v, err)
		}
	}
	ownCount := st.Int("cloud_retention_count", 0) > 0 && e.AppConfig(app).RetentionCount <= 0
	var purged []string
	for i, r := range remotes {
		here, ok := cloud[r]
		if !ok {
			continue
		}
		var keep map[string]bool
		if ownCount {
			keep = e.keepOf(app, st, true, here)
		} else {
			// the mirror may hold the last copy of a version that the primary lost: count it as well
			keep = e.keepOf(app, st, false, append(places, here)...)
			for v := range keepAll {
				keep[v] = true
			}
		}
		for _, v := range here.expired(keep) {
			if err := e.purgeCloud(r + "/apps/" + app + "/" + v); err != nil {
				logf("[retention] could not delete %s/%s on %s: %v", app, v, r, err)
			} else if i == 0 {
				purged = append(purged, app+"/"+v)
			}
		}
	}
	if len(purged) > 0 {
		cache := e.loadCloudCache()
		for _, k := range purged {
			delete(cache, k)
		}
		e.saveCloudCache(cache)
	}
}

// ScheduleRetention remembers that retention must run. A pass is never dropped: if the single
// task claim is busy, one background loop runs it once the claim is free. If the claim is free,
// the pass runs on this goroutine so a settings save finishes before it returns. BackupApp's own
// ApplyRetention stays inside the backup claim and must not call this.
func (e *Engine) ScheduleRetention() {
	e.retMu.Lock()
	e.retDirty = true
	if e.retLoop {
		e.retMu.Unlock()
		return
	}
	e.retLoop = true
	e.retMu.Unlock()
	if e.Tasks.State().Active {
		go e.retentionLoop()
		return
	}
	e.retentionLoop()
}

func (e *Engine) retentionLoop() {
	for {
		if !e.Tasks.WaitIdle() {
			e.retMu.Lock()
			e.retLoop = false
			e.retMu.Unlock()
			return
		}
		e.retMu.Lock()
		if !e.retDirty {
			e.retLoop = false
			e.retMu.Unlock()
			return
		}
		e.retDirty = false
		e.retMu.Unlock()
		run := e.Tasks.Claim("retention", "Đang dọn bản sao lưu cũ...", "", 0)
		if run == nil {
			e.retMu.Lock()
			e.retDirty = true
			e.retMu.Unlock()
			continue
		}
		e.EnforceAllRetentions()
		run.Update(false, "retention", "Đã dọn bản sao lưu cũ", "", 100, "completed")
		run.Finish()
	}
}

// EnforceAllRetentions applies the rules to every app on the SSD and in the Cloud cache.
func (e *Engine) EnforceAllRetentions() {
	defer func() {
		if r := recover(); r != nil {
			logf("[RETENTION CLEANUP ERROR] %v", r)
		}
	}()
	st, err := e.Settings.Load()
	if err != nil {
		return
	}
	apps := map[string]bool{}
	if ents, err := os.ReadDir(e.appsDir()); err == nil {
		for _, d := range ents {
			if d.IsDir() {
				apps[d.Name()] = true
			}
		}
	}
	for k, v := range e.loadCloudCache() {
		if i := strings.Index(k, "/"); i > 0 {
			apps[k[:i]] = true
		}
		if a := str(v, "app_name"); a != "" {
			apps[a] = true
		}
	}
	for _, a := range sortedKeys(apps) {
		if safety.IsSafeName(a) {
			e.ApplyRetention(context.Background(), a, st)
		}
	}
}
