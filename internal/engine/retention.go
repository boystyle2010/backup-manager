package engine

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/rclone"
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

// ApplyRetention counts snapshots across SSD and Cloud together ("keep 3" = 3 versions in all), then
// removes the others on both sides. A remote that cannot be listed is left alone.
func (e *Engine) ApplyRetention(ctx context.Context, app string, st settings.S) {
	if !safety.IsSafeName(app) {
		return
	}
	if st == nil {
		loaded, lerr := e.Settings.Load()
		if lerr != nil {
			return
		}
		st = loaded
	}
	appDir := filepath.Join(e.appsDir(), app)
	var ssd, unfinished []string
	if ents, err := os.ReadDir(appDir); err == nil {
		for _, d := range ents {
			if !d.IsDir() || !safety.IsSafeName(d.Name()) {
				continue
			}
			if _, err := os.Lstat(filepath.Join(appDir, d.Name(), "manifest.json")); os.IsNotExist(err) {
				unfinished = append(unfinished, d.Name()) // a cut-off backup must not take the place of a good one
			} else {
				ssd = append(ssd, d.Name())
			}
		}
	}
	cache := e.loadCloudCache()
	var remotes []string
	if len(e.Rclone.Remotes()) > 0 {
		remotes = st.Remotes()
	}
	primary := ""
	if len(remotes) > 0 {
		primary = remotes[0]
	}
	var cached []string
	for k := range cache {
		if strings.HasPrefix(k, app+"/") {
			cached = append(cached, k[len(app)+1:])
		}
	}
	sort.Strings(cached)
	cloud := map[string][]string{} // nil value = could not list
	listed := map[string]bool{}
	for _, r := range remotes {
		res, err := e.Rclone.Run(ctx, 35*time.Second, "lsf", r+"/apps/"+app, "--dirs-only", "--contimeout", "15s", "--timeout", "30s")
		var vers []string
		ok := err == nil && res.Code == 0
		if ok {
			for _, l := range rclone.Lines(res.Stdout) {
				if v := strings.TrimRight(l, "/"); safety.IsSafeName(v) {
					vers = append(vers, v)
				}
			}
		}
		if r == primary {
			vers, ok = union(vers, cached), true
		}
		if ok {
			cloud[r], listed[r] = vers, true
		}
	}
	primaryVers := cached
	if listed[primary] {
		primaryVers = cloud[primary]
	}
	keepAll := e.retentionKeep(app, union(ssd, primaryVers), st, false)
	for _, v := range ssd {
		if !keepAll[v] {
			os.RemoveAll(filepath.Join(appDir, v))
		}
	}
	// unfinished folders go once they are older than every version that is kept
	if kept := sortedKeys(keepAll); len(kept) > 0 {
		for _, v := range unfinished {
			if v < kept[0] {
				os.RemoveAll(filepath.Join(appDir, v))
			}
		}
	}
	crc := st.Int("cloud_retention_count", 0)
	perApp := e.AppConfig(app).RetentionCount
	for _, r := range remotes {
		if !listed[r] {
			continue // not listed (network): delete nothing rather than guess
		}
		keep := keepAll
		if crc > 0 && perApp <= 0 {
			keep = e.retentionKeep(app, cloud[r], st, true)
		}
		for _, v := range cloud[r] {
			if !keep[v] {
				if r == primary {
					delete(cache, app+"/"+v)
				}
				e.purgeCloud(r + "/apps/" + app + "/" + v)
			}
		}
	}
	if len(remotes) == 0 && len(cached) > 0 {
		keep := keepAll
		if crc > 0 && perApp <= 0 {
			keep = e.retentionKeep(app, cached, st, true)
		}
		for _, v := range cached {
			if !keep[v] {
				delete(cache, app+"/"+v)
			}
		}
	}
	e.saveCloudCache(cache)
	e.InvalidateSizes()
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
