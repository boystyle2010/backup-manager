package engine

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/crypt"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

// testRead reads the whole archive (decrypt + decompress + tar) without writing anything.
// Returns "" or the problem.
func testRead(run *Run, archive string, manifest map[string]any, st settings.S) (string, error) {
	encrypted := truthy(manifest["encrypted"])
	pwd := st.Str("encryption_password")
	if encrypted && pwd == "" {
		return "encrypted, no password set", nil
	}
	check := func() error { return run.check("Đã hủy kiểm tra") }
	r, closeArc, err := openArchive(archive, encrypted, pwd, check)
	if err != nil {
		return readProblem(decompressErr(err, encrypted)), nil
	}
	defer closeArc()
	names := map[string]bool{}
	tr := tar.NewReader(r)
	var entries int
	var used int64
	for {
		if err := check(); err != nil {
			return "", err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return readProblem(decompressErr(err, encrypted)), nil
		}
		if err := checkExtractBudget(&entries, &used, h.Size); err != nil {
			return err.Error(), nil
		}
		names[strings.SplitN(strings.TrimLeft(h.Name, "/"), "/", 2)[0]] = true
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return readProblem(decompressErr(err, encrypted)), nil
		}
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return readProblem(decompressErr(err, encrypted)), nil
	}
	var missing []string
	for _, m := range manifestMounts(manifest) {
		if !names[m.Arcname] {
			missing = append(missing, m.Arcname)
		}
	}
	if len(missing) > 0 {
		if len(missing) > 5 {
			missing = missing[:5]
		}
		return "missing in archive: " + strings.Join(missing, ", "), nil
	}
	return "", nil
}

func specProblem(err error) string {
	switch {
	case errors.Is(err, errSpecMismatch):
		return "signature mismatch"
	case errors.Is(err, errSpecMissing):
		return "container_spec missing"
	}
	return readProblem(err)
}

func readProblem(err error) string {
	switch {
	case errors.Is(err, crypt.ErrWrongPassword):
		return "decrypt failed (wrong password?)"
	case errors.Is(err, crypt.ErrDamaged):
		return "decrypt failed (damaged or modified)"
	}
	return "archive unreadable: " + cut(err.Error(), 200)
}

// cloudFileIndex: {"app/ver/file": size} under <remote>/apps, or nil when it cannot be listed.
func (e *Engine) cloudFileIndex(run *Run, remote string) map[string]int64 {
	res, err := e.Rclone.Run(run.Ctx, 300*time.Second, "lsjson", "-R", "--files-only", "--no-mimetype", "--no-modtime",
		remote+"/apps", "--contimeout", "15s", "--timeout", "60s")
	if err != nil || res.Code != 0 {
		return nil
	}
	var list []map[string]any
	if json.Unmarshal([]byte(res.Stdout), &list) != nil {
		return nil
	}
	out := map[string]int64{}
	for _, it := range list {
		p, ok := it["Path"].(string)
		if !ok {
			continue
		}
		size := int64(-1)
		if v, ok := it["Size"].(float64); ok {
			size = int64(v)
		}
		out[p] = size
	}
	return out
}

// Verify checks every snapshot on the SSD (signature, SHA-256, test read of the newest per app) and
// what is on the Cloud (manifest + archive present, same size as on the SSD).
func (e *Engine) Verify(run *Run, trigger string) {
	defer run.Finish()
	if e.Signer.Damaged() {
		run.Update(false, "verify", "Không kiểm tra được", KeysDamagedDetail, 100, "error")
		e.Hist.Add("verify", "error", "Kiểm tra bản sao lưu", time.Now(), KeysDamagedDetail, trigger, nil, 0)
		return
	}
	started := time.Now()
	st, err := e.Settings.Load()
	if err != nil {
		run.Update(false, "verify", "Không kiểm tra được", err.Error(), 100, "error")
		return
	}
	run.Update(true, "verify", "Đang kiểm tra bản sao lưu...", "Đọc danh sách bản lưu", 3, "running")
	items := []map[string]any{}
	problems, warnings := 0, 0
	err = func() error {
		var ssd []map[string]any
		for _, b := range e.MergedBackups() {
			if b["on_ssd"] == true {
				ssd = append(ssd, b)
			}
		}
		latest := map[string]bool{}
		for i, b := range ssd {
			if err := run.check("Đã hủy kiểm tra"); err != nil {
				return err
			}
			app, ver := str(b, "app_name"), str(b, "version_id")
			run.Update(true, "verify", fmt.Sprintf("Kiểm tra (%d/%d): %s", i+1, len(ssd), app), ver,
				5+int(float64(i+1)/float64(max(len(ssd), 1))*70), "running")
			d := e.verDir(app, ver)
			issues, notes := []string{}, []string{}
			err := func() error {
				mf, err := readManifest(filepath.Join(d, "manifest.json"))
				if err != nil {
					return err
				}
				if err := safety.CheckManifestShape(mf, app, ver); err != nil {
					return err
				}
				if _, signed := mf["sig"].(string); signed {
					if !e.Signer.Verify(mf) {
						issues = append(issues, "signature mismatch")
					} else if _, _, err := findSignedSpec(d, mf, st.Str("encryption_password")); err != nil {
						issues = append(issues, specProblem(err))
					}
				} else {
					notes = append(notes, "unsigned (older version)")
				}
				arc := filepath.Join(d, str(mf, "archive_file"))
				if _, err := os.Stat(arc); err != nil {
					issues = append(issues, "archive missing")
				} else if sum, err := sha256File(arc, func() error { return run.check("Đã hủy tiến trình") }); err != nil {
					return err
				} else if sum != str(mf, "sha256") {
					issues = append(issues, "sha256 mismatch")
				} else if (st["verify_extract"] == nil || st.Bool("verify_extract")) && !latest[app] {
					run.Update(true, "verify", "Thử giải nén: "+app, ver, run.State().Progress, "running")
					problem, err := testRead(run, arc, mf, st)
					if err != nil {
						return err
					}
					if problem != "" {
						issues = append(issues, problem)
					} else {
						notes = append(notes, "test read OK")
					}
				}
				latest[app] = true
				return nil
			}()
			if err != nil {
				if isCancel(err) {
					return err
				}
				issues = append(issues, cut(err.Error(), 200))
			}
			if len(issues) > 0 {
				problems++
			}
			items = append(items, map[string]any{"app": app, "version": ver, "where": "ssd", "ok": len(issues) == 0, "issues": issues, "notes": notes})
		}
		if (st["verify_cloud"] == nil || st.Bool("verify_cloud")) && len(e.Rclone.Remotes()) > 0 {
			for ri, remote := range st.Remotes() {
				label, title := "cloud", "Kiểm tra Cloud..."
				if ri > 0 {
					label, title = "cloud2", "Kiểm tra Cloud phụ..."
				}
				run.Update(true, "verify", title, remote, 80+ri*8, "running")
				idx := e.cloudFileIndex(run, remote)
				if err := run.check("Đã hủy kiểm tra"); err != nil {
					return err
				}
				if idx == nil {
					problems++
					items = append(items, map[string]any{"app": "*", "version": "", "where": label, "ok": false,
						"issues": []string{"cannot list " + remote}, "notes": []string{}})
					continue
				}
				sealed := e.Rclone.Type(remote) == "crypt" // rclone encrypts everything on this remote
				versions := map[string]map[string]int64{}
				for k, size := range idx {
					parts := strings.SplitN(k, "/", 3)
					if len(parts) < 3 {
						continue
					}
					key := parts[0] + "/" + parts[1]
					if versions[key] == nil {
						versions[key] = map[string]int64{}
					}
					versions[key][parts[2]] = size
				}
				keys := make([]string, 0, len(versions))
				for k := range versions {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, key := range keys {
					app, ver, _ := strings.Cut(key, "/")
					if !safety.IsSafeName(app) || !safety.IsSafeName(ver) {
						continue
					}
					files := versions[key]
					issues, warns := []string{}, []string{}
					var arch []string
					for f := range files {
						if strings.HasPrefix(f, "appdata.tar") {
							arch = append(arch, f)
						}
					}
					sort.Strings(arch)
					if _, ok := files["manifest.json"]; !ok {
						issues = append(issues, "manifest missing")
					}
					if len(arch) == 0 {
						issues = append(issues, "archive missing")
					}
					_, plainSpec := files[specName]
					_, encSpec := files[specEncName]
					if !plainSpec && !encSpec {
						issues = append(issues, "container_spec missing")
					}
					if plainSpec && len(arch) > 0 && strings.HasSuffix(arch[len(arch)-1], ".enc") {
						issues = append(issues, "plaintext container_spec on cloud") // from before 2.0.5: secrets in the open
					}
					if len(arch) > 0 && !strings.HasSuffix(arch[len(arch)-1], ".enc") && !sealed {
						warns = append(warns, "not encrypted on cloud") // the user's choice: a warning, not a problem
						warnings++
					}
					for _, f := range arch {
						if fi, err := os.Stat(filepath.Join(e.verDir(app, ver), f)); err == nil && fi.Size() != files[f] {
							issues = append(issues, fmt.Sprintf("size differs from SSD (%s)", f))
						}
					}
					if len(issues) > 0 {
						problems++
					}
					items = append(items, map[string]any{"app": app, "version": ver, "where": label, "ok": len(issues) == 0, "issues": issues, "warnings": warns, "notes": []string{}})
				}
			}
		}
		return nil
	}()
	if err != nil {
		if isCancel(err) {
			e.Hist.Add("verify", "cancelled", "Kiểm tra bản sao lưu", started, err.Error(), trigger, nil, 0)
			run.Update(false, "verify", "Đã hủy kiểm tra", err.Error(), 100, "cancelled")
		} else {
			e.Hist.Add("verify", "error", "Kiểm tra bản sao lưu", started, err.Error(), trigger, nil, 0)
			run.Update(false, "verify", "Lỗi kiểm tra", err.Error(), 100, "error")
		}
		return
	}
	status, summary := "success", "Chưa có bản sao lưu nào"
	if problems > 0 {
		status = "error"
	}
	if len(items) > 0 {
		summary = fmt.Sprintf("%d kiểm tra, %d lỗi", len(items), problems)
		if warnings > 0 {
			summary += fmt.Sprintf(", %d bản chưa mã hoá trên Cloud", warnings)
		}
	}
	kept := items
	if len(kept) > 500 {
		kept = kept[:500]
	}
	_ = writeJSON(e.file("verify_report.json"), map[string]any{"at": time.Now().Unix(), "status": status,
		"checked": len(items), "problems": problems, "warnings": warnings, "trigger": trigger, "items": kept})
	var bad []map[string]any
	var lines []string
	for _, x := range items {
		if x["ok"] == false {
			if len(bad) < 100 {
				bad = append(bad, x)
			}
			lines = append(lines, fmt.Sprintf("%s %s (%s): %s", x["app"], x["version"], x["where"], strings.Join(x["issues"].([]string), ", ")))
		}
	}
	e.Hist.Add("verify", status, "Kiểm tra bản sao lưu", started, summary, trigger, bad, 0)
	title, state := "Kiểm tra hoàn tất", "completed"
	if problems > 0 {
		title, state = "Kiểm tra: có lỗi", "error"
	}
	run.Update(false, "verify", title, summary, 100, state)
	msg := summary
	if len(lines) > 0 {
		if len(lines) > 15 {
			lines = lines[:15]
		}
		msg += "\n" + strings.Join(lines, "\n")
	}
	level, key := "ok", "verify_ok"
	if problems > 0 {
		level, key = "error", "verify_fail"
	}
	e.notifyEvent(level, key, msg, "verify", map[string]any{"problems": problems})
}
