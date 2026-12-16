package history

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAddListClear(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "history.json"))
	for i := 0; i < MaxEntries+5; i++ {
		h.Add("backup", "success", "t", time.Now(), "", "manual", nil, 1.234)
	}
	h.Add("security", "error", "ip_blocked 1.2.3.4", time.Now(), "login", "auto", nil, 0)
	if got := h.List(1000, ""); len(got) != MaxEntries || got[0]["kind"] != "security" {
		t.Fatalf("len %d first %v", len(got), got[0]["kind"])
	}
	if got := h.List(10, "security"); len(got) != 1 {
		t.Fatal(got)
	}
	h.Clear()
	if len(h.List(10, "")) != 0 {
		t.Fatal("not cleared")
	}
}
