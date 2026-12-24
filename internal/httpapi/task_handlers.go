package httpapi

import (
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/boystyle2010/backup-manager/internal/engine"
	"github.com/boystyle2010/backup-manager/internal/safety"
	"github.com/boystyle2010/backup-manager/internal/settings"
)

const (
	busyMsg  = "Hệ thống đang chạy một tiến trình khác!"
	busyMsg2 = "Hệ thống đang bận!"
)

// safeSeg checks an app / version name from the URL or body (400 otherwise).
func safeSeg(w http.ResponseWriter, vals ...string) bool {
	for _, v := range vals {
		if !safety.IsSafeName(v) {
			fail(w, 400, "Tên ứng dụng hoặc phiên bản không hợp lệ!")
			return false
		}
	}
	return true
}

// engineFail answers an engine error: its own status for a UserError, else 400 with the text.
func engineFail(w http.ResponseWriter, err error) {
	var ue *engine.UserError
	if errors.As(err, &ue) {
		fail(w, ue.Status, ue.Msg)
		return
	}
	var ve *safety.ValidationError
	var se *settings.ValidationError
	if errors.As(err, &ve) || errors.As(err, &se) {
		fail(w, 400, err.Error())
		return
	}
	fail(w, 400, err.Error())
}

func (s *Server) taskRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/task-status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, s.eng.Tasks.State())
	})
	m.HandleFunc("POST /api/task/cancel", func(w http.ResponseWriter, _ *http.Request) {
		s.eng.Tasks.Cancel()
		writeJSON(w, 200, map[string]string{"status": "cancelled"})
	})
	m.HandleFunc("POST /api/report/ack", func(w http.ResponseWriter, _ *http.Request) {
		s.eng.AckReport()
		writeJSON(w, 200, map[string]string{"status": "acknowledged"})
	})
	m.HandleFunc("GET /api/overview", s.overview)
	m.HandleFunc("POST /api/backup/{app}", s.backupApp)
	m.HandleFunc("POST /api/backup-batch", s.backupBatch)
	m.HandleFunc("DELETE /api/backup/{app}/{ver}", s.deleteBackup)
	m.HandleFunc("POST /api/restore", s.restore)
	m.HandleFunc("POST /api/verify/run", func(w http.ResponseWriter, _ *http.Request) {
		if s.refuseKeys(w) {
			return
		}
		run := s.eng.Tasks.Claim("verify", "Đang kiểm tra bản sao lưu...", "Đang chuẩn bị...", 2)
		if run == nil {
			fail(w, 400, busyMsg)
			return
		}
		go s.eng.Verify(run, "manual")
		writeJSON(w, 200, map[string]string{"status": "started"})
	})
	m.HandleFunc("GET /api/verify/report", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, s.eng.VerifyReport())
	})
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	e := s.eng
	cloudBusy := false
	if queryBool(r, "refresh_cloud") {
		// Take the single task slot so a backup cannot start under the listing, and a second
		// refresh cannot cat the same manifests. Busy (or lost the race) keeps the cache and
		// does not fail the overview.
		run := e.Tasks.Claim("cloud_refresh", "Đang quét Cloud...", "", 0)
		if run == nil {
			cloudBusy = true
		} else {
			func() {
				defer run.Finish()
				e.RefreshCloudCache(r.Context())
				e.InvalidateSizes()
				run.Update(false, "cloud_refresh", "Đã quét Cloud", "", 100, "completed")
			}()
		}
	}
	total, used, free := engine.Disk(s.cfg.BackupRoot)
	merged := e.MergedBackups()
	containers, err := e.DiscoverContainers(r.Context(), merged)
	if err != nil {
		fail(w, 500, "Docker: "+err.Error())
		return
	}
	st, err := e.Settings.Load()
	if err != nil {
		fail(w, 503, err.Error())
		return
	}
	ssd, cloud, all := map[string]bool{}, map[string]bool{}, map[string]bool{}
	backups := make([]map[string]any, 0, len(merged))
	for _, b := range merged {
		name, _ := b["app_name"].(string)
		if b["on_ssd"] == true {
			ssd[name] = true
		}
		if b["on_cloud"] == true {
			cloud[name] = true
		}
		all[name] = true
		pub := make(map[string]any, len(b))
		for k, v := range b {
			if k != "sig" {
				pub[k] = v
			}
		}
		backups = append(backups, pub)
	}
	for _, c := range containers {
		all[c["name"].(string)] = true
	}
	gb := func(b uint64) float64 { return math.Round(float64(b)/(1<<30)*10) / 10 }
	pct := 0.0
	if total > 0 {
		pct = math.Round(float64(used)/float64(total)*1000) / 10
	}
	remotes := e.Rclone.Remotes()
	verify := map[string]any{}
	for k, v := range e.VerifyReport() {
		if k != "items" {
			verify[k] = v
		}
	}
	mode := s.auth.Mode()
	writeJSON(w, 200, map[string]any{
		"version":      s.cfg.Version,
		"auth":         map[string]any{"mode": mode, "user": s.auth.Username(), "can_change_password": mode == "stored"},
		"auth_enabled": mode != "disabled",
		"disk": map[string]any{
			"total_gb": gb(total), "used_gb": gb(used), "free_gb": gb(free), "percent": pct,
			"backup_size_mb":  e.DirSizeMB(s.cfg.BackupRoot, 45*time.Second),
			"appdata_size_mb": e.DirSizeMBBackground(engine.AppDataDir, 300*time.Second),
		},
		"containers": containers, "app_names": sorted(all), "ssd_apps": sorted(ssd), "cloud_apps": sorted(cloud),
		"backups": backups, "settings": settings.Public(st), "last_report": e.LastReport(),
		// rclone.conf (OAuth tokens) is NOT sent here: GET /api/rclone/config when the editor opens
		"rclone":             map[string]any{"configured": len(remotes) > 0, "remotes": remotes},
		"task":               e.Tasks.State(),
		"cloud_refresh_busy": cloudBusy,
		"schedule_next":      e.ScheduleNext(),
		"verify":             verify,
		"apps_config":        e.LoadAppsConfig(),
		"notify_channels":    notifyChannels(st),
		"zstd_available":     true,
	})
}

func (s *Server) backupApp(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	if !safeSeg(w, app) || s.refuseSelf(w, app) || s.refuseKeys(w) {
		return
	}
	run := s.eng.Tasks.Claim("backup", "Khởi tạo sao lưu ("+app+")...", "Đang chuẩn bị...", 5)
	if run == nil {
		fail(w, 400, busyMsg)
		return
	}
	go s.eng.RunBackup(run, engine.BackupTarget{Names: []string{app}}, false)
	writeJSON(w, 200, map[string]string{"status": "started"})
}

func (s *Server) backupBatch(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	raw, ok := b.m["app_names"].([]any)
	if b.bad || !ok {
		fail(w, 422, "invalid_request")
		return
	}
	names := make([]string, 0, len(raw))
	for _, x := range raw {
		n, ok := x.(string)
		if !ok {
			fail(w, 422, "invalid_request")
			return
		}
		names = append(names, n)
	}
	if len(names) == 0 || len(names) > 500 {
		fail(w, 400, "Chưa chọn ứng dụng nào!")
		return
	}
	if !safeSeg(w, names...) || s.refuseKeys(w) {
		return
	}
	for _, n := range names {
		if s.refuseSelf(w, n) {
			return
		}
	}
	detail := ""
	for i, n := range names {
		if i > 0 {
			detail += ", "
		}
		detail += n
	}
	run := s.eng.Tasks.Claim("backup", "Khởi tạo sao lưu ("+itoa(len(names))+" ứng dụng)...", cutStr(detail, 500), 5)
	if run == nil {
		fail(w, 400, busyMsg)
		return
	}
	go s.eng.RunBackup(run, engine.BackupTarget{Names: names, List: true}, false)
	writeJSON(w, 200, map[string]string{"status": "started"})
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) {
	app, ver := r.PathValue("app"), r.PathValue("ver")
	if !safeSeg(w, app, ver) {
		return
	}
	target := r.URL.Query().Get("target")
	if !r.URL.Query().Has("target") {
		target = "both"
	}
	if target != "ssd" && target != "cloud" && target != "both" {
		fail(w, 400, "target không hợp lệ")
		return
	}
	// Same single-task slot as backup and retention. A delete must not remove a version that
	// is still being written or uploaded. The status is this response, not a background job.
	title := "Đang xoá bản sao lưu..."
	if ver == "ALL" {
		title = "Đang xoá mọi bản sao lưu..."
	}
	run := s.eng.Tasks.Claim("delete", title, app+"/"+ver, 0)
	if run == nil {
		fail(w, 400, busyMsg)
		return
	}
	defer run.Finish()
	status := s.eng.DeleteBackup(app, ver, target)
	taskStatus := "completed"
	detail := "Đã xoá bản sao lưu"
	switch status {
	case "deleted_all":
		detail = "Đã xoá mọi bản sao lưu"
	case "half_deleted":
		taskStatus, detail = "error", "Chỉ xoá được một phía"
	case "delete_failed":
		taskStatus, detail = "error", "Không xoá được"
	}
	run.Update(false, "delete", title, detail, 100, taskStatus)
	writeJSON(w, 200, map[string]string{"status": status, "target": target})
}

func (s *Server) refuseSelf(w http.ResponseWriter, app string) bool {
	if !s.eng.IsSelf(app) {
		return false
	}
	fail(w, 400, "Không sao lưu hoặc khôi phục chính Backup Manager")
	return true
}

func (s *Server) refuseKeys(w http.ResponseWriter) bool {
	if !s.eng.Signer.Damaged() {
		return false
	}
	fail(w, 503, engine.KeysDamagedDetail)
	return true
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	b := readBody(r)
	req := engine.RestoreRequest{App: b.str("app_name", true, ""), Version: b.str("version_id", true, ""),
		Source: b.str("source", false, "ssd"), Recreate: b.boolean("recreate_container", false),
		AllowUnverified: b.boolean("allow_unverified", false), AllowMissing: b.boolean("allow_missing", false)}
	if b.invalid(w) || !safeSeg(w, req.App, req.Version) || s.refuseSelf(w, req.App) || s.refuseKeys(w) {
		return
	}
	if req.Source != "ssd" && req.Source != "cloud" {
		fail(w, 400, "Nguồn khôi phục không hợp lệ")
		return
	}
	run := s.eng.Tasks.Claim("restore", "Đang bung dữ liệu ["+req.App+"]...", "Đang chuẩn bị...", 10)
	if run == nil {
		fail(w, 400, busyMsg)
		return
	}
	go s.eng.RestoreJob(run, req)
	writeJSON(w, 200, map[string]string{"status": "started", "message": "Đang khôi phục [" + req.App + "]..."})
}
