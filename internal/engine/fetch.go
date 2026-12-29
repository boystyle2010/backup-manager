package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/rclone"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

// What comes from the Cloud is outside data. It is downloaded into a staging folder, checked there, and
// only a version that passed is moved to its place in one rename. Nothing is ever merged into a version
// that is already on the SSD.

const manifestMax = 1 << 20

func (e *Engine) stagingDir() string { return e.file(".cloud-staging") }

// newStage makes an empty folder on the same disk as the versions. New removes what a crash left.
func (e *Engine) newStage() (string, error) {
	if err := os.MkdirAll(e.stagingDir(), 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(e.stagingDir(), "s-")
}

// cloudFiles lists the files below path (relative name -> size, -1 when unknown).
func (e *Engine) cloudFiles(ctx context.Context, timeout time.Duration, path string) (map[string]int64, error) {
	res, err := e.Rclone.Run(ctx, timeout, "lsjson", "-R", "--files-only", "--no-mimetype", "--no-modtime",
		path, "--contimeout", "15s", "--timeout", "60s")
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, rcloneError(res, "Lỗi rclone")
	}
	var list []struct {
		Path string
		Size *int64
	}
	if err := json.Unmarshal([]byte(res.Stdout), &list); err != nil {
		return nil, fmt.Errorf("danh sách từ rclone không đọc được: %w", err)
	}
	out := map[string]int64{}
	for _, f := range list {
		out[f.Path] = -1
		if f.Size != nil {
			out[f.Path] = *f.Size
		}
	}
	return out, nil
}

func rcloneError(res rclone.Result, def string) error {
	if msg := strings.TrimSpace(res.Stderr); msg != "" {
		return errors.New(cutEnd(msg, 500))
	}
	return errors.New(def)
}

// errVersionName: retention never expires a version with another name, so none is taken from the Cloud.
var errVersionName = errors.New("tên phiên bản không đúng dạng ngày giờ (YYYYMMDD_HHMMSS)")

// copyOf is one version on one remote.
type copyOf struct {
	path, label string
	files       map[string]int64
}

func remoteLabel(i int) string {
	if i > 0 {
		return "Cloud phụ"
	}
	return "Cloud"
}

// fetch downloads and checks one version, trying the copies in order: a remote that does not answer, or
// whose copy is damaged, does not hide a good one on the next. Returns the staging folder (the caller
// removes or installs it). A copy without signature is only taken with unsigned, and after the others.
func (e *Engine) fetch(run *Run, app, ver string, copies []copyOf, st settings.S, unsigned bool) (string, map[string]any, error) {
	if !isVersionID(ver) {
		return "", nil, errVersionName
	}
	var last error
	var bare []copyOf
	try := func(c copyOf, unsigned bool) (string, map[string]any, error) {
		dir, err := e.newStage()
		if err != nil {
			return "", nil, err
		}
		m, err := e.fetchCopy(run, dir, app, ver, c, st, unsigned)
		if err != nil {
			os.RemoveAll(dir)
			return "", nil, err
		}
		return dir, m, nil
	}
	for _, c := range copies {
		dir, m, err := try(c, false)
		if err == nil || isCancel(err) {
			return dir, m, err
		}
		if err == errUnverified {
			bare = append(bare, c)
			continue
		}
		logf("[cloud] %s/%s from %s refused: %v", app, ver, c.path, err)
		last = fmt.Errorf("%s: %w", c.label, err)
	}
	if len(bare) > 0 && !unsigned {
		return "", nil, errUnverified
	}
	for _, c := range bare {
		dir, m, err := try(c, true)
		if err == nil || isCancel(err) {
			return dir, m, err
		}
		last = fmt.Errorf("%s: %w", c.label, err)
	}
	if last == nil {
		last = errors.New("không có bản này trên Cloud")
	}
	return "", nil, last
}

func (e *Engine) fetchCopy(run *Run, dir, app, ver string, c copyOf, st settings.S, unsigned bool) (map[string]any, error) {
	get := func(limit int64, names ...string) error {
		// one more than listed: a file that grew since then stops the copy
		args := []string{"copy", c.path, dir, "--transfers", "4", "--contimeout", "15s", "--timeout", "60s",
			"--max-transfer", fmt.Sprintf("%dB", limit+1), "--cutoff-mode", "hard"}
		for _, n := range names {
			args = append(args, "--include", "/"+n)
		}
		res, err := e.rcloneTask(run, time.Hour, append(args, bwlimit(st)...)...)
		if err != nil {
			return err
		}
		if res.Code != 0 {
			return rcloneError(res, "Lỗi rclone")
		}
		for _, n := range names {
			p := filepath.Join(dir, n)
			if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() || fi.Size() != c.files[n] {
				return fmt.Errorf("tải thiếu file %s", n)
			}
			if err := os.Chmod(p, 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	// The manifest first: it is small and decides whether the rest is worth downloading.
	size, ok := c.files["manifest.json"]
	if !ok || size <= 0 || size > manifestMax {
		return nil, errors.New("thiếu manifest hoặc manifest không hợp lệ")
	}
	if err := get(size, "manifest.json"); err != nil {
		return nil, err
	}
	m, err := readManifest(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("manifest không đọc được: %w", err)
	}
	if err := safety.CheckManifestShape(m, app, ver); err != nil {
		return nil, err
	}
	_, signed := m["sig"]
	if signed && !e.Signer.Verify(m) {
		return nil, errBadSignature()
	}
	if !signed && !unsigned {
		return nil, errUnverified
	}
	archive := str(m, "archive_file")
	names, total := []string{archive}, c.files[archive]
	if total <= 0 {
		return nil, fmt.Errorf("thiếu file nén hoặc không rõ dung lượng (%s)", archive)
	}
	for _, n := range []string{specName, specEncName} {
		if s, ok := c.files[n]; ok {
			if s <= 0 || s > maxSpecSize+(1<<20) {
				return nil, fmt.Errorf("dung lượng %s không hợp lệ", n)
			}
			names, total = append(names, n), total+s
		}
	}
	maxGB, minFreeGB := st.Float("max_app_size_gb", 10), st.Float("min_free_ssd_gb", 5)
	// the archive of an app at the limit can be a little larger than its data (tar headers, encryption)
	if float64(total) > maxGB*gib*1.05+(64<<20) {
		return nil, fmt.Errorf("bản này nặng %s GB, vượt giới hạn mỗi ứng dụng %s GB. Tăng giới hạn trong Cài đặt nếu muốn tải",
			pyFloat(roundN(float64(total)/gib, 2)), pyFloat(maxGB))
	}
	if float64(e.freeBytes())-float64(total) < minFreeGB*gib {
		return nil, fmt.Errorf("ổ SSD không đủ chỗ: bản này cần %s GB và phải còn trống tối thiểu %s GB",
			pyFloat(roundN(float64(total)/gib, 2)), pyFloat(minFreeGB))
	}
	if err := get(total, names...); err != nil {
		return nil, err
	}
	sum, err := sha256File(filepath.Join(dir, archive), func() error { return run.check(cancelMsg) })
	if err != nil {
		return nil, err
	}
	if sum != str(m, "sha256") {
		return nil, errors.New("mã SHA-256 không khớp, gói bị hỏng hoặc bị sửa đổi")
	}
	if signed {
		// a password that does not fit is not a damaged version: the restore asks for it
		if _, _, err := findSignedSpec(dir, m, st.Str("encryption_password")); errors.Is(err, errSpecMismatch) || errors.Is(err, errSpecMissing) {
			return nil, fmt.Errorf("container_spec: %w", err)
		}
	}
	return m, nil
}

// intact tells whether the version on the SSD is complete, genuine and has the archive it was signed with.
func (e *Engine) intact(run *Run, app, ver string) (bool, error) {
	m, _, ok := e.realVersion(app, ver)
	if !ok {
		return false, nil
	}
	sum, err := sha256File(filepath.Join(e.verDir(app, ver), str(m, "archive_file")), func() error { return run.check(cancelMsg) })
	if isCancel(err) {
		return false, err
	}
	return err == nil && sum == str(m, "sha256"), nil
}

// install moves a checked staging folder to its place. A folder that is there is only replaced, as a
// whole, when the caller found it broken and the new one is signed. false: stage was not used.
func (e *Engine) install(stage, app, ver string, m map[string]any) (bool, error) {
	dst := e.verDir(app, ver)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return false, err
	}
	if _, err := os.Lstat(dst); os.IsNotExist(err) {
		return true, os.Rename(stage, dst)
	} else if err != nil {
		return false, err
	}
	if _, signed := m["sig"]; !signed {
		return false, nil
	}
	aside := stage + ".old"
	if err := os.Rename(dst, aside); err != nil {
		return false, err
	}
	if err := os.Rename(stage, dst); err != nil {
		if rerr := os.Rename(aside, dst); rerr != nil {
			return false, fmt.Errorf("%w; bản cũ đang ở %s", err, aside)
		}
		return false, err
	}
	if err := removeTree(aside); err != nil {
		logf("[cloud] could not delete the broken copy %s: %v", aside, err)
	}
	return true, nil
}

// fetchForRestore gets one version for a restore and returns the folder to restore from: its place on
// the SSD, or the staging folder when a version there must stay as it is.
func (e *Engine) fetchForRestore(run *Run, app, ver string, st settings.S, unsigned bool) (dir string, done func(), err error) {
	done = func() {}
	if !isVersionID(ver) { // before anything is asked from the Cloud
		return "", done, userErr(400, "Không thể tải từ Cloud: %v", errVersionName)
	}
	var copies []copyOf
	var last error
	for i, r := range st.Remotes() {
		run.Update(true, "restore", fmt.Sprintf("Đang tải [%s] từ %s...", app, remoteLabel(i)), "Tải phiên bản "+ver+" về SSD", 25, "running")
		p := r + "/apps/" + app + "/" + ver
		files, err := e.cloudFiles(run.Ctx, 90*time.Second, p)
		if run.Cancelled() {
			return "", done, &CancelError{cancelMsg}
		}
		if err != nil {
			last = err
			continue
		}
		copies = append(copies, copyOf{p, remoteLabel(i), files})
	}
	if len(copies) == 0 {
		return "", done, userErr(400, "Không thể tải từ Cloud: %v", last)
	}
	stage, m, err := e.fetch(run, app, ver, copies, st, unsigned)
	if err != nil {
		if isCancel(err) || err == errUnverified {
			return "", done, err
		}
		return "", done, userErr(400, "Không thể tải từ Cloud: %v", err)
	}
	done = func() { os.RemoveAll(stage) }
	good, err := e.intact(run, app, ver)
	if err != nil || good {
		return stage, done, err
	}
	if ok, err := e.install(stage, app, ver, m); err != nil {
		return "", done, err
	} else if ok {
		return e.verDir(app, ver), func() {}, nil
	}
	return stage, done, nil
}

// pull brings every version of one app (or ALL) that is not on the SSD from the Cloud.
func (e *Engine) pull(run *Run, app string, st settings.S) (string, error) {
	base, prefix := "/apps", ""
	if app != "ALL" {
		base, prefix = "/apps/"+app, app+"/"
	}
	found := map[string][]copyOf{}
	var offline []string
	var last error
	listed := false
	for i, r := range st.Remotes() {
		files, err := e.cloudFiles(run.Ctx, 300*time.Second, r+base)
		if run.Cancelled() {
			return "", &CancelError{cancelMsg}
		}
		if err != nil {
			logf("[cloud] cannot list %s: %v", r+base, err)
			offline, last = append(offline, remoteLabel(i)), err
			continue
		}
		listed = true
		vers := map[string]map[string]int64{}
		for p, size := range files {
			parts := strings.Split(prefix+p, "/")
			if len(parts) != 3 || !safety.IsSafeName(parts[0]) || !safety.IsSafeName(parts[1]) {
				continue
			}
			key := parts[0] + "/" + parts[1]
			if vers[key] == nil {
				vers[key] = map[string]int64{}
			}
			vers[key][parts[2]] = size
		}
		for key, f := range vers {
			if _, ok := f["manifest.json"]; ok { // without one it was never finished
				found[key] = append(found[key], copyOf{r + "/apps/" + key, remoteLabel(i), f})
			}
		}
	}
	if !listed {
		return "", fmt.Errorf("Không đọc được Cloud: %w", last)
	}
	if len(found) == 0 {
		return "", errors.New("Không tìm thấy dữ liệu trên Cloud")
	}
	keys := make([]string, 0, len(found))
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	loaded, kept := 0, 0
	var bad []string
	for i, key := range keys {
		if err := run.check(cancelMsg); err != nil {
			return "", err
		}
		a, ver, _ := strings.Cut(key, "/")
		run.Update(true, "cloud_pull", fmt.Sprintf("Đang tải từ Cloud (%d/%d): %s", i+1, len(keys), a), ver, 30+i*55/len(keys), "running")
		state, err := e.pullOne(run, a, ver, found[key], st)
		switch {
		case isCancel(err):
			return "", err
		case err != nil:
			logf("[cloud] pull %s: %v", key, err)
			bad = append(bad, fmt.Sprintf("%s (%s)", key, cut(err.Error(), 160)))
		case state:
			loaded++
		default:
			kept++
		}
	}
	msg := fmt.Sprintf("Đã tải và kiểm tra %d bản, giữ nguyên %d bản đã có trên SSD", loaded, kept)
	if len(offline) > 0 {
		msg += ". Không đọc được: " + strings.Join(offline, ", ")
	}
	if len(bad) > 0 {
		return "", fmt.Errorf("%s. Không nhận %d bản: %s", msg, len(bad), shorten(bad))
	}
	return msg, nil
}

// pullOne returns true when the version was brought to the SSD, false when the one there stays.
func (e *Engine) pullOne(run *Run, app, ver string, copies []copyOf, st settings.S) (bool, error) {
	if m, _, ok := e.realVersion(app, ver); ok {
		// same size as on the Cloud: not read again (that is what the check of all backups is for)
		if fi, err := os.Stat(filepath.Join(e.verDir(app, ver), str(m, "archive_file"))); err == nil {
			for _, c := range copies {
				if c.files[str(m, "archive_file")] == fi.Size() {
					return false, nil
				}
			}
		}
		if good, err := e.intact(run, app, ver); err != nil || good {
			return false, err
		}
	}
	stage, m, err := e.fetch(run, app, ver, copies, st, true) // a restore still asks before it uses an unsigned one
	if err != nil {
		return false, err
	}
	ok, err := e.install(stage, app, ver, m)
	if err != nil || !ok {
		os.RemoveAll(stage)
	}
	if err == nil && !ok {
		err = errors.New("bản trên Cloud chưa có chữ ký nên không thay bản lỗi đang có trên SSD")
	}
	return ok, err
}
