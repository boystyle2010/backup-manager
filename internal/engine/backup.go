package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/docker"
)

// mountSize adds up a mount like the archive would (without ignored / excluded files and what lies in
// a bound); stops above limit.
func (e *Engine) mountSize(p string, limit int64, excludes []string, at map[string]bool) (bool, int64) {
	fi, err := os.Stat(p)
	if err != nil {
		return true, 0
	}
	if !fi.IsDir() {
		return fi.Size() <= limit, fi.Size()
	}
	br := strings.TrimRight(e.Cfg.BackupRoot, "/")
	var total int64
	over := errors.New("over")
	err = filepath.WalkDir(p, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(p, full)
		if d.IsDir() {
			if full != p && (strings.TrimRight(full, "/") == br || isExcludedDir(d.Name()) || at[rel] || PathExcluded(rel, excludes)) {
				return filepath.SkipDir
			}
			return nil
		}
		if at[rel] || isIgnoredFile(d.Name()) || PathExcluded(rel, excludes) || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
			if total > limit {
				return over
			}
		}
		return nil
	})
	return err == nil, total
}

func (e *Engine) runHook(ctx context.Context, id, cmd, label string) error {
	ct, err := e.Docker.Inspect(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: %v", label, err)
	}
	if ct.Status() != "running" {
		return fmt.Errorf("%s: container không chạy nên không thể chạy lệnh", label)
	}
	hctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	code, out, err := e.Docker.Exec(hctx, id, []string{"sh", "-c", cmd})
	if ctx.Err() != nil {
		return &CancelError{cancelMsg}
	}
	if hctx.Err() != nil {
		return fmt.Errorf("%s: quá 15 phút chưa xong", label)
	}
	if err != nil {
		return fmt.Errorf("%s: %v", label, err)
	}
	if code != 0 {
		return fmt.Errorf("%s lỗi (exit %d): %s", label, code, cutEnd(out, 300))
	}
	return nil
}

// haClean removes Home Assistant junk before its backup (ha_auto_clean).
func haClean() {
	cfg := filepath.Join(AppDataDir, "homeassistant", "config")
	b, err := boundsOf(cfg, nil)
	if err != nil {
		return
	}
	_ = filepath.WalkDir(cfg, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		n := d.Name()
		if rel, _ := filepath.Rel(cfg, p); b.at[rel] { // another disk or share
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && n == "__pycache__" {
			removeTree(p)
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Type().IsRegular() && (strings.Contains(n, "sync-conflict") || strings.HasSuffix(n, ".log.1") ||
			strings.HasSuffix(n, ".log.fault") || n == "OZW_Log.txt") {
			os.Remove(p)
		}
		return nil
	})
}

// BackupApp backs up one app. manage = this is a single-app task (it owns the progress bar).
func (e *Engine) BackupApp(run *Run, app string, manage bool) (manifest map[string]any, err error) {
	if e.Signer.Damaged() {
		return nil, errKeysDamaged()
	}
	if e.isSelf(app) {
		return nil, userErr(400, "Không sao lưu chính Backup Manager")
	}
	st, err := e.Settings.Load()
	if err != nil {
		return nil, err
	}
	// Encryption on with an empty password must fail before any version directory, stop or hook.
	// Not a SkipError: the batch must not treat it as "too big, continue quietly".
	if st.Bool("encryption_enabled") && strings.TrimSpace(st.Str("encryption_password")) == "" {
		return nil, userErr(400, "Mã hoá đang bật nhưng mật khẩu trống. Đã từ chối trước khi tạo bản sao lưu.")
	}
	if err := run.check("Đã hủy tiến trình sao lưu"); err != nil {
		return nil, err
	}
	ctx := run.Ctx
	ct, err := e.Docker.Inspect(ctx, app)
	if errors.Is(err, docker.ErrNotFound) {
		return nil, userErr(404, "Không tìm thấy container %s", app)
	}
	if err != nil {
		return nil, err
	}
	cfg := e.AppConfig(app)
	maxGB := st.Float("max_app_size_gb", 10)
	minFreeGB := st.Float("min_free_ssd_gb", 5)
	limit := int64(maxGB * gib)
	minFree := int64(minFreeGB * gib)
	upd := func(title, detail string, p int) {
		if manage {
			run.Update(true, "backup", title, detail, p, "running")
		}
	}

	e.cleanIncomplete(app)
	if freeGB := roundN(float64(e.freeBytes())/gib, 2); freeGB < minFreeGB {
		return nil, &SkipError{fmt.Sprintf("Ổ SSD chỉ còn trống %s GB (dưới mức bảo vệ tối thiểu %s GB)", pyFloat(freeGB), pyFloat(minFreeGB))}
	}
	upd("Đang kiểm tra dung lượng "+app+"...", "Đo kích thước AppData & kiểm tra giới hạn SSD", 10)
	mounts := ct.Mounts()
	aliases := composeAliases(ct.Labels())
	excludes := excludesFor(app, ct.Image(), cfg.Excludes)
	own := sourcesOf(mounts, func(s string) bool { return e.ShouldBackupMount(s, app, aliases) })
	foreign, err := e.foreignMounts(ctx, app, own)
	if err != nil {
		return nil, err
	}
	var est int64
	for _, m := range mounts {
		if !e.ShouldBackupMount(m.Source, app, aliases) {
			continue
		}
		if _, err := os.Stat(m.Source); err != nil {
			continue
		}
		b, err := boundsOf(m.Source, foreign)
		if err != nil {
			return nil, err
		}
		ok, sz := e.mountSize(m.Source, limit-est, excludes, b.at)
		est += sz
		if !ok || est > limit {
			return nil, &SkipError{fmt.Sprintf("Phình quá mức cho phép (nặng hơn %s GB / giới hạn %s GB)",
				pyFloat(roundN(float64(est)/gib, 2)), pyFloat(maxGB))}
		}
		if int64(e.freeBytes())-est < minFree {
			return nil, &SkipError{fmt.Sprintf("Dữ liệu quá lớn so với dung lượng SSD còn trống (giữ tối thiểu %s GB)", pyFloat(minFreeGB))}
		}
	}

	ver, now, err := e.newVersion(ctx, app, st)
	if err != nil {
		return nil, err
	}
	target := e.verDir(app, ver) // ours alone: the clean-up below may delete it
	mark := filepath.Join(target, incompleteMark)
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		os.RemoveAll(target)
		return nil, err
	}
	stoppedByUs := false
	defer func() {
		if stoppedByUs {
			if serr := e.Docker.Start(context.Background(), ct.ID()); serr != nil {
				logf("[backup] could not restart %s: %v", app, serr)
			}
		}
		if err != nil {
			os.RemoveAll(target)
			e.InvalidateSizes()
			var skip *SkipError
			switch {
			case errors.As(err, &skip):
				if manage {
					run.Update(false, "backup", "Đã bỏ qua "+app, err.Error(), 100, "error")
				}
			case isCancel(err):
				if manage {
					run.Update(false, "backup", "Đã hủy sao lưu", "Đã dọn dẹp file tạm của "+app, 100, "cancelled")
				}
			case isNoSpace(err):
				msg := fmt.Sprintf("Ổ SSD bị đầy khi đang nén [%s]. Đã xóa file tạm để giải phóng bộ nhớ!", app)
				if manage {
					run.Update(false, "backup", "Tràn bộ nhớ SSD", msg, 100, "error")
				}
				err = &SkipError{msg}
			}
		}
	}()

	if cfg.PreCmd != "" {
		upd("Đang chạy lệnh trước sao lưu ("+app+")...", cut(cfg.PreCmd, 80), 15)
		if err := e.runHook(ctx, ct.ID(), cfg.PreCmd, "pre_cmd"); err != nil {
			return nil, err
		}
	}
	if cfg.StopDuringBackup {
		if cur, ierr := e.Docker.Inspect(ctx, ct.ID()); ierr == nil && cur.Status() == "running" {
			upd("Đang tạm dừng "+app+"...", "Dừng container để dữ liệu nhất quán", 18)
			if err := e.Docker.Stop(ctx, ct.ID(), 30); err != nil {
				return nil, err
			}
			stoppedByUs = true
		}
	}
	upd("Đang sao lưu "+app+"...", "Trích xuất cấu hình container_spec.json", 20)
	specFile := filepath.Join(target, "container_spec.json")
	// container_spec holds environment variables (passwords, tokens): root only (0600)
	if err := writeJSON(specFile, map[string]any(ct)); err != nil {
		return nil, err
	}
	useZstd := st.Str("compression") == "zstd"
	archive := filepath.Join(target, "appdata.tar.gz")
	if useZstd {
		archive = filepath.Join(target, "appdata.tar.zst")
	}
	upd("Đang nén dữ liệu "+app+"...", "Đang đóng gói các thư mục AppData", 45)
	if app == "homeassistant" && (st["ha_auto_clean"] == nil || st.Bool("ha_auto_clean")) {
		haClean()
	}
	backedUp, left, err := e.writeArchive(run, archive, useZstd, specFile, mounts, app, aliases, excludes, foreign, limit, minFree, maxGB, minFreeGB)
	if err != nil {
		return nil, err
	}
	if stoppedByUs {
		if err := e.Docker.Start(ctx, ct.ID()); err != nil {
			return nil, err
		}
		stoppedByUs = false
	}
	if cfg.PostCmd != "" {
		upd("Đang chạy lệnh sau sao lưu ("+app+")...", cut(cfg.PostCmd, 80), 62)
		if err := e.runHook(ctx, ct.ID(), cfg.PostCmd, "post_cmd"); err != nil {
			return nil, err
		}
	}

	final, encrypted := archive, false
	password := st.Str("encryption_password")
	if st.Bool("encryption_enabled") {
		upd("Đang mã hóa "+app+"...", "Mã hóa AES-256-GCM", 65)
		final = archive + ".enc"
		if err := encryptFile(archive, final, password, func() error { return run.check(cancelMsg) }); err != nil {
			if isCancel(err) {
				return nil, err
			}
			// never fall back to an unencrypted archive when encryption is on (it would go to the Cloud)
			return nil, fmt.Errorf("Mã hóa thất bại, đã hủy bản sao lưu: %s", cut(err.Error(), 200))
		}
		os.Remove(archive)
		encrypted = true
	}
	sum, err := sha256File(final, func() error { return run.check("Đã hủy tiến trình") })
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(final)
	if err != nil {
		return nil, err
	}
	rawMB := float64(fi.Size()) / (1 << 20)
	sizeMB := 0.0
	if rawMB >= 0.01 {
		sizeMB = roundN(rawMB, 2)
	} else if rawMB > 0 {
		sizeMB = 0.01
	}
	// New encrypted backups: spec_sha256 is the ciphertext of container_spec.json.enc, and the
	// plaintext sibling is removed before any sync. Older encrypted backups keep a plaintext spec
	// (their spec_sha256 is that file) and are left on disk.
	specHashFile := specFile
	if encrypted {
		encSpec := specFile + ".enc"
		if err := encryptFile(specFile, encSpec, password, func() error { return run.check(cancelMsg) }); err != nil {
			if isCancel(err) {
				return nil, err
			}
			return nil, fmt.Errorf("Mã hóa container_spec thất bại, đã hủy bản sao lưu: %s", cut(err.Error(), 200))
		}
		if err := os.Remove(specFile); err != nil {
			return nil, err
		}
		specHashFile = encSpec
	}
	specSum, err := sha256File(specHashFile, nil)
	if err != nil {
		return nil, err
	}
	compression, encName := "gzip", ""
	if useZstd {
		compression = "zstd"
	}
	if encrypted {
		encName = "aes-256-gcm"
	}
	manifest = map[string]any{
		"app_name": app, "version_id": ver, "timestamp_str": now.Format("2006-01-02 15:04:05"),
		"image": ct.Image(), "archive_file": filepath.Base(final), "encrypted": encrypted, "encryption": encName,
		"compression": compression, "sha256": sum, "spec_sha256": specSum, "size_mb": sizeMB,
		"mounts_map": backedUp, "synced_cloud": false,
	}
	if left = notOwn(left, own); len(left) > 0 {
		logf("[backup] %s: not packed, mounted there from elsewhere or by another app: %s", app, strings.Join(left, ", "))
		manifest["skipped_mounts"] = left
	}
	// HMAC signature: a manifest / container_spec changed on the Cloud is refused at restore
	if manifest["sig"] = e.Signer.Sign(manifest); manifest["sig"] == "" {
		return nil, errKeysDamaged()
	}
	mfPath := filepath.Join(target, "manifest.json")
	// last file of the version, written atomically: from here on it is complete
	if err := writeJSON(mfPath, manifest); err != nil {
		return nil, err
	}
	os.Remove(mark)

	if mode := st.Str("backup_mode"); mode == "cloud" || mode == "local_cloud" {
		upd("Đang tải "+app+" lên Cloud...", fmt.Sprintf("Đồng bộ gói %s MB lên Cloud", pyFloat(sizeMB)), 80)
		ok, _ := e.SyncToCloud(run, app, ver, false)
		if err := run.check("Đã hủy khi đang tải lên Cloud"); err != nil {
			return nil, err
		}
		manifest["synced_cloud"] = ok
		if _, serr := os.Stat(mfPath); ok && serr == nil {
			_ = writeJSON(mfPath, manifest)
			cache := e.loadCloudCache()
			cache[app+"/"+ver] = manifest
			e.saveCloudCache(cache)
			// re-upload the manifest marked synced_cloud=true: best effort, the archive is already there
			for _, remote := range st.Remotes() {
				args := append([]string{"copyto", mfPath, remote + "/apps/" + app + "/" + ver + "/manifest.json",
					"--contimeout", "15s", "--timeout", "60s", "--retries", "3", "--low-level-retries", "5"}, bwlimit(st)...)
				res, rerr := e.Rclone.Run(ctx, 180*time.Second, args...)
				if rerr != nil || res.Code != 0 {
					logf("[backup] manifest upload for %s/%s to %s failed: %s", app, ver, remote, cut(strings.TrimSpace(res.Stderr), 300))
				}
			}
		}
		if ok && mode == "cloud" {
			os.RemoveAll(target)
		}
	}
	upd("Đang dọn bản cũ ("+app+")...", "Áp dụng chính sách Retention trên SSD & Cloud", 92)
	e.ApplyRetention(ctx, app, st)
	e.InvalidateSizes()
	if manage {
		run.Update(false, "backup", "Hoàn tất sao lưu "+app+"!", fmt.Sprintf("Phiên bản %s (%s MB)", ver, pyFloat(sizeMB))+leftNote(left), 100, "completed")
	}
	return manifest, nil
}

func (e *Engine) writeArchive(run *Run, archive string, useZstd bool, specFile string, mounts []docker.Mount, app string,
	aliases, excludes, foreign []string, limit, minFree int64, maxGB, minFreeGB float64) (backedUp []any, left []string, err error) {
	w, err := newArchiveWriter(archive, useZstd)
	if err != nil {
		return nil, nil, err
	}
	var seen, files int64
	var entries int
	ts := &tarSource{tw: w.tw, excludes: excludes, skipDir: strings.TrimRight(e.Cfg.BackupRoot, "/"),
		check: func() error { return run.check("Đã hủy tiến trình sao lưu") },
		onEntry: func(size int64) error {
			if err := run.check("Đã hủy tiến trình sao lưu"); err != nil {
				return err
			}
			if err := checkExtractBudget(&entries, &seen, size); err != nil {
				// restore refuses such an archive: do not make a backup that cannot be restored
				return &SkipError{fmt.Sprintf("Quá %d mục (file, thư mục) hoặc quá 16 TiB: bản này sẽ không khôi phục được nên không sao lưu", extractMaxEntries)}
			}
			files++
			if seen > limit {
				return &SkipError{fmt.Sprintf("Phát sinh file vượt ngưỡng %s GB khi đang nén (Đã tự động hủy & xóa file tạm)", pyFloat(maxGB))}
			}
			if files%150 == 0 && int64(e.freeBytes()) < minFree {
				return &SkipError{fmt.Sprintf("Ổ SSD chạm ngưỡng đầy dưới %s GB khi đang nén (Đã ngắt khẩn cấp)", pyFloat(minFreeGB))}
			}
			return nil
		}}
	backedUp = []any{}
	fail := func(err error) ([]any, []string, error) {
		w.abort()
		return nil, nil, err
	}
	if err := ts.add(specFile, "container_spec.json"); err != nil {
		return fail(err)
	}
	for idx, m := range mounts {
		if err := run.check("Đã hủy tiến trình sao lưu"); err != nil {
			return fail(err)
		}
		if !e.ShouldBackupMount(m.Source, app, aliases) {
			continue
		}
		if _, err := os.Stat(m.Source); err != nil {
			continue
		}
		b, err := boundsOf(m.Source, foreign) // again: the size check was a while ago
		if err != nil {
			return fail(err)
		}
		ts.at = b.at
		for _, p := range b.paths(m.Source) {
			if rel, _ := filepath.Rel(m.Source, p); !PathExcluded(rel, excludes) {
				left = append(left, p)
			}
		}
		arc := fmt.Sprintf("mount_%d", idx)
		if err := ts.addTree(m.Source, arc); err != nil {
			return fail(err)
		}
		backedUp = append(backedUp, map[string]any{"arcname": arc, "source": m.Source, "destination": m.Destination, "type": m.Type})
	}
	if err := w.Close(); err != nil {
		return nil, nil, err
	}
	return backedUp, left, nil
}

// leftNote tells the user what a backup does not hold.
func leftNote(left []string) string {
	if len(left) == 0 {
		return ""
	}
	return ". Không gồm thư mục được gắn (mount) riêng hoặc của app khác: " + shorten(left)
}
