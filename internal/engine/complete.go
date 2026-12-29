package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/safety"
)

// incompleteMark is in a version folder from its creation until manifest.json is written. The manifest
// is written last and atomically, so it is the sign that a version is complete. A folder that still has
// the mark and no manifest was cut off (power loss, kill) and may hold plaintext: the next backup of
// that app removes it. Folders without the mark (made by older versions) go under stricter rules, see
// deadLeftover.
const incompleteMark = ".incomplete"

// completeVersion returns the manifest of a finished version: valid manifest and its archive is there.
func (e *Engine) completeVersion(app, ver string) (map[string]any, error) {
	d := e.verDir(app, ver)
	m, err := readManifest(filepath.Join(d, "manifest.json"))
	if err != nil {
		return nil, err
	}
	if err := safety.CheckManifestShape(m, app, ver); err != nil {
		return nil, err
	}
	if !isRegular(filepath.Join(d, str(m, "archive_file"))) {
		return nil, fmt.Errorf("archive missing")
	}
	return m, nil
}

func (e *Engine) cleanIncomplete(app string) {
	vers, _ := os.ReadDir(filepath.Join(e.appsDir(), app))
	for _, v := range vers {
		d := e.verDir(app, v.Name())
		mark := filepath.Join(d, incompleteMark)
		if !v.IsDir() {
			continue
		}
		if !isRegular(mark) {
			if e.deadLeftover(app, v.Name()) {
				logf("[backup] removing unfinished version %s/%s (made by an older version)", app, v.Name())
				os.RemoveAll(d)
			}
			continue
		}
		if _, err := os.Lstat(filepath.Join(d, "manifest.json")); err == nil {
			os.Remove(mark) // finished, only the mark was left
		} else if os.IsNotExist(err) {
			logf("[backup] removing unfinished version %s/%s", app, v.Name())
			os.RemoveAll(d)
		}
	}
}

var versionName = regexp.MustCompile(`^\d{8}_\d{6}$`)

// deadLeftover tells whether a folder without manifest and without mark can go. It cannot be restored
// (restore needs the manifest), but nothing says who made it, so all of this must hold: a version name,
// only files that this app writes, untouched for a day, and a newer complete version on the SSD.
func (e *Engine) deadLeftover(app, ver string) bool {
	d := e.verDir(app, ver)
	if !versionName.MatchString(ver) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(d, "manifest.json")); !os.IsNotExist(err) {
		return false
	}
	recent := func(p string) bool {
		fi, err := os.Lstat(p)
		return err != nil || time.Since(fi.ModTime()) < 24*time.Hour
	}
	ents, err := os.ReadDir(d)
	if err != nil || recent(d) {
		return false
	}
	for _, f := range ents {
		n := strings.TrimPrefix(f.Name(), ".") // atomic writes start with a dot
		ours := f.Type().IsRegular() && (strings.HasPrefix(n, "appdata.tar") || strings.HasPrefix(n, specName) || strings.HasPrefix(n, "manifest.json.")) ||
			f.IsDir() && n == "extract_tmp"
		if !ours || recent(filepath.Join(d, n)) {
			return false
		}
	}
	all, _ := os.ReadDir(filepath.Join(e.appsDir(), app))
	for _, v := range all {
		if v.IsDir() && versionName.MatchString(v.Name()) && v.Name() > ver {
			if _, err := e.completeVersion(app, v.Name()); err == nil {
				return true
			}
		}
	}
	return false
}

// ---- what may go to the Cloud ----

type syncPlan struct {
	filters []string // rclone --exclude arguments, anchored to the source folder
	synced  [][2]string
	skipped []string // app/version folders that are not complete
	badName []string // complete, but a pull would refuse the name (isVersionID)
	noSpec  []string // encrypted versions uploaded without a spec file (another password)
}

// planSync decides per version which files are uploaded: only complete versions whose name a pull accepts, and of those only the
// manifest, the archive it names and the spec. Everything else (a cut-off version, a plaintext archive
// or spec beside an encrypted one) stays on the SSD.
func (e *Engine) planSync(app, ver, password string) syncPlan {
	var p syncPlan
	exclude := func(rel string, dir bool) {
		rel = "/" + rcloneEscape(rel)
		if dir {
			rel += "/**"
		}
		p.filters = append(p.filters, "--exclude", rel)
	}
	version := func(app, ver, prefix string) {
		d := e.verDir(app, ver)
		m, err := e.completeVersion(app, ver)
		if err != nil || !isVersionID(ver) {
			if err != nil {
				logf("[cloud] %s/%s is not a complete backup, not uploaded: %v", app, ver, err)
				p.skipped = append(p.skipped, app+"/"+ver)
			} else {
				logf("[cloud] %s/%s not uploaded: the name is not a date and time", app, ver)
				p.badName = append(p.badName, app+"/"+ver)
			}
			if prefix != "" {
				exclude(strings.TrimSuffix(prefix, "/"), true)
			}
			return
		}
		allow := map[string]bool{"manifest.json": true, str(m, "archive_file"): true}
		if truthy(m["encrypted"]) {
			allow[specEncName] = true
			if !isRegular(filepath.Join(d, specEncName)) {
				if err := sealLegacySpec(d, m, password); err != nil {
					logf("[cloud] %s/%s: spec not encrypted for upload: %v", app, ver, err)
					p.noSpec = append(p.noSpec, app+"/"+ver)
				}
			}
		} else {
			allow[specName] = true
		}
		ents, _ := os.ReadDir(d)
		for _, f := range ents {
			if f.IsDir() || !allow[f.Name()] {
				exclude(prefix+f.Name(), f.IsDir())
			}
		}
		p.synced = append(p.synced, [2]string{app, ver})
	}
	folder := func(app, prefix string) {
		ents, _ := os.ReadDir(filepath.Join(e.appsDir(), app))
		for _, v := range ents {
			if v.IsDir() {
				version(app, v.Name(), prefix+v.Name()+"/")
			} else {
				exclude(prefix+v.Name(), false)
			}
		}
	}
	switch {
	case app == "ALL":
		apps, _ := os.ReadDir(e.appsDir())
		for _, a := range apps {
			if a.IsDir() {
				folder(a.Name(), a.Name()+"/")
			} else {
				exclude(a.Name(), false)
			}
		}
	case ver != "":
		version(app, ver, "")
	default:
		folder(app, "")
	}
	return p
}

// rcloneEscape makes a file name literal inside an rclone filter.
func rcloneEscape(s string) string {
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune(`\*?[]{}`, c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// warning is what the user should know about a sync that went through.
func (p syncPlan) warning() string {
	list := func(v []string) string {
		if len(v) > 5 {
			return strings.Join(v[:5], ", ") + fmt.Sprintf(" (+%d)", len(v)-5)
		}
		return strings.Join(v, ", ")
	}
	var out []string
	if len(p.skipped) > 0 {
		out = append(out, "Không đẩy bản chưa hoàn tất: "+list(p.skipped)+".")
	}
	if len(p.badName) > 0 {
		out = append(out, "Không đẩy bản có tên không đúng dạng ngày giờ (YYYYMMDD_HHMMSS): "+list(p.badName)+".")
	}
	if len(p.noSpec) > 0 {
		out = append(out, "Bản mã hoá cũ dùng mật khẩu khác nên chưa có container_spec trên Cloud (khôi phục cần mật khẩu lúc sao lưu): "+list(p.noSpec)+".")
	}
	return strings.Join(out, " ")
}
