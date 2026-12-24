package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/safety"
)

// incompleteMark is in a version folder from its creation until manifest.json is written. The manifest
// is written last and atomically, so it is the sign that a version is complete. A folder that still has
// the mark and no manifest was cut off (power loss, kill) and may hold plaintext: the next backup of
// that app removes it. Folders without the mark (made by older versions) are never removed here.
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
		if !v.IsDir() || !isRegular(mark) {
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

// ---- what may go to the Cloud ----

type syncPlan struct {
	filters []string // rclone --exclude arguments, anchored to the source folder
	synced  [][2]string
	skipped []string // app/version folders that are not complete
	noSpec  []string // encrypted versions uploaded without a spec file (another password)
}

// planSync decides per version which files are uploaded: only complete versions, and of those only the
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
		if err != nil {
			logf("[cloud] %s/%s is not a complete backup, not uploaded: %v", app, ver, err)
			p.skipped = append(p.skipped, app+"/"+ver)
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
	if len(p.noSpec) > 0 {
		out = append(out, "Bản mã hoá cũ dùng mật khẩu khác nên chưa có container_spec trên Cloud (khôi phục cần mật khẩu lúc sao lưu): "+list(p.noSpec)+".")
	}
	return strings.Join(out, " ")
}
