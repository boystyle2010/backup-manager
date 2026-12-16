package schedule

import (
	"testing"
	"time"
)

func TestSundayIsSunday(t *testing.T) {
	from := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local) // a Wednesday
	for _, e := range []string{"30 3 * * 0", "30 3 * * 7", "30 3 * * sun", "30 3 * * 5-7"} {
		s, err := Parse(e)
		if err != nil {
			t.Fatal(e, err)
		}
		n := s.Next(from)
		if e == "30 3 * * 5-7" {
			if n.Weekday() != time.Friday {
				t.Errorf("%s: %v", e, n)
			}
			continue
		}
		if n.Weekday() != time.Sunday || n.Hour() != 3 || n.Minute() != 30 {
			t.Errorf("%s: %v", e, n)
		}
	}
	for _, bad := range []string{"", "* * *", "61 * * * *", "x * * * *", "0 3 * * 8"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
