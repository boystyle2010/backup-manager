package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/crypt"
	"github.com/boystyle2010/backup-manager/internal/docker"
	"github.com/boystyle2010/backup-manager/internal/safety"
)

// ErrUnverified: an unsigned (older) backup needs the user's confirmation (HTTP 409).
var errUnverified = &UserError{409, "Bản sao lưu này chưa có chữ ký xác thực (tạo bởi phiên bản cũ). Hãy xác nhận để khôi phục."}

// recreate creates and starts the container from container_spec.json.
func (e *Engine) recreate(ctx context.Context, app string, spec map[string]any) error {
	cfg, _ := spec["Config"].(map[string]any)
	host, _ := spec["HostConfig"].(map[string]any)
	if cfg == nil {
		cfg = map[string]any{}
	}
	if host == nil {
		host = map[string]any{}
	}
	image, _ := cfg["Image"].(string)
	net, _ := host["NetworkMode"].(string)
	if net == "" {
		net = "bridge"
	}
	if net != "bridge" && net != "host" && net != "none" && net != "default" && !strings.HasPrefix(net, "container:") {
		names, err := e.Docker.NetworkNames(ctx)
		if err != nil {
			return err
		}
		found := false
		for _, n := range names {
			found = found || n == net
		}
		if !found {
			if err := e.Docker.NetworkCreate(ctx, net); err != nil {
				return err
			}
		}
	}
	if ok, err := e.Docker.ImageExists(ctx, image); err != nil {
		return err
	} else if !ok {
		if err := e.Docker.Pull(ctx, image); err != nil {
			return err
		}
	}
	hc := map[string]any{"NetworkMode": net}
	for _, k := range []string{"Binds", "PortBindings", "RestartPolicy", "Devices", "CapAdd", "CapDrop", "ExtraHosts"} {
		if v, ok := host[k]; ok && v != nil {
			hc[k] = v
		}
	}
	priv, _ := host["Privileged"].(bool)
	hc["Privileged"] = priv
	body := map[string]any{"Image": image, "HostConfig": hc, "Tty": false, "OpenStdin": false, "StdinOnce": false,
		"AttachStdin": false, "AttachStdout": false, "AttachStderr": false, "NetworkDisabled": false}
	for _, k := range []string{"Hostname", "User", "Cmd", "Entrypoint", "Env", "Labels", "WorkingDir"} {
		if v, ok := cfg[k]; ok && v != nil {
			body[k] = v
		}
	}
	if ep, ok := cfg["ExposedPorts"].(map[string]any); ok && len(ep) > 0 {
		ports := map[string]any{}
		for p := range ep {
			ports[p] = map[string]any{}
		}
		body["ExposedPorts"] = ports
	}
	id, err := e.Docker.Create(ctx, app, body)
	if err != nil {
		return err
	}
	return e.Docker.Start(ctx, id)
}

// RestoreRequest of POST /api/restore.
type RestoreRequest struct {
	App, Version, Source      string
	Recreate, AllowUnverified bool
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
		if err := os.MkdirAll(verDir, 0o755); err != nil {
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
	if !hasSpecFile(verDir) {
		return "", userErr(404, "Không tìm thấy gói backup trên cả SSD và Cloud")
	}
	manifest, err := readManifest(mfPath)
	if err != nil {
		return "", err
	}
	if err := safety.CheckManifestShape(manifest, app, ver); err != nil {
		return "", userErr(400, "Gói sao lưu không hợp lệ: %s", err.Error())
	}
	hashPath := specHashPath(verDir)
	verified := false
	// origin check: a signed manifest must verify and match the spec file that was signed
	// (.enc ciphertext for new encrypted backups, plaintext for older ones). An unsigned backup
	// only with the user's confirmation.
	if _, signed := manifest["sig"].(string); signed {
		specSum, _ := sha256File(hashPath, nil)
		verified = e.Signer.Verify(manifest) && specSum == str(manifest, "spec_sha256")
		if !verified {
			return "", userErr(400, "Chữ ký gói sao lưu không hợp lệ: gói có thể đã bị sửa đổi. Đã từ chối khôi phục!")
		}
	} else if !req.AllowUnverified {
		return "", errUnverified
	}
	spec, err := decodeSpecFile(hashPath, st.Str("encryption_password"))
	if err != nil {
		if errors.Is(err, crypt.ErrWrongPassword) {
			return "", userErr(400, "Giải mã thất bại: Sai mật khẩu!")
		}
		if errors.Is(err, crypt.ErrDamaged) {
			return "", userErr(400, "Giải mã thất bại: gói sao lưu bị hỏng hoặc bị sửa đổi")
		}
		return "", err
	}
	archive := filepath.Join(verDir, str(manifest, "archive_file"))
	if _, err := os.Stat(archive); err != nil {
		return "", userErr(404, "File dữ liệu nén không tồn tại")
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
	pwd := st.Str("encryption_password")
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
		if ct.Status() == "running" {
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
	for _, m := range mounts {
		if strings.TrimSpace(m.Source) == "" {
			continue
		}
		if !e.ShouldBackupMount(m.Source, app, aliases) || !safety.SafeRestoreTarget(m.Source, e.Cfg.BackupRoot, e.Cfg.RestoreRoots) {
			return "", userErr(400, "Mount không thuộc ứng dụng này, đã từ chối khôi phục: %s", m.Source)
		}
		if err := run.check(cancelMsg); err != nil {
			return "", err
		}
		if err := placeMount(filepath.Join(tmp, m.Arcname), m.Source, keep); err != nil {
			return "", err
		}
	}
	e.InvalidateSizes()
	label := "SSD"
	if req.Source == "cloud" {
		label = "Cloud"
	}
	if existing != nil && !req.Recreate {
		if stopped != "" {
			if err := e.Docker.Start(ctx, stopped); err != nil {
				return "", err
			}
			stopped = ""
		}
		msg = fmt.Sprintf("Đã phục hồi [%s] từ %s (bản %s) thành công!", app, label, ver)
		run.Update(false, "restore", "Khôi phục hoàn tất!", msg, 100, "completed")
		return msg, nil
	}
	if existing != nil {
		stopped = ""
		if err := e.Docker.Remove(ctx, existing.ID()); err != nil {
			return "", err
		}
	}
	if err := e.recreate(ctx, app, spec); err != nil {
		return "", err
	}
	msg = fmt.Sprintf("Đã tái tạo & phục hồi [%s] từ %s (bản %s) thành công!", app, label, ver)
	run.Update(false, "restore", "Khôi phục hoàn tất!", msg, 100, "completed")
	return msg, nil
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

// specHashPath is the file whose bytes are manifest spec_sha256.
// New encrypted backups hash container_spec.json.enc; older ones hash the plaintext spec.
func specHashPath(verDir string) string {
	enc := filepath.Join(verDir, "container_spec.json.enc")
	if fi, err := os.Lstat(enc); err == nil && fi.Mode().IsRegular() {
		return enc
	}
	return filepath.Join(verDir, "container_spec.json")
}

func hasSpecFile(verDir string) bool {
	for _, name := range []string{"container_spec.json.enc", "container_spec.json"} {
		if fi, err := os.Lstat(filepath.Join(verDir, name)); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// decodeSpecFile reads the spec. An .enc file is decrypted into memory and never written back
// next to the archive.
func decodeSpecFile(path, password string) (map[string]any, error) {
	var raw []byte
	var err error
	if strings.HasSuffix(path, ".enc") {
		if strings.TrimSpace(password) == "" {
			return nil, userErr(400, "Bản sao lưu này được mã hóa. Hãy nhập mật khẩu ở tab Cài đặt!")
		}
		f, oerr := os.Open(path)
		if oerr != nil {
			return nil, oerr
		}
		defer f.Close()
		var buf bytes.Buffer
		if err = crypt.Decrypt(&buf, f, password, nil); err != nil {
			return nil, err
		}
		raw = buf.Bytes()
	} else {
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	}
	return decodeObject(raw)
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
