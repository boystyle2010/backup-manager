package httpapi

import (
	"net/http"
	"strconv"

	"github.com/boystyle2010/backup-manager/internal/history"
)

func (s *Server) miscRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/history", s.historyList)
	m.HandleFunc("DELETE /api/history", func(w http.ResponseWriter, _ *http.Request) {
		s.hist.Clear()
		writeJSON(w, 200, ok)
	})
}

func (s *Server) historyList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			fail(w, 422, "invalid_request")
			return
		}
		limit = n
	}
	kind := q.Get("kind")
	if kind != "" && !history.Kinds[kind] {
		fail(w, 400, "bad_kind")
		return
	}
	writeJSON(w, 200, map[string]any{"items": s.hist.List(limit, kind)})
}
