// Package update checks GitHub Releases for a newer version (Settings -> About).
package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Repo = "boystyle2010/backup-manager"

type Checker struct {
	Current string
	Enabled bool
	URL     string // API URL (tests point it elsewhere)

	mu    sync.Mutex
	at    time.Time
	tried time.Time // last failed fetch: GitHub is not asked again for a minute
	data  map[string]any
}

func New(current string, enabled bool) *Checker {
	return &Checker{Current: current, Enabled: enabled, URL: "https://api.github.com/repos/" + Repo + "/releases/latest"}
}

var verRe = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?`)

func verTuple(v string) []int {
	m := verRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return nil
	}
	out := make([]int, 3)
	for i := 0; i < 3; i++ {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out
}

func newer(a, b []int) bool { // a > b
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (c *Checker) fetch() (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", c.URL, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "backup-manager-update-check")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New(resp.Status)
	}
	var d map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&d); err != nil {
		return nil, err
	}
	s := func(k string) string { v, _ := d[k].(string); return v }
	url := s("html_url")
	if !strings.HasPrefix(url, "https://github.com/"+Repo+"/") {
		url = "https://github.com/" + Repo + "/releases"
	}
	return map[string]any{"latest": strings.TrimPrefix(cut(s("tag_name"), 40), "v"), "url": url,
		"notes": cut(s("body"), 4000), "published_at": cut(s("published_at"), 32)}, nil
}

// ErrFailed: no answer from GitHub and nothing cached (HTTP 502 update_check_failed).
var ErrFailed = errors.New("update_check_failed")

// Check returns the update info; cached 6 h, force refreshes at most once a minute.
func (c *Checker) Check(force bool) (map[string]any, error) {
	out := map[string]any{"current": c.Current, "enabled": c.Enabled, "repo_url": "https://github.com/" + Repo}
	if !c.Enabled {
		out["has_update"], out["latest"] = false, nil
		return out, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := 6 * time.Hour
	if force {
		ttl = time.Minute
	}
	if (c.data == nil || time.Since(c.at) >= ttl) && time.Since(c.tried) >= time.Minute {
		d, err := c.fetch()
		if err != nil {
			log.Printf("[update] check failed: %v", err)
			c.tried = time.Now()
		} else {
			c.data, c.at = d, time.Now()
		}
	}
	if c.data == nil {
		return nil, ErrFailed
	}
	for k, v := range c.data {
		out[k] = v
	}
	cur, nw := verTuple(c.Current), verTuple(c.data["latest"].(string))
	out["has_update"] = cur != nil && nw != nil && newer(nw, cur)
	out["checked_at"] = c.at.Unix()
	return out, nil
}
