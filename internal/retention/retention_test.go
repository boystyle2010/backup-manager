package retention

import "testing"

func TestKeep(t *testing.T) {
	vs := []string{"20260101_030000", "20260102_030000", "20260102_150000", "20260110_030000", "20260201_030000", "manual"}
	if k := Keep(vs, "count", 2, 0, 0, 0); len(k) != 2 || !k["manual"] || !k["20260201_030000"] {
		t.Fatalf("count: %v", k)
	}
	k := Keep(vs, "gfs", 0, 2, 0, 0)
	want := map[string]bool{"20260201_030000": true, "20260110_030000": true, "manual": true}
	if len(k) != len(want) {
		t.Fatalf("gfs daily: %v", k)
	}
	for v := range want {
		if !k[v] {
			t.Fatalf("gfs daily: %v", k)
		}
	}
	k = Keep(vs, "gfs", 0, 0, 0, 2) // newest of Feb and Jan
	if !k["20260201_030000"] || !k["20260110_030000"] || k["20260102_150000"] {
		t.Fatalf("gfs monthly: %v", k)
	}
	if len(Keep(nil, "count", 5, 0, 0, 0)) != 0 {
		t.Fatal("empty")
	}
}
