// Package schedule runs the cron jobs (auto backup, Home Assistant backup, verify) from standard
// 5-field crontab expressions in the server's local time zone (TZ).
package schedule

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

var dowRange7 = regexp.MustCompile(`^(\d)-7$`)

// Parse reads a 5-field crontab. Day of week 7 means Sunday, as in crontab (0 is Sunday too).
func Parse(expr string) (cron.Schedule, error) {
	parts := strings.Fields(expr)
	if len(parts) == 5 {
		var dow []string
		for _, p := range strings.Split(parts[4], ",") {
			switch {
			case p == "7":
				p = "0"
			case dowRange7.MatchString(p):
				p = dowRange7.ReplaceAllString(p, "$1-6,0")
			}
			dow = append(dow, p)
		}
		parts[4] = strings.Join(dow, ",")
	}
	return parser.Parse(strings.Join(parts, " "))
}

// Scheduler holds the jobs by id ("auto_backup_all", "auto_backup_ha", "verify").
type Scheduler struct {
	mu  sync.Mutex
	c   *cron.Cron
	ids map[string]cron.EntryID
}

func New() *Scheduler {
	s := &Scheduler{c: cron.New(cron.WithParser(parser), cron.WithLocation(time.Local)), ids: map[string]cron.EntryID{}}
	s.c.Start()
	return s
}

// Job is one entry for Reload.
type Job struct {
	ID   string
	Expr string
	Run  func()
}

// Reload replaces every job. Bad expressions are skipped (and returned).
func (s *Scheduler) Reload(jobs []Job) []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.ids {
		s.c.Remove(e)
		delete(s.ids, id)
	}
	var errs []error
	for _, j := range jobs {
		sch, err := Parse(j.Expr)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s.ids[j.ID] = s.c.Schedule(sch, cron.FuncJob(j.Run))
	}
	return errs
}

// Next returns {job id: "YYYY-mm-dd HH:MM:SS"} of the next run of every job.
func (s *Scheduler) Next() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for id, e := range s.ids {
		if n := s.c.Entry(e).Next; !n.IsZero() {
			out[id] = n.In(time.Local).Format("2006-01-02 15:04:05")
		} else if sch := s.c.Entry(e).Schedule; sch != nil {
			out[id] = sch.Next(time.Now()).Format("2006-01-02 15:04:05")
		}
	}
	return out
}

func (s *Scheduler) Stop() { s.c.Stop() }
