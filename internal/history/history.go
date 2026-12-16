// Package history ports app/history.py: one entry per run in BACKUP_ROOT/history.json
// (newest first, 300 kept), shown in Settings -> History.
package history

import (
	"fmt"
	"math"
	"os"
	"sync"
	"time"

	"github.com/boystyle2010/backup-manager/internal/store"
)

const MaxEntries = 300

// Kinds accepted by GET /api/history?kind=.
var Kinds = map[string]bool{"backup": true, "restore": true, "verify": true, "cloud_sync": true, "cloud_pull": true, "security": true}

type History struct {
	path string
	mu   sync.Mutex
}

func New(path string) *History { return &History{path: path} }

func (h *History) read() []map[string]any {
	var d []map[string]any
	if store.ReadJSON(h.path, &d) != nil {
		return []map[string]any{}
	}
	return d
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// Add records a finished run. started is when it began; items are per-app results.
func (h *History) Add(kind, status, title string, started time.Time, detail, trigger string, items []map[string]any, sizeMB float64) map[string]any {
	if items == nil {
		items = []map[string]any{}
	}
	if len(items) > 200 {
		items = items[:200]
	}
	dur := math.Max(0, time.Since(started).Seconds())
	e := map[string]any{
		"id": fmt.Sprintf("%x", started.UnixMilli()), "kind": kind, "status": status, "title": cut(title, 200),
		"detail": cut(detail, 1000), "trigger": cut(trigger, 120), "started": started.Unix(),
		"duration_s": math.Round(dur*10) / 10, "size_mb": math.Round(sizeMB*100) / 100, "items": items,
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	data := append([]map[string]any{e}, h.read()...)
	if len(data) > MaxEntries {
		data = data[:MaxEntries]
	}
	_ = store.WriteJSON(h.path, data)
	return e
}

// List returns up to limit entries (1..300), optionally of one kind.
func (h *History) List(limit int, kind string) []map[string]any {
	data := h.read()
	if kind != "" {
		f := data[:0:0]
		for _, e := range data {
			if e["kind"] == kind {
				f = append(f, e)
			}
		}
		data = f
	}
	limit = max(1, min(limit, MaxEntries))
	if len(data) > limit {
		data = data[:limit]
	}
	return data
}

func (h *History) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	_ = os.Remove(h.path)
}
