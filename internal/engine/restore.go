package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/crypt"
	"github.com/boystyle2010/backup-manager/internal/docker"
	"github.com/boystyle2010/backup-manager/internal/safety"
)

// ErrUnverified: an unsigned (older) backup needs the user's confirmation (HTTP 409).
var errUnverified = &UserError{409, "Bản sao lưu này chưa có chữ ký xác thực (tạo bởi phiên bản cũ). Hãy xác nhận để khôi phục."}

// RestoreRequest of POST /api/restore.
type RestoreRequest struct {
	App, Version, Source      string
	Recreate, AllowUnverified bool
	// AllowMissing: go on although a mounted file is not in the archive (the live file stays).
	AllowMissing bool
}

// Restore puts one snapshot back. Returns the success message or an error (UserError for the user).
func (e *Engine) Restore(run *Run, req RestoreRequest) (msg string, err error) {
	app, ver := req.App, req.Version
	ctx := run.Ctx
	verDir := e.verDir(app, ver)
	var stopped string // container we stopped: started again whatever happens
	defer func() {
		if stopped != "" {
			if serr := e.Docker.Start(context.Background(), stopped); serr != nil {
				logf("[restore] could not restart %s: %v", app, serr)
			} else {
				logf("[restore] restarted %s after a failed restore", app)
			}
		}
		if err == nil {
			return
		}
		var ue *UserError
		switch {
		case errors.As(err, &ue) && ue.Status == 409:
			run.Update(false, "restore", "Cần xác nhận khôi phục", ue.Msg, 100, "needs_confirm")
		case isCancel(err):
			run.Update(false, "restore", "Đã hủy khôi phục", err.Error(), 100, "cancelled")
			err = &UserError{400, err.Error()}
		case errors.As(err, &ue):
			run.Update(false, "restore", "Lỗi khôi phục", ue.Msg, 100, "error")
		default:
			run.Update(false, "restore", "Lỗi khôi phục", err.Error(), 100, "error")
			err = &UserError{400, fmt.Sprintf("Lỗi khi khôi phục %s: %s", app, err.Error())}
		}
	}()

	if e.isSelf(app) {
		return "", userErr(400, "Không khôi phục chính Backup Manager")
	}
	if e.Signer.Damaged() {
		return "", errKeysDamaged()
	}
	st, err := e.Settings.Load()
	if err != nil {
		return "", err
	}
	mfPath := filepath.Join(verDir, "manifest.json")
	if _, serr := os.Stat(mfPath); req.Source == "cloud" || serr != nil {
		remotes := st.Remotes()
		if len(remotes) == 0 {
			return "", userErr(400, "Chưa cấu hình Rclone Remote để tải từ Cloud")
		}
		if err := os.MkdirAll(verDir, 0o700); err != nil {
			return "", err
		}
		lastErr, ok := "", false
		for i, r := range remotes {
			label := "Cloud"
			if i > 0 {
				label = "Cloud phụ"
			}
			run.Update(true, "restore", fmt.Sprintf("Đang tải [%s] từ %s...", app, label), "Tải phiên bản "+ver+" về SSD", 25, "running")
			res, err := e.rcloneTask(run, time.Hour, append([]string{"copy", r + "/apps/" + app + "/" + ver, verDir, "--transfers", "4"}, bwlimit(st)...)...)
			if err != nil {
				if isCancel(err) {
					return "", err
				}
				lastErr = err.Error()
				continue
			}
			lastErr = res.Stderr
			if _, serr := os.Stat(mfPath); res.Code == 0 && serr == nil {
				ok = true
				break
			}
		}
		if !ok {
			return "", userErr(400, "Không thể tải từ Cloud: %s", strings.TrimSpace(lastErr))
		}
	}
	if _, err := os.Stat(mfPath); err != nil {
		return "", userErr(404, "Không tìm thấy gói backup trên cả SSD và Cloud")
	}
	manifest, err := readManifest(mfPath)
	if err != nil {
		return "", err
	}
	if err := safety.CheckManifestShape(manifest, app, ver); err != nil {
		return "", userErr(400, "Gói sao lưu không hợp lệ: %s", err.Error())
	}
	archive := filepath.Join(verDir, str(manifest, "archive_file"))
	if _, err := os.Stat(archive); err != nil {
		return "", userErr(404, "File dữ liệu nén không tồn tại")
	}
	verified := false
	pwd := st.Str("encryption_password")
	// origin check: a signed manifest must verify and match its spec (see findSignedSpec). An unsigned
	// backup only with the user's confirmation.
	var rawSpec []byte
	if _, signed := manifest["sig"].(string); signed {
		if !e.Signer.Verify(manifest) {
			return "", errBadSignature()
		}
		var encPath string
		if rawSpec, encPath, err = findSignedSpec(verDir, manifest, pwd); err == nil && encPath != "" {
			rawSpec, err = decryptSpec(encPath, pwd)
		}
		verified = err == nil
	} else if !req.AllowUnverified {
		return "", errUnverified
	} else {
		rawSpec, err = anySpec(verDir, manifest, pwd)
	}
	switch {
	case err == nil:
	case errors.Is(err, errSpecMismatch):
		return "", errBadSignature()
	case errors.Is(err, errSpecMissing):
		return "", userErr(404, "Gói backup thiếu container_spec")
	case errors.Is(err, crypt.ErrWrongPassword):
		return "", userErr(400, "Giải mã thất bại: Sai mật khẩu!")
	case errors.Is(err, crypt.ErrDamaged):
		return "", userErr(400, "Giải mã thất bại: gói sao lưu bị hỏng hoặc bị sửa đổi")
	default:
		return "", err
	}
	spec, err := decodeObject(rawSpec)
	if err != nil {
		return "", err
	}
	run.Update(true, "restore", fmt.Sprintf("Kiểm tra toàn vẹn [%s]...", app), "Xác thực mã băm SHA-256", 50, "running")
	sum, err := sha256File(archive, func() error { return run.check("Đã hủy tiến trình") })
	if err != nil {
		return "", err
	}
	if sum != str(manifest, "sha256") {
		return "", userErr(400, "Lỗi toàn vẹn dữ liệu: Mã SHA-256 không khớp!")
	}
	mounts := manifestMounts(manifest)
	aliases := []string(nil)
	if ct, ierr := e.Docker.Inspect(ctx, app); ierr == nil {
		aliases = composeAliases(ct.Labels())
	} else if verified {
		aliases = composeAliases(specLabels(spec))
	}
	// A listed mount that fails the owner rule is a hard error. Skipping it would report success
	// while leaving that data unrestored.
	var ownerRefused, refused []string
	for _, m := range mounts {
		if strings.TrimSpace(m.Source) == "" {
			continue
		}
		if !e.ShouldBackupMount(m.Source, app, aliases) {
			ownerRefused = append(ownerRefused, m.Source)
			continue
		}
		if !safety.SafeRestoreTarget(m.Source, e.Cfg.BackupRoot, e.Cfg.RestoreRoots) {
			refused = append(refused, m.Source)
		}
	}
	if len(ownerRefused) > 0 {
		if len(ownerRefused) > 10 {
			ownerRefused = ownerRefused[:10]
		}
		return "", userErr(400, "Mount không thuộc ứng dụng này, đã từ chối khôi phục: %s", strings.Join(ownerRefused, ", "))
	}
	if len(refused) > 0 {
		if len(refused) > 10 {
			refused = refused[:10]
		}
		return "", userErr(400, "Đường dẫn khôi phục không được phép: %s — chỉ ghi được vào RESTORE_ROOTS (%s); thêm thư mục đó"+
			" vào RESTORE_ROOTS và gắn (mount) nó vào container Backup Manager nếu đúng là của app này",
			strings.Join(refused, ", "), strings.Join(e.Cfg.RestoreRoots, ", "))
	}
	encrypted := truthy(manifest["encrypted"])
	if encrypted {
		if pwd == "" {
			return "", userErr(400, "Bản sao lưu này được mã hóa. Hãy nhập mật khẩu ở tab Cài đặt!")
		}
		gcm := isGCMFile(archive)
		detail := "Giải mã AES-256-CBC"
		if gcm {
			detail = "Giải mã AES-256-GCM"
		}
		run.Update(true, "restore", fmt.Sprintf("Đang giải mã [%s]...", app), detail, 65, "running")
	}
	run.Update(true, "restore", fmt.Sprintf("Đang bung dữ liệu [%s]...", app), "Tạm dừng container và khôi phục AppData", 80, "running")
	var existing docker.Container
	if ct, err := e.Docker.Inspect(ctx, app); err == nil {
		existing = ct
		if req.Recreate { // before anything stops or changes: a pull can be slow, or fail
			if err := e.ensureImage(ctx, spec); err != nil {
				return "", err
			}
		}
		// "restarting" is a crash loop: often the reason for this restore, and it starts again at any moment
		if s := ct.Status(); s == "running" || s == "restarting" {
			if err := e.Docker.Stop(ctx, ct.ID(), 15); err != nil {
				return "", err
			}
			stopped = ct.ID()
		}
	} else if !errors.Is(err, docker.ErrNotFound) {
		return "", err
	}

	tmp := filepath.Join(verDir, "extract_tmp")
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	check := func() error { return run.check(cancelMsg) }
	r, closeArc, err := openArchive(archive, encrypted, pwd, check)
	if err == nil {
		if err = extract(r, tmp, check); err == nil {
			_, err = io.Copy(io.Discard, r) // to the end: the whole stream is decrypted and checked
		}
		closeArc()
	}
	if err != nil {
		err = decompressErr(err, encrypted)
		switch {
		case isCancel(err):
			return "", err
		case errors.Is(err, crypt.ErrWrongPassword):
			return "", userErr(400, "Giải mã thất bại: Sai mật khẩu!")
		case errors.Is(err, crypt.ErrDamaged):
			return "", userErr(400, "Giải mã thất bại: gói sao lưu bị hỏng hoặc bị sửa đổi")
		}
		return "", err
	}
	specCfg, _ := spec["Config"].(map[string]any)
	image, _ := specCfg["Image"].(string)
	if existing != nil {
		image = existing.Image()
	}
	// built-in excludes are the app's own data kept outside the backup (AppManager's backups of other
	// apps): left in place. Folders excluded in the app settings are cleared, as before.
	keep := BuiltinExcludes(app, image)
	// Every mount is looked at before the first one is swapped, so stopping here changes nothing.
	missing, err := missingMounts(tmp, mounts, req.AllowMissing)
	if err != nil {
		return "", err
	}
	// All or nothing: when one mount fails, the ones before it get their old content back.
	var done []swap
	for _, m := range mounts {
		if strings.TrimSpace(m.Source) == "" || missing[m.Arcname] {
			continue
		}
		if !e.ShouldBackupMount(m.Source, app, aliases) || !safety.SafeRestoreTarget(m.Source, e.Cfg.BackupRoot, e.Cfg.RestoreRoots) {
			return "", undoSwaps(userErr(400, "Mount không thuộc ứng dụng này, đã từ chối khôi phục: %s", m.Source), done)
		}
		if err := run.check(cancelMsg); err != nil {
			return "", undoSwaps(err, done)
		}
		s, err := placeMount(filepath.Join(tmp, m.Arcname), m.Source, keep)
		if err != nil {
			return "", undoSwaps(err, done)
		}
		done = append(done, s)
	}
	note := missingNote(mounts, missing)
	// The old data is deleted once the container runs with the new data. Until then a failure undoes both.
	commit := func() {
		for _, s := range done {
			if err := s.commit(); err != nil { // the restored data is in place: only space is lost
				logf("[restore] could not delete the old data of %s: %v", app, err)
				note += " Cảnh báo: chưa xoá hết dữ liệu cũ, hãy xoá tay: " + s.old + "."
			}
		}
		e.InvalidateSizes()
	}
	label := "SSD"
	if req.Source == "cloud" {
		label = "Cloud"
	}
	if existing != nil && !req.Recreate {
		id := stopped
		if stopped != "" {
			if err := e.Docker.Start(ctx, stopped); err != nil {
				return "", undoSwaps(err, done)
			}
			stopped = ""
		}
		commit()
		if id != "" {
			note += e.watchStart(run, id)
		}
		note += e.sharedNote(ctx, app, done)
		msg = fmt.Sprintf("Đã phục hồi [%s] từ %s (bản %s) thành công!", app, label, ver) + note
		run.Update(false, "restore", "Khôi phục hoàn tất!", msg, 100, "completed")
		return msg, nil
	}
	if existing != nil {
		warn, err := e.replaceContainer(ctx, app, existing.ID(), spec)
		if err != nil {
			return "", undoSwaps(err, done) // the old container has its name back; the deferred start brings it up again
		}
		stopped = ""
		note += warn
	} else {
		id, warn, err := e.recreate(ctx, app, spec)
		if err != nil {
			if id != "" { // a container that cannot start would block the next try with its name
				_ = e.Docker.Remove(context.Background(), id)
			}
			// No old container to go back to (a new machine): the restored data stays, so it can be used
			// with a container made another way.
			commit()
			return "", fmt.Errorf("Dữ liệu đã khôi phục xong nhưng chưa tạo được container: %w", err)
		}
		note += warn
	}
	commit()
	note += e.watchStart(run, app) + e.sharedNote(ctx, app, done)
	msg = fmt.Sprintf("Đã tái tạo & phục hồi [%s] từ %s (bản %s) thành công!", app, label, ver) + note
	run.Update(false, "restore", "Khôi phục hoàn tất!", msg, 100, "completed")
	return msg, nil
}

// missingMounts finds the mounts of the manifest that the archive does not hold (by arcname).
// A mounted file with a name that backups before this version left out (.old, .db-wal, ...) stops the
// restore: the user believes it was backed up. Anything else only gives a warning (missingNote): a
// socket has nothing to restore, and a path that was gone while packing has no copy to put back.
func missingMounts(tmp string, mounts []mountEntry, allow bool) (map[string]bool, error) {
	missing := map[string]bool{}
	var files []string
	for _, m := range mounts {
		if strings.TrimSpace(m.Source) == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(tmp, m.Arcname)); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		missing[m.Arcname] = true
		if isIgnoredFile(filepath.Base(m.Source)) && !isSocketOrDir(m.Source) {
			files = append(files, m.Source)
		}
	}
	if len(files) > 0 && !allow {
		return nil, userErr(409, "Đã dừng, chưa thay đổi dữ liệu nào: bản sao lưu này không chứa %s (file bị bỏ qua theo tên lúc sao lưu). "+
			"Xác nhận nếu vẫn muốn khôi phục phần còn lại và giữ nguyên file đang có.", strings.Join(files, ", "))
	}
	return missing, nil
}

func isSocketOrDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && (fi.IsDir() || fi.Mode()&os.ModeSocket != 0)
}

func missingNote(mounts []mountEntry, missing map[string]bool) string {
	var kept []string
	for _, m := range mounts {
		if missing[m.Arcname] {
			kept = append(kept, m.Source)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return " Cảnh báo: không có trong bản sao lưu, giữ nguyên trên máy: " + strings.Join(kept, ", ") + "."
}

// undoSwaps puts back what was replaced before err, last one first (a mount can lie inside another).
func undoSwaps(err error, done []swap) error {
	var stuck []string
	for i := len(done) - 1; i >= 0; i-- {
		if uerr := done[i].undo(); uerr != nil {
			logf("[restore] could not put back %s: %v", done[i].dest, uerr)
			at := done[i].dest
			if done[i].old != "" {
				at += " (dữ liệu cũ: " + done[i].old + ")"
			}
			stuck = append(stuck, at)
		}
	}
	if len(stuck) == 0 {
		return err
	}
	msg := err.Error() + ". Chưa trả lại được dữ liệu cũ cho: " + strings.Join(stuck, ", ")
	if isCancel(err) {
		return &CancelError{msg}
	}
	return errors.New(msg)
}

// How long a container is watched after a restore started it.
var startWatch, startPoll = 5 * time.Second, 500 * time.Millisecond

// watchStart tells when the container dies or restarts right after its start: the daemon reports a
// successful start as soon as the main process runs. It only warns. Going back by itself would be a
// guess, the reason may have nothing to do with the restored data.
func (e *Engine) watchStart(run *Run, id string) string {
	run.Update(true, "restore", "Đang theo dõi container khởi động...", "Kiểm tra container còn chạy sau vài giây", 95, "running")
	started := ""
	for end := time.Now().Add(startWatch); ; {
		ct, err := e.Docker.Inspect(run.Ctx, id)
		if err != nil { // also a cancelled task: the restore itself is done
			logf("[restore] cannot watch the start of %s: %v", id, err)
			return ""
		}
		st, _ := ct["State"].(map[string]any)
		at, code := str(st, "StartedAt"), fmt.Sprint(st["ExitCode"])
		if started == "" {
			started = at
		}
		again := at != started
		switch s := ct.Status(); {
		case s == "restarting" || again:
			return " Cảnh báo: container khởi động lại liên tục ngay sau khi khôi phục" + startHint
		case s == "exited" && code == "0": // a job that ended well
			return ""
		case s == "exited" || s == "dead":
			return " Cảnh báo: container dừng ngay sau khi khởi động (mã thoát " + code + ")" + startHint
		case time.Now().After(end):
			if s != "running" { // created, paused, ...: neither runs nor ended
				return " Cảnh báo: container vẫn chưa chạy vài giây sau khi khởi động (trạng thái " + s + "). Hãy kiểm tra container."
			}
			return ""
		}
		select {
		case <-run.Ctx.Done():
			return ""
		case <-time.After(startPoll):
		}
	}
}

const startHint = ", có thể do dữ liệu không hợp với phiên bản app. Hãy xem log của container, rồi khôi phục bản khác nếu cần."

// sharedNote names the other running containers that bind-mount a replaced path (or something in it).
// They keep the old directory until they are restarted. A mount of a parent folder sees the new one.
func (e *Engine) sharedNote(ctx context.Context, app string, done []swap) string {
	all, err := e.Docker.List(ctx)
	if err != nil {
		logf("[restore] cannot look for containers that share data with %s: %v", app, err)
		return ""
	}
	var names []string
	for _, ct := range all {
		if ct.Name() == app || ct.Status() != "running" {
			continue
		}
		shares := false
		for _, m := range ct.Mounts() {
			for _, s := range done {
				shares = shares || m.Source == s.dest || strings.HasPrefix(m.Source, strings.TrimRight(s.dest, "/")+"/")
			}
		}
		if shares {
			names = append(names, ct.Name())
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return " Cần khởi động lại vì dùng chung dữ liệu vừa khôi phục: " + strings.Join(names, ", ") + "."
}

type mountEntry struct{ Arcname, Source string }

func manifestMounts(m map[string]any) []mountEntry {
	var out []mountEntry
	list, _ := m["mounts_map"].([]any)
	for _, x := range list {
		mm, _ := x.(map[string]any)
		out = append(out, mountEntry{str(mm, "arcname"), str(mm, "source")})
	}
	return out
}

func isGCMFile(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	return crypt.IsCBMENC(head[:n])
}

func errBadSignature() error {
	return userErr(400, "Chữ ký gói sao lưu không hợp lệ: gói có thể đã bị sửa đổi. Đã từ chối khôi phục!")
}

func specLabels(spec map[string]any) map[string]string {
	cfg, _ := spec["Config"].(map[string]any)
	raw, _ := cfg["Labels"].(map[string]any)
	out := map[string]string{}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}
