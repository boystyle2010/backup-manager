package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/rclone"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

// plaintextSpecExcludes drops a plaintext container_spec.json when container_spec.json.enc is
// already beside it, and returns rclone filters anchored to src. Only encrypted versions are
// excluded, so an unencrypted backup still uploads its plaintext spec. A relative path (with a
// slash, or a leading /) is required: a bare filename would hide every container_spec.json in the
// transfer, including unencrypted ones.
func plaintextSpecExcludes(src string) []string {
	var filters []string
	add := func(verDir string) {
		if !encryptedSpecOnDisk(verDir) {
			return
		}
		rel, err := filepath.Rel(src, filepath.Join(verDir, "container_spec.json"))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		filters = append(filters, "--exclude", "/"+filepath.ToSlash(rel))
	}
	if _, err := os.Stat(filepath.Join(src, "manifest.json")); err == nil {
		add(src)
		return filters
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return nil
	}
	sawVersion := false
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		child := filepath.Join(src, e.Name())
		if _, err := os.Stat(filepath.Join(child, "manifest.json")); err == nil {
			sawVersion = true
			add(child)
		}
	}
	if sawVersion {
		return filters
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		vers, err := os.ReadDir(filepath.Join(src, e.Name()))
		if err != nil {
			continue
		}
		for _, v := range vers {
			if !v.IsDir() {
				continue
			}
			verDir := filepath.Join(src, e.Name(), v.Name())
			if _, err := os.Stat(filepath.Join(verDir, "manifest.json")); err == nil {
				add(verDir)
			}
		}
	}
	return filters
}

// encryptedSpecOnDisk reports whether this version's plaintext spec must stay off the cloud.
// When the .enc sibling exists the plaintext is deleted. An older encrypted backup that only has
// the plaintext spec is excluded from upload but the local file is kept (restore still hashes it).
func encryptedSpecOnDisk(verDir string) bool {
	plain := filepath.Join(verDir, "container_spec.json")
	enc := plain + ".enc"
	if fi, err := os.Lstat(enc); err == nil && fi.Mode().IsRegular() {
		_ = os.Remove(plain)
		return true
	}
	m, err := readManifest(filepath.Join(verDir, "manifest.json"))
	return err == nil && truthy(m["encrypted"])
}

// tempExcludes: temporary files of restore / verify are never uploaded.
var tempExcludes = []string{"--exclude", "decrypted_temp.*", "--exclude", "decompressed_temp.tar",
	"--exclude", ".verify_dec*", "--exclude", "extract_tmp/**", "--exclude", "*.tmp"}

// bwlimit is one "--bwlimit=..." argument (the value was checked by a regex: no flag can be injected).
func bwlimit(st settings.S) []string {
	bw := strings.TrimSpace(st.Str("rclone_bwlimit"))
	if bw == "" || strings.EqualFold(bw, "off") {
		return nil
	}
	return []string{"--bwlimit=" + bw}
}

// rcloneTask runs rclone for a task: cancel -> CancelError.
func (e *Engine) rcloneTask(run *Run, timeout time.Duration, args ...string) (rclone.Result, error) {
	if err := run.check(cancelMsg); err != nil {
		return rclone.Result{}, err
	}
	res, err := e.Rclone.Run(run.Ctx, timeout, args...)
	if err != nil && run.Cancelled() {
		return res, &CancelError{cancelMsg}
	}
	return res, err
}

// SyncToCloud uploads ALL, one app, or one version (ver != "") to the primary remote and the mirror.
func (e *Engine) SyncToCloud(run *Run, app, ver string, progress bool) (bool, string) {
	st, err := e.Settings.Load()
	if err != nil {
		return false, err.Error()
	}
	remote := st.Remote()
	if remote == "" {
		return false, "Chưa nhập đường dẫn Rclone Remote"
	}
	if !e.Rclone.Configured() {
		msg := "Chưa có cấu hình rclone.conf"
		e.Settings.Update(func(s settings.S) { s["last_cloud_error"] = msg })
		return false, msg
	}
	label := "Tất cả ứng dụng"
	if app != "ALL" {
		label = app
		if ver != "" {
			label = fmt.Sprintf("%s (%s)", app, ver)
		}
	}
	upd := func(active bool, title, detail string, p int, status string) {
		if progress {
			run.Update(active, "cloud_sync", title, detail, p, status)
		}
	}
	upd(true, fmt.Sprintf("Đang đẩy lên Cloud (%s)...", label), "Đồng bộ tới "+remote, 35, "running")
	var src, dst string
	switch {
	case app == "ALL":
		src, dst = e.appsDir(), remote+"/apps"
	case ver != "":
		src, dst = e.verDir(app, ver), remote+"/apps/"+app+"/"+ver
		if _, err := os.Stat(src); err != nil {
			return false, fmt.Sprintf("Không tìm thấy phiên bản %s trên SSD", ver)
		}
	default:
		src, dst = filepath.Join(e.appsDir(), app), remote+"/apps/"+app
		if _, err := os.Stat(src); err != nil {
			msg := fmt.Sprintf("Ứng dụng [%s] chưa có bản sao lưu nào trên ổ SSD!", app)
			upd(false, "Không có dữ liệu", msg, 100, "error")
			return false, msg
		}
	}
	cp := func(d string) (rclone.Result, error) {
		args := append([]string{"copy", src, d, "--transfers", "4", "--checkers", "8", "--contimeout", "15s",
			"--timeout", "60s", "--exclude", "cloud_index_cache.json"}, tempExcludes...)
		args = append(args, plaintextSpecExcludes(src)...)
		return e.rcloneTask(run, time.Hour, append(args, bwlimit(st)...)...)
	}
	fail := func(err error) (bool, string) {
		if isCancel(err) {
			upd(false, "Đã hủy đồng bộ Cloud", err.Error(), 100, "cancelled")
			return false, err.Error()
		}
		e.Settings.Update(func(s settings.S) { s["last_cloud_error"] = err.Error() })
		upd(false, "Lỗi đồng bộ Cloud", err.Error(), 100, "error")
		return false, err.Error()
	}
	res, err := cp(dst)
	if err != nil {
		return fail(err)
	}
	// mirror (second copy): an error there is only a warning
	mirrorErr, mirrorDone := any(nil), false
	if mirror := strings.TrimRight(strings.TrimSpace(st.Str("rclone_remote_2")), "/"); res.Code == 0 && mirror != "" && mirror != remote {
		upd(true, fmt.Sprintf("Đang sao chép sang Cloud phụ (%s)...", label), "Đồng bộ tới "+mirror, 70, "running")
		r2, err := cp(mirror + dst[len(remote):])
		if err != nil && isCancel(err) {
			return fail(err)
		}
		mirrorDone = true
		if err != nil || r2.Code != 0 {
			msg := strings.TrimSpace(r2.Stderr)
			if err != nil {
				msg = err.Error()
			}
			if msg == "" {
				msg = "Lỗi rclone"
			}
			mirrorErr = cut(msg, 500)
		}
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = "Lỗi rclone"
		}
		e.Settings.Update(func(s settings.S) { s["last_cloud_error"] = msg })
		upd(false, "Lỗi đồng bộ Cloud", msg, 100, "error")
		return false, msg
	}
	upd(true, "Đang cập nhật danh mục Cloud...", "Lưu trạng thái đồng bộ...", 85, "running")
	cache := e.loadCloudCache()
	addDir := func(appDir string) {
		vers, _ := os.ReadDir(appDir)
		for _, v := range vers {
			if m, err := readManifest(filepath.Join(appDir, v.Name(), "manifest.json")); err == nil {
				cache[filepath.Base(appDir)+"/"+v.Name()] = m
			}
		}
	}
	switch {
	case ver != "" && app != "ALL":
		if m, err := readManifest(filepath.Join(e.verDir(app, ver), "manifest.json")); err == nil {
			cache[app+"/"+ver] = m
		}
	case app != "ALL":
		addDir(filepath.Join(e.appsDir(), app))
	default:
		apps, _ := os.ReadDir(e.appsDir())
		for _, a := range apps {
			if a.IsDir() {
				addDir(filepath.Join(e.appsDir(), a.Name()))
			}
		}
	}
	e.saveCloudCache(cache)
	e.Settings.Update(func(s settings.S) {
		s["last_cloud_sync"] = nowStr()
		s["last_cloud_error"] = nil
		if mirrorDone {
			s["last_cloud_error_2"] = mirrorErr
		}
	})
	upd(false, "Đẩy lên Cloud hoàn tất!", fmt.Sprintf("Đã đồng bộ [%s] lên %s", label, remote), 100, "completed")
	return true, fmt.Sprintf("Đã đồng bộ [%s] lên %s thành công!", label, remote)
}

// CloudSyncJob: "Push to Cloud" button.
func (e *Engine) CloudSyncJob(run *Run, app string) {
	defer run.Finish()
	started := time.Now()
	ok, msg := e.SyncToCloud(run, app, "", true)
	status := "success"
	if !ok {
		status = "error"
		if run.State().Status == "cancelled" {
			status = "cancelled"
		}
	}
	e.Hist.Add("cloud_sync", status, fmt.Sprintf("Đẩy lên Cloud (%s)", allOr(app)), started, msg, "manual", nil, 0)
	if status == "error" {
		e.notifyEvent("error", "backup_fail", "Cloud: "+cut(msg, 300), "cloud_sync", nil)
	}
}

func allOr(app string) string {
	if app == "ALL" {
		return "tất cả"
	}
	return app
}

// CloudPullJob downloads ALL or one app from the primary remote to the SSD.
func (e *Engine) CloudPullJob(run *Run, app string) {
	defer run.Finish()
	started := time.Now()
	st, err := e.Settings.Load()
	if err != nil {
		run.Update(false, "cloud_pull", "Lỗi tải từ Cloud", err.Error(), 100, "error")
		e.Hist.Add("cloud_pull", "error", fmt.Sprintf("Tải từ Cloud (%s)", allOr(app)), started, err.Error(), "manual", nil, 0)
		return
	}
	remote := st.Remote()
	label := "Tất cả ứng dụng"
	if app != "ALL" {
		label = app
	}
	func() {
		run.Update(true, "cloud_pull", fmt.Sprintf("Đang tải từ Cloud (%s)...", label), "Kéo dữ liệu từ "+remote, 30, "running")
		src, dst := remote+"/apps", e.appsDir()
		if app != "ALL" {
			src, dst = remote+"/apps/"+app, filepath.Join(e.appsDir(), app)
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			run.Update(false, "cloud_pull", "Lỗi tải từ Cloud", err.Error(), 100, "error")
			return
		}
		res, err := e.rcloneTask(run, time.Hour, append([]string{"copy", src, dst, "--transfers", "4"}, bwlimit(st)...)...)
		switch {
		case err != nil && isCancel(err):
			run.Update(false, "cloud_pull", "Đã hủy tải từ Cloud", err.Error(), 100, "cancelled")
		case err != nil:
			run.Update(false, "cloud_pull", "Lỗi tải từ Cloud", err.Error(), 100, "error")
		case res.Code != 0:
			msg := strings.TrimSpace(res.Stderr)
			if msg == "" {
				msg = "Không tìm thấy dữ liệu trên Cloud"
			}
			run.Update(false, "cloud_pull", "Lỗi tải từ Cloud", msg, 100, "error")
		default:
			run.Update(true, "cloud_pull", "Đang cập nhật danh mục...", "Quét các gói vừa tải về...", 85, "running")
			e.RefreshCloudCache(run.Ctx)
			e.InvalidateSizes()
			run.Update(false, "cloud_pull", "Tải từ Cloud hoàn tất!", fmt.Sprintf("Đã tải [%s] về SSD thành công", label), 100, "completed")
		}
	}()
	s := run.State()
	status := map[string]string{"completed": "success", "cancelled": "cancelled"}[s.Status]
	if status == "" {
		status = "error"
	}
	e.Hist.Add("cloud_pull", status, fmt.Sprintf("Tải từ Cloud (%s)", allOr(app)), started, s.Detail, "manual", nil, 0)
}

// purgeCloud removes a folder on a remote (two tries; "directory not found" is success).
func (e *Engine) purgeCloud(target string) error {
	var last error
	for i := 0; i < 2; i++ {
		res, err := e.Rclone.Run(context.Background(), 60*time.Second, "purge", target, "--contimeout", "15s", "--timeout", "45s")
		if err == nil && (res.Code == 0 || strings.Contains(strings.ToLower(res.Stderr), "directory not found")) {
			return nil
		}
		if err != nil {
			last = err
		} else {
			msg := strings.TrimSpace(res.Stderr)
			if msg == "" {
				msg = "cloud purge failed"
			}
			last = fmt.Errorf("%s", msg)
		}
		if i == 0 {
			time.Sleep(time.Second)
		}
	}
	if last == nil {
		last = fmt.Errorf("cloud purge failed")
	}
	return last
}

// DeleteBackup removes one version (or ALL of an app) from ssd, cloud or both.
// Cloud that is not configured is a no-op success. Both sides ok → deleted / deleted_all.
// One side ok and the other failed → half_deleted. Every requested side failed → delete_failed.
// The cloud purge runs in this call (ALL is not fired in the background).
func (e *Engine) DeleteBackup(app, ver, target string) string {
	st, err := e.Settings.Load()
	if err != nil {
		st = nil
	}
	appDir := filepath.Join(e.appsDir(), app)
	cloudConfigured := st != nil && st.Remote() != "" && len(e.Rclone.Remotes()) > 0
	defer e.InvalidateSizes()
	wantSSD := target == "ssd" || target == "both"
	wantCloud := target == "cloud" || target == "both"
	ssdOK, cloudOK := true, true
	if ver == "ALL" {
		if wantSSD {
			if err := os.RemoveAll(appDir); err != nil {
				ssdOK = false
			}
		}
		if wantCloud {
			cache := e.loadCloudCache()
			for k := range cache {
				if strings.HasPrefix(k, app+"/") {
					delete(cache, k)
				}
			}
			e.saveCloudCache(cache)
			if cloudConfigured {
				for _, r := range st.Remotes() {
					if err := e.purgeCloud(r + "/apps/" + app); err != nil {
						cloudOK = false
					}
				}
			}
		}
		return deleteResult(wantSSD, wantCloud, ssdOK, cloudOK, true)
	}
	if wantSSD {
		p := filepath.Join(appDir, ver)
		if _, err := os.Stat(p); err == nil {
			if err := os.RemoveAll(p); err != nil {
				ssdOK = false
			} else if left, rerr := os.ReadDir(appDir); rerr == nil && len(left) == 0 {
				if err := os.RemoveAll(appDir); err != nil {
					ssdOK = false
				}
			} else if rerr != nil {
				ssdOK = false
			}
		} else if !os.IsNotExist(err) {
			ssdOK = false
		}
	}
	if wantCloud {
		cache := e.loadCloudCache()
		delete(cache, app+"/"+ver)
		e.saveCloudCache(cache)
		if cloudConfigured {
			for _, r := range st.Remotes() {
				if err := e.purgeCloud(r + "/apps/" + app + "/" + ver); err != nil {
					cloudOK = false
				}
			}
		}
	}
	return deleteResult(wantSSD, wantCloud, ssdOK, cloudOK, false)
}

func deleteResult(wantSSD, wantCloud, ssdOK, cloudOK, all bool) string {
	ssdFail := wantSSD && !ssdOK
	cloudFail := wantCloud && !cloudOK
	switch {
	case !ssdFail && !cloudFail && all:
		return "deleted_all"
	case !ssdFail && !cloudFail:
		return "deleted"
	case ssdFail && cloudFail:
		return "delete_failed"
	case wantSSD && wantCloud:
		return "half_deleted"
	default:
		return "delete_failed"
	}
}

// CloudApps lists the app folders on the primary remote (or the cache when it cannot be listed).
func (e *Engine) CloudApps(ctx context.Context) []string {
	out := []string{}
	st, err := e.Settings.Load()
	if err != nil {
		return out
	}
	remote := st.Remote()
	if remote == "" || len(e.Rclone.Remotes()) == 0 {
		return out
	}
	res, err := e.Rclone.Run(ctx, 15*time.Second, "lsf", remote+"/apps", "--dirs-only")
	if err == nil && res.Code == 0 {
		set := map[string]bool{}
		for _, l := range rclone.Lines(res.Stdout) {
			if a := strings.TrimRight(l, "/"); safety.IsSafeName(a) {
				set[a] = true
			}
		}
		return sortedKeys(set)
	}
	set := map[string]bool{}
	for _, v := range e.loadCloudCache() {
		if a := str(v, "app_name"); safety.IsSafeName(a) {
			set[a] = true
		}
	}
	return sortedKeys(set)
}

// CloudTest lists the remote folder and asks for the quota (rclone about; not every backend has it).
func (e *Engine) CloudTest(ctx context.Context, which int) (map[string]any, error) {
	st, err := e.Settings.Load()
	if err != nil {
		return nil, err
	}
	key := "rclone_remote"
	if which != 1 {
		key = "rclone_remote_2"
	}
	remote := strings.TrimRight(strings.TrimSpace(st.Str(key)), "/")
	if remote == "" {
		return nil, userErr(400, "no_remote")
	}
	if len(e.Rclone.Remotes()) == 0 {
		return nil, userErr(400, "no_rclone_conf")
	}
	t0 := time.Now()
	res, err := e.Rclone.Run(ctx, 45*time.Second, "lsf", remote, "--max-depth", "1", "--contimeout", "15s", "--timeout", "30s")
	if err != nil {
		return map[string]any{"ok": false, "error": cut(err.Error(), 300)}, nil
	}
	if res.Code != 0 && !strings.Contains(strings.ToLower(res.Stderr), "directory not found") {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = "rclone error"
		}
		return map[string]any{"ok": false, "error": cutEnd(msg, 300)}, nil
	}
	out := map[string]any{"ok": true, "ms": time.Since(t0).Milliseconds(), "remote": remote, "about": nil}
	ab, err := e.Rclone.Run(ctx, 30*time.Second, "about", strings.SplitN(remote, ":", 2)[0]+":", "--json")
	if err == nil && ab.Code == 0 {
		var data map[string]any
		if json.Unmarshal([]byte(ab.Stdout), &data) == nil {
			about := map[string]any{}
			for _, k := range []string{"total", "used", "free", "trashed"} {
				if v, ok := data[k].(float64); ok {
					about[k] = v
				}
			}
			out["about"] = about
		}
	}
	return out, nil
}
