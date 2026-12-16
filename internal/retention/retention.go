// Package retention decides which snapshots to keep (port of app/retention.py).
//
// Version ids are "YYYYmmdd_HHMMSS" (sortable). count: the N newest. gfs: the newest snapshot of each
// of the last D days, W ISO weeks and M months that have a backup; the newest one is always kept.
package retention

import (
	"fmt"
	"sort"
	"time"
)

func parse(v string) (time.Time, bool) {
	if len(v) < 15 {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102_150405", v[:15])
	return t, err == nil
}

// Keep returns the set of versions to keep.
func Keep(versions []string, mode string, count, daily, weekly, monthly int) map[string]bool {
	set := map[string]bool{}
	for _, v := range versions {
		set[v] = true
	}
	vs := make([]string, 0, len(set))
	for v := range set {
		vs = append(vs, v)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(vs)))
	keep := map[string]bool{}
	if len(vs) == 0 {
		return keep
	}
	if mode != "gfs" {
		for i := 0; i < len(vs) && i < max(1, count); i++ {
			keep[vs[i]] = true
		}
		return keep
	}
	keep[vs[0]] = true
	buckets := []struct {
		limit int
		key   func(time.Time) string
	}{
		{daily, func(d time.Time) string { return d.Format("20060102") }},
		{weekly, func(d time.Time) string { y, w := d.ISOWeek(); return fmt.Sprintf("%d-%02d", y, w) }},
		{monthly, func(d time.Time) string { return d.Format("200601") }},
	}
	for _, b := range buckets {
		seen := map[string]bool{}
		for _, v := range vs { // newest first: the first snapshot seen in a bucket is its newest
			d, ok := parse(v)
			if !ok {
				continue
			}
			k := b.key(d)
			if seen[k] {
				continue
			}
			if len(seen) >= b.limit {
				break
			}
			seen[k] = true
			keep[v] = true
		}
	}
	for _, v := range vs { // unparsable ids are never deleted by the GFS rule
		if _, ok := parse(v); !ok {
			keep[v] = true
		}
	}
	return keep
}
