package httpapi

import (
	"net/http"

	"github.com/boystyle2010/backup-manager/internal/safety"
)

func (s *Server) cloudRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/cloud/apps", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"apps": s.eng.CloudApps(r.Context())})
	})
	m.HandleFunc("POST /api/cloud/sync-up", func(w http.ResponseWriter, r *http.Request) {
		b := readBody(r)
		app := b.str("app_name", false, "ALL")
		if b.invalid(w) || !safeSeg(w, app) {
			return
		}
		run := s.eng.Tasks.Claim("cloud_sync", "Đang kết nối Đám mây ("+app+")...", "Chuẩn bị đẩy dữ liệu...", 10)
		if run == nil {
			fail(w, 400, busyMsg2)
			return
		}
		go s.eng.CloudSyncJob(run, app)
		writeJSON(w, 200, map[string]string{"status": "started"})
	})
	m.HandleFunc("POST /api/cloud/pull-catalog", func(w http.ResponseWriter, r *http.Request) {
		b := readBody(r)
		app := b.str("app_name", false, "ALL")
		if b.invalid(w) || !safeSeg(w, app) {
			return
		}
		st, err := s.eng.Settings.Load()
		if err != nil || st.Remote() == "" || len(s.eng.Rclone.Remotes()) == 0 {
			fail(w, 400, "Chưa cấu hình kết nối Cloud (rclone.conf)")
			return
		}
		run := s.eng.Tasks.Claim("cloud_pull", "Khởi tạo tải từ Cloud ("+app+")...", "Đang kết nối...", 10)
		if run == nil {
			fail(w, 400, busyMsg2)
			return
		}
		go s.eng.CloudPullJob(run, app)
		writeJSON(w, 200, map[string]string{"status": "started"})
	})
	m.HandleFunc("POST /api/cloud/test", func(w http.ResponseWriter, r *http.Request) {
		b := readBody(r)
		which := 1
		if v, ok := b.m["which"]; ok && v != nil {
			f, isNum := v.(float64)
			if !isNum || f != float64(int(f)) {
				fail(w, 422, "invalid_request")
				return
			}
			which = int(f)
		}
		if b.invalid(w) {
			return
		}
		out, err := s.eng.CloudTest(r.Context(), which)
		if err != nil {
			engineFail(w, err)
			return
		}
		writeJSON(w, 200, out)
	})
	m.HandleFunc("GET /api/rclone/config", func(w http.ResponseWriter, r *http.Request) {
		if !s.confirmAccount(w, r, r.Header.Get("X-Cbm-Password")) {
			return
		}
		writeJSON(w, 200, map[string]any{"config_text": s.eng.RcloneConf(), "path": s.cfg.RcloneConfig})
	})
	m.HandleFunc("POST /api/rclone/config", func(w http.ResponseWriter, r *http.Request) {
		b := readBody(r)
		if b.bad {
			fail(w, 400, "Dữ liệu không hợp lệ")
			return
		}
		text, err := safety.ValidRcloneConf(b.m["config_text"])
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if err := s.eng.SaveRcloneConf(text); err != nil {
			fail(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"status": "saved", "remotes": s.eng.Rclone.Remotes()})
	})
}
