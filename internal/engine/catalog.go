package engine

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/store"
)

// ---- Cloud index cache (cloud_index_cache.json: "app/version" -> manifest) ----

func (e *Engine) loadCloudCache() map[string]map[string]any {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()
	out := map[string]map[string]any{}
	b, err := os.ReadFile(e.file("cloud_index_cache.json"))
	if err != nil {
		return out
	}
	m, err := decodeObject(b)
	if err != nil {
		return out
	}
	for k, v := range m {
		if mm, ok := v.(map[string]any); ok {
			out[k] = mm
		}
	}
	return out
}

func (e *Engine) saveCloudCache(c map[string]map[string]any) {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()
	_ = writeJSON(e.file("cloud_index_cache.json"), c)
}

// RefreshCloudCache lists the manifests on the primary remote and updates the cache.
func (e *Engine) RefreshCloudCache(ctx context.Context) map[string]map[string]any {
	remote := ""
	if st, err := e.Settings.Load(); err == nil {
		remote = st.Remote()
	}
	if remote == "" || len(e.Rclone.Remotes()) == 0 {
		return e.loadCloudCache()
	}
	res, err := e.Rclone.Run(ctx, 25*time.Second, "lsf", remote+"/apps", "-R", "--files-only", "--include", "manifest.json")
	if err != nil || res.Code != 0 {
		return e.loadCloudCache()
	}
	cache := e.loadCloudCache()
	found := map[string]bool{}
	cats := 0
	const cloudCatLimit = 64 // leftover unknown manifests are fetched on the next refresh
	for _, line := range strings.Split(res.Stdout, "\n") {
		parts := strings.Split(strings.TrimSpace(line), "/")
		if len(parts) < 3 || parts[len(parts)-1] != "manifest.json" {
			continue
		}
		app, ver := parts[0], parts[1]
		// folder names from the Cloud are outside data: safe names only (no path traversal)
		if !safety.IsSafeName(app) || !safety.IsSafeName(ver) {
			continue
		}
		key := app + "/" + ver
		found[key] = true
		if _, ok := cache[key]; ok {
			continue
		}
		local := filepath.Join(e.verDir(app, ver), "manifest.json")
		if _, err := os.Stat(local); err == nil {
			if m, err := readManifest(local); err == nil {
				cache[key] = m
			}
			continue
		}
		if cats >= cloudCatLimit {
			continue
		}
		cats++
		cat, err := e.Rclone.Run(ctx, 12*time.Second, "cat", remote+"/apps/"+app+"/"+ver+"/manifest.json")
		if err == nil && cat.Code == 0 && len(cat.Stdout) < 1<<20 {
			if m, err := decodeObject([]byte(cat.Stdout)); err == nil && str(m, "app_name") == app {
				cache[key] = m
			}
		}
	}
	clean := map[string]map[string]any{}
	for k, v := range cache {
		if found[k] {
			clean[k] = v
		}
	}
	e.saveCloudCache(clean)
	return clean
}

// ---- merged catalog (SSD + Cloud) ----

// MergedBackups lists every snapshot on the SSD and / or the Cloud, newest version first.
func (e *Engine) MergedBackups() []map[string]any {
	cloud := e.loadCloudCache()
	var list []map[string]any
	seen := map[string]bool{}
	apps, _ := os.ReadDir(e.appsDir())
	for _, a := range apps { // ReadDir is sorted by name
		if !a.IsDir() {
			continue
		}
		vers, _ := os.ReadDir(filepath.Join(e.appsDir(), a.Name()))
		for i := len(vers) - 1; i >= 0; i-- {
			v := vers[i]
			m, err := readManifest(filepath.Join(e.appsDir(), a.Name(), v.Name(), "manifest.json"))
			if err != nil || str(m, "app_name") != a.Name() || str(m, "version_id") != v.Name() {
				continue
			}
			key := a.Name() + "/" + v.Name()
			m["on_ssd"] = true
			_, m["on_cloud"] = cloud[key]
			seen[key] = true
			list = append(list, m)
		}
	}
	keys := make([]string, 0, len(cloud))
	for k := range cloud {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := cloud[k]
		if seen[k] || !safety.IsSafeName(str(c, "app_name")) || !safety.IsSafeName(str(c, "version_id")) {
			continue
		}
		item := make(map[string]any, len(c)+2)
		for kk, vv := range c {
			item[kk] = vv
		}
		item["on_ssd"], item["on_cloud"] = false, true
		list = append(list, item)
	}
	for _, it := range list {
		_, it["signed"] = it["sig"].(string)
		if num(it["size_mb"]) <= 0 {
			it["size_mb"] = 0.01
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return str(list[i], "version_id") > str(list[j], "version_id") })
	return list
}

// ---- containers ----

var ignoredMountSources = []string{"/var/run/docker.sock", "/etc/localtime", "/etc/timezone", "/run/dbus", "/dev", "/sys", "/proc"}

// ShouldBackupMount: which mounts of an app hold its data (not system paths, not other apps' AppData).
// aliases are extra AppData owners, usually the compose project name (one path segment, no slash).
func (e *Engine) ShouldBackupMount(source, app string, aliases []string) bool {
	src := strings.TrimRight(source, "/")
	br := strings.TrimRight(e.Cfg.BackupRoot, "/")
	switch src {
	case "", "/", "/DATA", "/DATA/Media", "/DATA/Downloads", AppDataDir, br:
		return false
	}
	if strings.HasPrefix(src, br+"/") {
		return false
	}
	// never back up / overwrite another app's AppData folder. The folder name must be this container
	// or its compose project — "backup" must not match "backup-manager".
	if app != "" && strings.HasPrefix(src, AppDataDir+"/") {
		parts := strings.Split(src, "/")
		if len(parts) >= 4 && !mountOwned(parts[3], app, aliases) {
			return false
		}
	}
	for _, ig := range ignoredMountSources {
		if src == ig || strings.HasPrefix(src, ig+"/") {
			return false
		}
	}
	return true
}

// mountOwned is an exact path segment: the container name, or a compose project alias.
func mountOwned(owner, app string, aliases []string) bool {
	if owner == app {
		return true
	}
	for _, a := range aliases {
		if a != "" && owner == a {
			return true
		}
	}
	return false
}

// composeAliases is com.docker.compose.project when it is a single safe path segment.
// A value with a slash is ignored (it is not a folder name under AppData).
func composeAliases(labels map[string]string) []string {
	p := labels["com.docker.compose.project"]
	if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "/\\\x00") {
		return nil
	}
	return []string{p}
}

func (e *Engine) isSelf(name string) bool {
	return name == e.Cfg.SelfContainer || name == "backup-manager" || name == "casaos-backup-manager"
}

// IsSelf reports whether name is this Backup Manager container (backup and restore both refuse it).
func (e *Engine) IsSelf(name string) bool { return e.isSelf(name) }

// DiscoverContainers lists the apps (all containers except this one) with their data mounts.
func (e *Engine) DiscoverContainers(ctx context.Context, merged []map[string]any) ([]map[string]any, error) {
	cts, err := e.Docker.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, c := range cts {
		name := c.Name()
		if e.isSelf(name) {
			continue
		}
		mounts := []map[string]any{}
		aliases := composeAliases(c.Labels())
		for _, m := range c.Mounts() {
			if e.ShouldBackupMount(m.Source, name, aliases) {
				mounts = append(mounts, map[string]any{"type": m.Type, "source": m.Source, "destination": m.Destination})
			}
		}
		var snaps []map[string]any
		ssd, cloud := 0, 0
		for _, b := range merged {
			if str(b, "app_name") == name {
				snaps = append(snaps, b)
				if b["on_ssd"] == true {
					ssd++
				}
				if b["on_cloud"] == true {
					cloud++
				}
			}
		}
		latest := "Chưa có"
		if len(snaps) > 0 {
			latest = str(snaps[0], "timestamp_str")
		}
		image := c.Image()
		if image == "" {
			image = "unknown"
		}
		id := c.ID()
		if len(id) > 12 {
			id = id[:12]
		}
		out = append(out, map[string]any{
			"id": id, "name": name, "image": image, "status": c.Status(), "network_mode": c.NetworkMode(),
			"data_mounts": mounts, "backup_count": len(snaps), "ssd_count": ssd, "cloud_count": cloud,
			"has_ssd": ssd > 0, "has_cloud": cloud > 0, "latest_backup": latest,
		})
	}
	return out, nil
}

// ---- folder sizes (cached; the AppData walk can take seconds) ----

type sizeEntry struct {
	at  time.Time
	val float64
}

type sizeCache struct {
	mu   sync.Mutex
	m    map[string]sizeEntry
	busy map[string]bool
}

// InvalidateSizes marks every size stale but keeps the value (shown until the new one is ready).
func (e *Engine) InvalidateSizes() {
	e.sizes.mu.Lock()
	defer e.sizes.mu.Unlock()
	for k, v := range e.sizes.m {
		e.sizes.m[k] = sizeEntry{time.Time{}, v.val}
	}
}

func walkSizeMB(path string) float64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return round2(float64(total) / (1 << 20))
}

// DirSizeMB walks path (cached for ttl).
func (e *Engine) DirSizeMB(path string, ttl time.Duration) float64 {
	e.sizes.mu.Lock()
	hit, ok := e.sizes.m[path]
	e.sizes.mu.Unlock()
	if ok && time.Since(hit.at) < ttl {
		return hit.val
	}
	if _, err := os.Stat(path); err != nil {
		return 0
	}
	v := walkSizeMB(path)
	e.sizes.mu.Lock()
	e.sizes.m[path] = sizeEntry{time.Now(), v}
	e.sizes.mu.Unlock()
	return v
}

// DirSizeMBBackground returns the last known size (0 the first time) and walks in the background.
func (e *Engine) DirSizeMBBackground(path string, ttl time.Duration) float64 {
	e.sizes.mu.Lock()
	defer e.sizes.mu.Unlock()
	hit, ok := e.sizes.m[path]
	if ok && time.Since(hit.at) < ttl {
		return hit.val
	}
	if !e.sizes.busy[path] {
		e.sizes.busy[path] = true
		go func() {
			v := 0.0
			if _, err := os.Stat(path); err == nil {
				v = walkSizeMB(path)
			}
			e.sizes.mu.Lock()
			e.sizes.m[path] = sizeEntry{time.Now(), v}
			delete(e.sizes.busy, path)
			e.sizes.mu.Unlock()
		}()
	}
	return hit.val
}

func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}

// Disk returns total / used / free bytes of the filesystem holding path.
func Disk(path string) (total, used, free uint64) {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0, 0, 0
	}
	total = st.Blocks * uint64(st.Frsize)
	free = st.Bavail * uint64(st.Frsize)
	used = (st.Blocks - st.Bfree) * uint64(st.Frsize)
	return
}

func (e *Engine) freeBytes() uint64 {
	_, _, f := Disk(e.Cfg.BackupRoot)
	return f
}

// ---- last run report (last_run_report.json) ----

func (e *Engine) LastReport() map[string]any {
	e.reportMu.Lock()
	defer e.reportMu.Unlock()
	if b, err := os.ReadFile(e.file("last_run_report.json")); err == nil {
		if m, err := decodeObject(b); err == nil {
			return m
		}
	}
	seen := map[string]bool{}
	succeeded := []any{}
	latest := ""
	for _, b := range e.MergedBackups() {
		a := str(b, "app_name")
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		if latest == "" {
			latest = str(b, "timestamp_str")
		}
		succeeded = append(succeeded, map[string]any{"app_name": a, "size_mb": b["size_mb"],
			"version_id": str(b, "version_id"), "synced_cloud": truthy(b["on_cloud"])})
	}
	id := ""
	if len(succeeded) > 0 {
		id = "init"
	}
	return map[string]any{"report_id": id, "timestamp": latest, "trigger_type": "Trạng thái khởi tạo hệ thống",
		"unread_by_admin": false, "has_warnings": false, "succeeded": succeeded, "skipped": []any{}}
}

func (e *Engine) SaveLastReport(r map[string]any) {
	e.reportMu.Lock()
	defer e.reportMu.Unlock()
	_ = writeJSON(e.file("last_run_report.json"), r)
}

// AckReport marks the last report as read.
func (e *Engine) AckReport() {
	r := e.LastReport()
	r["unread_by_admin"] = false
	e.SaveLastReport(r)
}

// VerifyReport is verify_report.json ({} when none).
func (e *Engine) VerifyReport() map[string]any {
	var m map[string]any
	if store.ReadJSON(e.file("verify_report.json"), &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}
