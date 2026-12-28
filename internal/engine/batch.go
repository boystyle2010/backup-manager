package engine

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/notify"
)

// BackupTarget: one app (Names[0]), a chosen list (List: also when it has one name), All ("ALL") or
// Auto ("AUTO": the scheduled run of every app not excluded).
type BackupTarget struct {
	Names           []string
	List, All, Auto bool
}

// RunBackup runs a backup task: report (for the admin), history and notification.
func (e *Engine) RunBackup(run *Run, t BackupTarget, scheduled bool) {
	defer run.Finish()
	started := time.Now()
	nowS, reportID := nowStr(), started.Format("20060102_150405")
	var succeeded, skipped []map[string]any
	var left []string // not in the backups, see bounds
	label, final, detail := "Sao lưu", "error", ""
	run.Update(true, "backup", "Đang chuẩn bị...", "", 5, "running")
	single := !t.All && !t.Auto && !t.List && len(t.Names) == 1
	err := func() error {
		var targets []string
		switch {
		case t.All || t.Auto:
			cts, err := e.DiscoverContainers(run.Ctx, e.MergedBackups())
			if err != nil {
				return err
			}
			if t.Auto {
				label = "Sao lưu tự động theo lịch trình (Auto Cron)"
				st, lerr := e.Settings.Load()
				if lerr != nil {
					return lerr
				}
				excluded := map[string]bool{}
				for _, x := range st.Strings("excluded_auto_apps") {
					excluded[x] = true
				}
				for _, x := range sortedKeys(excluded) {
					for _, c := range cts {
						if c["name"] == x {
							skipped = append(skipped, map[string]any{"app_name": x, "reason": "Đã tắt trong danh sách sao lưu tự động (Excluded)", "type": "excluded"})
							break
						}
					}
				}
				if st.Bool("ha_schedule_enabled") {
					excluded["homeassistant"] = true
				}
				for _, c := range cts {
					if n := c["name"].(string); !excluded[n] {
						targets = append(targets, n)
					}
				}
			} else {
				label = "Sao lưu tất cả ứng dụng (Backup All)"
				for _, c := range cts {
					targets = append(targets, c["name"].(string))
				}
			}
		case single:
			if scheduled {
				label = fmt.Sprintf("Sao lưu tự động (%s)", t.Names[0])
			} else {
				label = fmt.Sprintf("Sao lưu thủ công (%s)", t.Names[0])
			}
			targets = t.Names
		default:
			label = "Sao lưu thủ công (Nhóm mục đã chọn)"
			targets = t.Names
		}
		total := len(targets)
		for i, name := range targets {
			if err := run.check("Đã hủy sao lưu hàng loạt"); err != nil {
				return err
			}
			if !single {
				run.Update(true, "backup", fmt.Sprintf("Đang sao lưu (%d/%d): %s", i+1, total, name),
					"Kiểm tra dung lượng & đóng gói...", int(float64(i)/math.Max(float64(total), 1)*85)+5, "running")
			}
			mf, err := e.BackupApp(run, name, single)
			var skip *SkipError
			switch {
			case err == nil:
				if l, _ := mf["skipped_mounts"].([]string); len(l) > 0 {
					left = append(left, l...)
				}
				succeeded = append(succeeded, map[string]any{"app_name": name, "size_mb": mf["size_mb"],
					"version_id": mf["version_id"], "synced_cloud": mf["synced_cloud"]})
			case errors.As(err, &skip):
				logf("[SKIP OVERSIZE] %s: %v", name, err)
				skipped = append(skipped, map[string]any{"app_name": name, "reason": err.Error(), "type": "oversize"})
			case isCancel(err):
				return err
			default:
				if run.Cancelled() {
					return &CancelError{"Đã hủy sao lưu hàng loạt"}
				}
				logf("[ERROR APP] %s: %v", name, err)
				skipped = append(skipped, map[string]any{"app_name": name, "reason": "Lỗi thực thi: " + err.Error(), "type": "error"})
				if single {
					run.Update(false, "backup", "Lỗi sao lưu "+name, err.Error(), 100, "error")
				}
			}
		}
		var over, hard []string
		for _, s := range skipped {
			name, _ := s["app_name"].(string)
			switch s["type"] {
			case "oversize":
				over = append(over, name)
			case "error":
				hard = append(hard, name)
			}
		}
		if len(over)+len(hard) > 0 {
			var bits []string
			if len(over) > 0 {
				bits = append(bits, "Bỏ qua: "+strings.Join(over, ", "))
			}
			if len(hard) > 0 {
				bits = append(bits, "Lỗi: "+strings.Join(hard, ", "))
			}
			detail = fmt.Sprintf("Đã lưu %d/%d app. %s", len(succeeded), total, strings.Join(bits, ". "))
			final = "warning"
			if len(succeeded) == 0 {
				final = "error"
			}
		} else {
			detail = fmt.Sprintf("Hoàn tất %d/%d ứng dụng", len(succeeded), total)
			final = "success"
		}
		detail += leftNote(left)
		e.SaveLastReport(map[string]any{
			"report_id": reportID, "timestamp": nowS, "trigger_type": label,
			"unread_by_admin": scheduled || len(over)+len(hard) > 0 || !single, "has_warnings": len(over)+len(hard) > 0,
			"succeeded": orEmpty(succeeded), "skipped": orEmpty(skipped),
		})
		if s := run.State(); !single || s.Status == "running" || s.Active {
			status := "completed"
			if final == "error" {
				status = "error"
			}
			run.Update(false, "backup", "Đã hoàn tất phiên sao lưu!", detail, 100, status)
		}
		return nil
	}()
	if err != nil {
		detail = err.Error()
		if isCancel(err) {
			final = "cancelled"
			run.Update(false, "backup", "Đã hủy sao lưu", detail, 100, "cancelled")
		} else {
			final = "error"
			run.Update(false, "backup", "Lỗi trong quá trình sao lưu", detail, 100, "error")
		}
	}
	items := []map[string]any{}
	totalMB := 0.0
	for _, x := range succeeded {
		items = append(items, map[string]any{"app": x["app_name"], "ok": true, "size_mb": x["size_mb"],
			"version": x["version_id"], "cloud": truthy(x["synced_cloud"])})
		totalMB += num(x["size_mb"])
	}
	var bad []map[string]any
	for _, x := range skipped {
		items = append(items, map[string]any{"app": x["app_name"], "ok": false, "reason": x["reason"], "type": x["type"]})
		if x["type"] == "oversize" || x["type"] == "error" {
			bad = append(bad, x)
		}
	}
	trigger := "manual"
	if scheduled {
		trigger = "schedule"
	}
	e.Hist.Add("backup", final, label, started, detail, trigger, items, totalMB)
	if final == "cancelled" {
		return
	}
	st, lerr := e.Settings.Load()
	if lerr != nil {
		return
	}
	lines := []string{fmt.Sprintf("%s: %d (%s MB)", notify.T(st, "saved"), len(succeeded), pyFloat(roundN(totalMB, 1)))}
	if len(bad) > 0 {
		var parts []string
		for i, x := range bad {
			if i == 10 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s — %s", x["app_name"], cut(x["reason"].(string), 120)))
		}
		lines = append(lines, notify.T(st, "skipped")+": "+strings.Join(parts, "; "))
	}
	level := map[string]string{"success": "ok", "warning": "warn"}[final]
	if level == "" {
		level = "error"
	}
	key := map[string]string{"ok": "backup_ok", "warn": "backup_warn"}[level]
	if key == "" {
		key = "backup_fail"
	}
	msg := strings.Join(lines, "\n")
	if final == "error" && len(bad) == 0 {
		msg = detail
	}
	if len(items) > 50 {
		items = items[:50]
	}
	e.notifyEvent(level, key, msg, "backup", map[string]any{"status": final, "items": items})
}

func orEmpty(l []map[string]any) []map[string]any {
	if l == nil {
		return []map[string]any{}
	}
	return l
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
